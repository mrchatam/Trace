package store

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FTSHit is one row from the fts_docs lexical index.
// Rank is SQLite FTS5 bm25 (lower is better). Score is -Rank for higher-is-better ranking.
type FTSHit struct {
	EntityType string
	EntityID   string
	Title      string
	Body       string
	Path       string
	SymbolName string
	SymbolKind string
	Rank       float64
	Score      float64
}

// MatchMode selects how free text is compiled to an FTS5 MATCH expression.
type MatchMode int

const (
	// MatchAnd is the default. Every token is FTS5-quoted and AND-joined, so
	// uppercase AND/OR/NOT/NEAR, quoted phrases and trailing '*' carry no
	// meaning and are searched as ordinary terms (DF-87 injection lock).
	MatchAnd MatchMode = iota
	// MatchOps honors a small, closed FTS5 boolean subset: uppercase AND, OR,
	// NOT, NEAR / NEAR(n), double-quoted phrases, and a trailing '*' prefix.
	// Literals are still FTS5-quoted, so MATCH stays a bound parameter and no
	// caller text is ever interpolated into the expression.
	MatchOps
)

const (
	// maxOpsTerms bounds the boolean expression we will build in MatchOps mode.
	maxOpsTerms = 32
	// maxNearDistance bounds NEAR(n) so a query cannot build a pathological expr.
	maxNearDistance = 64
)

// OpsFallbackNotice is reported when a boolean query had to be AND-joined.
const OpsFallbackNotice = "matcher=ops requested but the boolean expression was not usable; terms AND-joined (pass a supported form: a|b OR a AND b, NOT a, \"exact phrase\", NEAR or NEAR(n), term*)"

// String returns the wire form of the mode ("" is the default).
func (m MatchMode) String() string {
	if m == MatchOps {
		return "ops"
	}
	return "and"
}

// ParseMatchMode maps the wire form to a MatchMode. Empty means MatchAnd.
func ParseMatchMode(s string) (MatchMode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "and":
		return MatchAnd, nil
	case "ops", "fts":
		return MatchOps, nil
	default:
		return MatchAnd, fmt.Errorf("matcher must be and or ops, got %q", s)
	}
}

// FTSQuery is the compiled form of one free-text query plus the honesty
// metadata a caller needs to report that the query was rewritten.
type FTSQuery struct {
	Match       string   // FTS5 MATCH expression; empty when no usable terms
	Operands    []string // sanitized terms that survived, in order
	SawOperator bool     // input carried boolean/phrase/prefix syntax
	Fallback    string   // non-empty when MatchMode could not be honored
}

// SearchFTSOpts runs a compiled query and returns the compiled form so callers
// can report rewrites. An empty Match returns no rows without touching SQLite.
type SearchFTSOpts struct {
	Query string
	Limit int
	Mode  MatchMode
	// EntityTypes, when non-empty, restricts hits to these entity_type
	// values in SQL (so LIMIT cannot be consumed by filtered-out kinds).
	EntityTypes []string
	// DecisionsFirst orders decision hits first, then other governance
	// entities, then file/symbol code hits (bm25 within each tier) —
	// Trace is decision governance, not a code-symbol index. Applied in
	// SQL so the LIMIT window itself is decisions-first.
	DecisionsFirst bool
}

// SearchFTSOpts compiles o.Query under o.Mode and runs it against fts_docs.
func (s *Store) SearchFTSOpts(o SearchFTSOpts) ([]FTSHit, FTSQuery, error) {
	limit := o.Limit
	if limit <= 0 {
		limit = 32
	}
	if limit > 64 {
		limit = 64
	}
	compiled := CompileFTSQuery(o.Query, o.Mode)
	if compiled.Match == "" {
		return nil, compiled, nil
	}

	where := "fts_docs MATCH ?"
	args := []any{compiled.Match}
	if len(o.EntityTypes) > 0 {
		ph := make([]string, len(o.EntityTypes))
		for i, et := range o.EntityTypes {
			ph[i] = "?"
			args = append(args, et)
		}
		where += " AND entity_type IN (" + strings.Join(ph, ",") + ")"
	}
	order := "rank ASC, entity_type ASC, entity_id ASC"
	if o.DecisionsFirst {
		order = `CASE entity_type WHEN 'decision' THEN 0
			WHEN 'file' THEN 2 WHEN 'symbol' THEN 2 ELSE 1 END ASC, ` + order
	}
	args = append(args, limit)
	rows, err := s.db.Query(`
		SELECT entity_type, entity_id, title, body, path, symbol_name, symbol_kind,
		       bm25(fts_docs) AS rank
		FROM fts_docs
		WHERE `+where+`
		ORDER BY `+order+`
		LIMIT ?
	`, args...)
	if err != nil {
		return nil, compiled, fmt.Errorf("store: search fts: %w", err)
	}
	defer rows.Close()

	var out []FTSHit
	for rows.Next() {
		var h FTSHit
		if err := rows.Scan(
			&h.EntityType, &h.EntityID, &h.Title, &h.Body, &h.Path,
			&h.SymbolName, &h.SymbolKind, &h.Rank,
		); err != nil {
			return nil, compiled, fmt.Errorf("store: scan fts hit: %w", err)
		}
		h.Score = -h.Rank
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, compiled, err
	}
	return out, compiled, nil
}

// SearchFTS runs an FTS5 MATCH query against fts_docs in the default MatchAnd
// mode. Tokenizer is unicode61 (see schema/004_fts.sql). limit <= 0 defaults
// to 32; hard-capped at 64. Callers that need the compiled form (or boolean
// operators) use SearchFTSOpts.
func (s *Store) SearchFTS(query string, limit int) ([]FTSHit, error) {
	hits, _, err := s.SearchFTSOpts(SearchFTSOpts{Query: query, Limit: limit})
	return hits, err
}

// CompileFTSQuery turns free text into an FTS5 MATCH expression.
//
// MatchAnd reproduces the DF-87 contract exactly: keep Unicode letters and
// numbers, treat every other rune as a separator, quote the remaining tokens
// and AND-join them. MatchOps additionally honors the boolean subset above and
// records what it saw so a caller can report the rewrite.
func CompileFTSQuery(q string, mode MatchMode) FTSQuery {
	q = strings.TrimSpace(q)
	if q == "" {
		return FTSQuery{}
	}
	toks := tokenizeOpsQuery(q)
	sawOp := false
	for _, t := range toks {
		if t.kind != opsLiteral && t.kind != opsPhrase {
			sawOp = true
			break
		}
	}
	out := FTSQuery{SawOperator: sawOp}
	if mode == MatchOps && sawOp {
		switch {
		case len(toks) > maxOpsTerms:
			out.Fallback = "boolean FTS capped at " + strconv.Itoa(maxOpsTerms) + " terms; AND-joined"
		default:
			expr, ok := buildOpsMatch(toks)
			if ok {
				out.Match = expr
				out.Operands = opsOperands(toks)
				return out
			}
			out.Fallback = OpsFallbackNotice
		}
	}
	out.Match = sanitizeFTSQuery(q)
	out.Operands = ftsTokens(q)
	return out
}

// ftsTokens splits q into sanitized terms: Unicode letters and numbers are
// kept, every other rune (including '/') is a separator.
func ftsTokens(q string) []string {
	var b strings.Builder
	b.Grow(len(q))
	for _, r := range q {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.Fields(b.String())
}

func quoteFTS(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// sanitizeFTSQuery turns free text into a safe FTS5 MATCH expression.
// Keep Unicode letters/numbers; every other rune (including `/`) is a separator.
// Remaining tokens are FTS5-quoted and joined with AND so operators cannot inject MATCH syntax.
func sanitizeFTSQuery(q string) string {
	parts := ftsTokens(q)
	if len(parts) == 0 {
		return ""
	}
	quoted := make([]string, len(parts))
	for i, p := range parts {
		quoted[i] = quoteFTS(p)
	}
	return strings.Join(quoted, " AND ")
}

// ensureFTSPopulated runs RebuildFTS when the lexical index is empty but
// content tables already have rows (typical after applying 004_fts onto an
// existing DB). No-op when fts_docs already has rows or the DB is empty.
func (s *Store) ensureFTSPopulated() error {
	var ftsCount int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM fts_docs`).Scan(&ftsCount); err != nil {
		return fmt.Errorf("store: count fts_docs: %w", err)
	}
	if ftsCount > 0 {
		return nil
	}
	var content int
	if err := s.db.QueryRow(`
		SELECT
			(SELECT COUNT(1) FROM goals) +
			(SELECT COUNT(1) FROM tasks) +
			(SELECT COUNT(1) FROM decisions) +
			(SELECT COUNT(1) FROM assumptions) +
			(SELECT COUNT(1) FROM discoveries) +
			(SELECT COUNT(1) FROM plan_changes) +
			(SELECT COUNT(1) FROM claims) +
			(SELECT COUNT(1) FROM evidence) +
			(SELECT COUNT(1) FROM reviews) +
			(SELECT COUNT(1) FROM files) +
			(SELECT COUNT(1) FROM symbols) +
			(SELECT COUNT(1) FROM uncertainties) +
			(SELECT COUNT(1) FROM hypotheses) +
			(SELECT COUNT(1) FROM changes) +
			(SELECT COUNT(1) FROM regressions) +
			(SELECT COUNT(1) FROM reflections) +
			(SELECT COUNT(1) FROM baselines) +
			(SELECT COUNT(1) FROM outcome_results)
	`).Scan(&content); err != nil {
		return fmt.Errorf("store: count content for fts backfill: %w", err)
	}
	if content == 0 {
		return nil
	}
	return s.RebuildFTS()
}

// RebuildFTS clears and reindexes all FTS documents from entity/file/symbol tables.
func (s *Store) RebuildFTS() error {
	tx, err := s.conn.Begin()
	if err != nil {
		return fmt.Errorf("store: begin rebuild fts: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM fts_docs`); err != nil {
		return fmt.Errorf("store: clear fts: %w", err)
	}

	type textEntity struct {
		table, typ string
	}
	for _, e := range []textEntity{
		{"goals", "goal"},
		{"tasks", "task"},
		{"decisions", "decision"},
		{"assumptions", "assumption"},
		{"discoveries", "discovery"},
		{"plan_changes", "plan_change"},
		{"claims", "claim"},
		{"evidence", "evidence"},
		{"reviews", "review"},
	} {
		if err := rebuildTextTable(tx, e.table, e.typ); err != nil {
			return err
		}
	}

	rows, err := tx.Query(`SELECT id, path FROM files`)
	if err != nil {
		return fmt.Errorf("store: list files for fts: %w", err)
	}
	for rows.Next() {
		var id, path string
		if err := rows.Scan(&id, &path); err != nil {
			rows.Close()
			return fmt.Errorf("store: scan file for fts: %w", err)
		}
		if err := insertFTS(tx, "file", id, path, "", path, "", ""); err != nil {
			rows.Close()
			return err
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	symRows, err := tx.Query(`
		SELECT s.id, s.name, s.kind, f.path
		FROM symbols s
		JOIN files f ON f.id = s.file_id
	`)
	if err != nil {
		return fmt.Errorf("store: list symbols for fts: %w", err)
	}
	for symRows.Next() {
		var id, name, kind, path string
		if err := symRows.Scan(&id, &name, &kind, &path); err != nil {
			symRows.Close()
			return fmt.Errorf("store: scan symbol for fts: %w", err)
		}
		if err := insertFTS(tx, "symbol", id, name, "", path, name, kind); err != nil {
			symRows.Close()
			return err
		}
	}
	symRows.Close()
	if err := symRows.Err(); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit rebuild fts: %w", err)
	}
	return nil
}

func rebuildTextTable(tx *sql.Tx, table, entityType string) error {
	q := fmt.Sprintf(`SELECT id, title, body FROM %s`, table)
	rows, err := tx.Query(q)
	if err != nil {
		return fmt.Errorf("store: list %s for fts: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, title, body string
		if err := rows.Scan(&id, &title, &body); err != nil {
			return fmt.Errorf("store: scan %s for fts: %w", table, err)
		}
		if err := insertFTS(tx, entityType, id, title, body, "", "", ""); err != nil {
			return err
		}
	}
	return rows.Err()
}

func insertFTS(tx *sql.Tx, entityType, entityID, title, body, path, symbolName, symbolKind string) error {
	_, err := tx.Exec(`
		INSERT INTO fts_docs(entity_type, entity_id, title, body, path, symbol_name, symbol_kind)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, entityType, entityID, title, body, path, symbolName, symbolKind)
	if err != nil {
		return fmt.Errorf("store: insert fts %s/%s: %w", entityType, entityID, err)
	}
	return nil
}

// SyncEntityFTS refreshes FTS rows for one causal/text entity (goal, task, …).
func (s *Store) SyncEntityFTS(entityType, entityID string) error {
	if entityType == "" || entityID == "" {
		return fmt.Errorf("store: sync fts: entity_type and entity_id required")
	}
	return s.runInTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM fts_docs WHERE entity_type = ? AND entity_id = ?`, entityType, entityID); err != nil {
			return fmt.Errorf("store: delete fts row: %w", err)
		}
		title, body, ok, err := loadEntityText(tx, entityType, entityID)
		if err != nil {
			return err
		}
		if ok {
			if err := insertFTS(tx, entityType, entityID, title, body, "", "", ""); err != nil {
				return err
			}
		}
		return nil
	})
}

func loadEntityText(tx *sql.Tx, entityType, entityID string) (title, body string, ok bool, err error) {
	switch entityType {
	case "goal", "task", "decision", "assumption", "discovery", "plan_change", "claim", "evidence", "review":
		table := map[string]string{
			"goal":        "goals",
			"task":        "tasks",
			"decision":    "decisions",
			"assumption":  "assumptions",
			"discovery":   "discoveries",
			"plan_change": "plan_changes",
			"claim":       "claims",
			"evidence":    "evidence",
			"review":      "reviews",
		}[entityType]
		err = tx.QueryRow(
			fmt.Sprintf(`SELECT title, body FROM %s WHERE id = ?`, table), entityID,
		).Scan(&title, &body)
		if err == sql.ErrNoRows {
			return "", "", false, nil
		}
		if err != nil {
			return "", "", false, fmt.Errorf("store: load %s for fts: %w", entityType, err)
		}
		return title, body, true, nil
	default:
		return "", "", false, fmt.Errorf("store: sync fts: unknown entity type %q", entityType)
	}
}

func truncateText(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

func joinNonEmpty(parts ...string) string {
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

// SyncFileFTS refreshes FTS rows for a file path and its symbols.
// Uses runInTx so it participates in an outer WithTx (IndexFile atomic unit).
func (s *Store) SyncFileFTS(path string) error {
	path = NormalizePath(path)
	if path == "" {
		return fmt.Errorf("store: sync file fts: path required")
	}
	f, err := s.GetFileByPath(path)
	if err != nil {
		return err
	}

	return s.runInTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM fts_docs WHERE entity_type = 'file' AND entity_id = ?`, f.ID); err != nil {
			return fmt.Errorf("store: delete file fts: %w", err)
		}
		// Drop symbols previously indexed for this path (by path column + type).
		if _, err := tx.Exec(`DELETE FROM fts_docs WHERE entity_type = 'symbol' AND path = ?`, path); err != nil {
			return fmt.Errorf("store: delete symbol fts: %w", err)
		}

		if err := insertFTS(tx, "file", f.ID, f.Path, "", f.Path, "", ""); err != nil {
			return err
		}

		symRows, err := tx.Query(`
			SELECT id, name, kind FROM symbols WHERE file_id = ?
		`, f.ID)
		if err != nil {
			return fmt.Errorf("store: list symbols for file fts: %w", err)
		}
		for symRows.Next() {
			var id, name, kind string
			if err := symRows.Scan(&id, &name, &kind); err != nil {
				symRows.Close()
				return fmt.Errorf("store: scan symbol for file fts: %w", err)
			}
			if err := insertFTS(tx, "symbol", id, name, "", path, name, kind); err != nil {
				symRows.Close()
				return err
			}
		}
		symRows.Close()
		if err := symRows.Err(); err != nil {
			return err
		}
		return nil
	})
}
