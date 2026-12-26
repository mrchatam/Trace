package store

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Human short ids (mig 031): decisions D1,D2…, tasks T1…, goals G1…,
// assigned at creation, unique per kind within this project's store,
// stored alongside the UUID. Every id-accepting surface resolves refs
// through ResolveRef, which accepts, in priority order:
//
//  1. a short id (D3; case-insensitive),
//  2. an exact UUID/id,
//  3. a UUID prefix of at least 6 chars, when unambiguous,
//  4. an exact title, when unambiguous.
//
// Ambiguous prefixes/titles error with the candidate list (short id +
// title + UUID) so the caller can retry with a precise ref. Unknown refs
// error clearly and wrap ErrNotFound. Kinds without short ids
// (discovery, review, claim, …) still resolve by UUID/prefix/title.

// refKind describes one resolvable entity kind.
type refKind struct {
	kind       string // canonical entity type, e.g. "decision"
	table      string
	titleCol   string // column matched as exact title ("" = no title)
	shortCol   bool   // table has short_id
	shortPfx   string // "D" | "T" | "G" | ""
	createdCol bool   // table has created_at (candidate ordering)
}

var refKinds = map[string]refKind{
	"decision":    {kind: "decision", table: "decisions", titleCol: "title", shortCol: true, shortPfx: "D", createdCol: true},
	"task":        {kind: "task", table: "tasks", titleCol: "title", shortCol: true, shortPfx: "T", createdCol: true},
	"goal":        {kind: "goal", table: "goals", titleCol: "title", shortCol: true, shortPfx: "G", createdCol: true},
	"assumption":  {kind: "assumption", table: "assumptions", titleCol: "title", createdCol: true},
	"discovery":   {kind: "discovery", table: "discoveries", titleCol: "title", createdCol: true},
	"plan_change": {kind: "plan_change", table: "plan_changes", titleCol: "title", createdCol: true},
	"claim":       {kind: "claim", table: "claims", titleCol: "title", createdCol: true},
	"evidence":    {kind: "evidence", table: "evidence", titleCol: "title", createdCol: true},
	"review":      {kind: "review", table: "reviews", titleCol: "title", createdCol: true},
	"scope":       {kind: "scope", table: "scopes", titleCol: "title", createdCol: true},
	"uncertainty": {kind: "uncertainty", table: "uncertainties", titleCol: "title", createdCol: true},
	"hypothesis":  {kind: "hypothesis", table: "hypotheses", titleCol: "title", createdCol: true},
	"file":        {kind: "file", table: "files", titleCol: "path", createdCol: true},
	"symbol":      {kind: "symbol", table: "symbols", titleCol: "name"},
	// Child rows reachable from impact/review surfaces: prefix/title-less
	// kinds still resolve by exact id and unambiguous UUID prefix.
	"alternative": {kind: "alternative", table: "decision_alternatives", titleCol: "title", createdCol: true},
	"finding":     {kind: "finding", table: "decision_impact_findings", createdCol: true},
	"residual":    {kind: "residual", table: "review_residuals", createdCol: true},
}

// NormalizeRefKind maps aliases/plurals to a canonical ref kind, or ""
// when the kind is not resolvable (e.g. "session", free-form recorder
// entity types).
func NormalizeRefKind(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	k = strings.ReplaceAll(k, "-", "_")
	switch k {
	case "planchange":
		k = "plan_change"
	case "decisions":
		k = "decision"
	case "tasks":
		k = "task"
	case "goals":
		k = "goal"
	case "assumptions":
		k = "assumption"
	case "discoveries":
		k = "discovery"
	case "claims":
		k = "claim"
	case "reviews":
		k = "review"
	case "scopes":
		k = "scope"
	case "files":
		k = "file"
	case "symbols":
		k = "symbol"
	case "alternatives", "decision_alternative":
		k = "alternative"
	case "findings", "decision_impact_finding", "impact_finding":
		k = "finding"
	case "residuals", "review_residual":
		k = "residual"
	}
	if _, ok := refKinds[k]; ok {
		return k
	}
	return ""
}

// ShortIDPrefix returns the short-id prefix for a kind ("D"/"T"/"G"),
// or "" for kinds without short ids.
func ShortIDPrefix(kind string) string {
	if rk, ok := refKinds[NormalizeRefKind(kind)]; ok {
		return rk.shortPfx
	}
	return ""
}

var shortIDPattern = regexp.MustCompile(`^[DTGdtg][1-9][0-9]*$`)

// ValidShortID reports whether s is a well-formed short id for kind
// (right prefix letter, positive number, no leading zero).
func ValidShortID(kind, s string) bool {
	pfx := ShortIDPrefix(kind)
	if pfx == "" {
		return false
	}
	s = strings.TrimSpace(s)
	return shortIDPattern.MatchString(s) && strings.EqualFold(s[:1], pfx)
}

// RefCandidate is one row an ambiguous ref could mean.
type RefCandidate struct {
	Kind    string
	ID      string
	ShortID string
	Title   string
}

func (c RefCandidate) String() string {
	label := c.ShortID
	if label == "" {
		label = c.Kind
	}
	if c.Title != "" {
		return fmt.Sprintf("%s %q (%s)", label, c.Title, c.ID)
	}
	return fmt.Sprintf("%s (%s)", label, c.ID)
}

// AmbiguousRefError is returned when a prefix/title matches several rows.
type AmbiguousRefError struct {
	Kind       string
	Ref        string
	Candidates []RefCandidate
}

func (e *AmbiguousRefError) Error() string {
	parts := make([]string, len(e.Candidates))
	for i, c := range e.Candidates {
		parts[i] = c.String()
	}
	return fmt.Sprintf("store: ambiguous %s reference %q matches %d rows: %s — retry with a short id or full UUID",
		e.Kind, e.Ref, len(e.Candidates), strings.Join(parts, "; "))
}

// IsAmbiguousRef reports whether err is an ambiguous-reference error.
func IsAmbiguousRef(err error) bool {
	var amb *AmbiguousRefError
	return errors.As(err, &amb)
}

var uuidPrefixPattern = regexp.MustCompile(`^[0-9a-fA-F][0-9a-fA-F-]*$`)

// ResolveRef resolves a user-supplied reference to the row's UUID.
// kind is an entity type (decision|task|goal|discovery|review|…);
// ref is a short id, UUID, UUID prefix (>=6 chars), or exact title.
func (s *Store) ResolveRef(kind, ref string) (string, error) {
	canon := NormalizeRefKind(kind)
	if canon == "" {
		return "", fmt.Errorf("store: resolve ref: unknown kind %q", kind)
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("store: resolve %s ref: empty reference", canon)
	}
	rk := refKinds[canon]

	// 1. Short id (only for D/T/G kinds; a D-ref for a task is unknown,
	// not a title, so it cannot silently mean something else).
	if rk.shortCol && shortIDPattern.MatchString(ref) {
		if !strings.EqualFold(ref[:1], rk.shortPfx) {
			return "", s.unknownRef(rk, ref)
		}
		rows, err := s.queryRefCandidates(rk, `short_id = ? COLLATE NOCASE`, strings.ToUpper(ref))
		if err != nil {
			return "", err
		}
		if len(rows) == 1 {
			return rows[0].ID, nil
		}
		return "", s.unknownRef(rk, ref)
	}

	// 2. Exact id.
	rows, err := s.queryRefCandidates(rk, `id = ?`, ref)
	if err != nil {
		return "", err
	}
	if len(rows) == 1 {
		return rows[0].ID, nil
	}

	// 3. UUID prefix, at least 6 chars, hex/dash only.
	if len(ref) >= 6 && uuidPrefixPattern.MatchString(ref) {
		rows, err := s.queryRefCandidates(rk, `substr(lower(id), 1, ?) = ?`, len(ref), strings.ToLower(ref))
		if err != nil {
			return "", err
		}
		if len(rows) == 1 {
			return rows[0].ID, nil
		}
		if len(rows) > 1 {
			return "", &AmbiguousRefError{Kind: canon, Ref: ref, Candidates: rows}
		}
		// No prefix match: fall through to exact title (a title may
		// legitimately look like a hex string).
	}

	// 4. Exact title.
	if rk.titleCol != "" {
		rows, err := s.queryRefCandidates(rk, rk.titleCol+` = ?`, ref)
		if err != nil {
			return "", err
		}
		if len(rows) == 1 {
			return rows[0].ID, nil
		}
		if len(rows) > 1 {
			return "", &AmbiguousRefError{Kind: canon, Ref: ref, Candidates: rows}
		}
	}
	// Scope slug is a natural exact handle too.
	if canon == "scope" {
		rows, err := s.queryRefCandidates(rk, `slug = ?`, ref)
		if err != nil {
			return "", err
		}
		if len(rows) == 1 {
			return rows[0].ID, nil
		}
	}
	return "", s.unknownRef(rk, ref)
}

func (s *Store) unknownRef(rk refKind, ref string) error {
	hint := "a UUID, a UUID prefix of at least 6 chars, or an exact title"
	if rk.shortPfx != "" {
		hint = fmt.Sprintf("a short id (%s<n>), %s", rk.shortPfx, hint)
	}
	return fmt.Errorf("store: unknown %s reference %q: use %s: %w", rk.kind, ref, hint, ErrNotFound)
}

func (s *Store) queryRefCandidates(rk refKind, where string, args ...any) ([]RefCandidate, error) {
	shortExpr := `''`
	if rk.shortCol {
		shortExpr = `COALESCE(short_id, '')`
	}
	titleExpr := `''`
	if rk.titleCol != "" {
		titleExpr = rk.titleCol
	}
	order := `id ASC`
	if rk.createdCol {
		order = `created_at ASC, id ASC`
	}
	q := fmt.Sprintf(`SELECT id, %s, %s FROM %s WHERE %s ORDER BY %s`,
		shortExpr, titleExpr, rk.table, where, order)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: resolve %s ref: %w", rk.kind, err)
	}
	defer rows.Close()
	var out []RefCandidate
	for rows.Next() {
		c := RefCandidate{Kind: rk.kind}
		if err := rows.Scan(&c.ID, &c.ShortID, &c.Title); err != nil {
			return nil, fmt.Errorf("store: resolve %s ref scan: %w", rk.kind, err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ResolveRefAny resolves a ref whose kind is not known up front (link
// from-sides). kinds are tried in order. An exact UUID keeps legacy
// probe-order semantics (first kind containing it wins — the same UUID
// can legitimately exist as e.g. a discovery and its promoted task).
// Short ids resolve only in their own kind. Title/prefix refs matching
// rows in several kinds are ambiguous and error with all candidates.
func (s *Store) ResolveRefAny(kinds []string, ref string) (kind, id string, err error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", "", fmt.Errorf("store: resolve ref: empty reference")
	}
	// Short id: prefix letter names the kind.
	if shortIDPattern.MatchString(ref) {
		for _, k := range kinds {
			if ShortIDPrefix(k) != "" && strings.EqualFold(ref[:1], ShortIDPrefix(k)) {
				id, err := s.ResolveRef(k, ref)
				return NormalizeRefKind(k), id, err
			}
		}
		return "", "", fmt.Errorf("store: unknown reference %q: short id kind is not one of %s: %w",
			ref, strings.Join(kinds, "|"), ErrNotFound)
	}
	// Exact UUID: legacy probe order.
	for _, k := range kinds {
		rk := refKinds[NormalizeRefKind(k)]
		rows, err := s.queryRefCandidates(rk, `id = ?`, ref)
		if err != nil {
			return "", "", err
		}
		if len(rows) == 1 {
			return rk.kind, rows[0].ID, nil
		}
	}
	// Prefix/title: collect across kinds; >1 distinct row is ambiguous.
	var found []RefCandidate
	for _, k := range kinds {
		id, err := s.ResolveRef(k, ref)
		if err == nil {
			rk := refKinds[NormalizeRefKind(k)]
			rows, qerr := s.queryRefCandidates(rk, `id = ?`, id)
			if qerr != nil {
				return "", "", qerr
			}
			found = append(found, rows...)
			continue
		}
		var amb *AmbiguousRefError
		if errors.As(err, &amb) {
			found = append(found, amb.Candidates...)
			continue
		}
		if !errors.Is(err, ErrNotFound) {
			return "", "", err
		}
	}
	if len(found) == 1 {
		return found[0].Kind, found[0].ID, nil
	}
	if len(found) > 1 {
		return "", "", &AmbiguousRefError{Kind: strings.Join(kinds, "|"), Ref: ref, Candidates: found}
	}
	return "", "", fmt.Errorf("store: unknown reference %q (looked in %s): use a short id (D<n>/T<n>/G<n>), a UUID, a UUID prefix of at least 6 chars, or an exact title: %w",
		ref, strings.Join(kinds, "|"), ErrNotFound)
}

// --- allocation -----------------------------------------------------------
// Allocation runs inside the caller's transaction (upserts wrap
// themselves in WithTx), under the single-writer store lock, and bumps
// short_id_counters in the same tx as the insert.

// assignShortID decides the short_id for a row being upserted:
//   - existing row (same UUID): keep its stored short id, never clobber;
//   - new row with a requested short id (seed import) that is free: keep
//     it and advance the counter past it;
//   - new row whose requested short id is taken by a different UUID
//     (seed collision): allocate fresh (caller reports the remap by
//     comparing requested vs returned);
//   - otherwise allocate the next counter value.
//
// requested must already be validated (ValidShortID) by the caller when
// non-empty; an invalid requested value is an error here too.
func (s *Store) assignShortID(kind, id, requested string) (string, error) {
	rk := refKinds[NormalizeRefKind(kind)]
	if rk.shortPfx == "" {
		return "", fmt.Errorf("store: kind %q has no short ids", kind)
	}
	requested = strings.ToUpper(strings.TrimSpace(requested))
	if requested != "" && !ValidShortID(kind, requested) {
		return "", fmt.Errorf("store: invalid short_id %q for %s (want %s<n>)", requested, rk.kind, rk.shortPfx)
	}
	// Existing row keeps its short id.
	var existing sql.NullString
	err := s.db.QueryRow(`SELECT short_id FROM `+rk.table+` WHERE id = ?`, id).Scan(&existing)
	if err == nil {
		if existing.Valid && existing.String != "" {
			return existing.String, nil
		}
		// Row exists but has no short id (pre-031 row written by raw SQL):
		// fall through and assign one; the upsert's ON CONFLICT clause
		// fills short_id only when it is currently empty.
	} else if err != sql.ErrNoRows {
		return "", fmt.Errorf("store: short_id lookup %s: %w", rk.kind, err)
	}
	if requested != "" {
		var holder string
		err := s.db.QueryRow(`SELECT id FROM `+rk.table+` WHERE short_id = ?`, requested).Scan(&holder)
		if err == sql.ErrNoRows {
			if err := s.bumpShortIDCounter(rk, shortIDNumber(requested)); err != nil {
				return "", err
			}
			return requested, nil
		}
		if err != nil {
			return "", fmt.Errorf("store: short_id holder lookup %s: %w", rk.kind, err)
		}
		if holder == id {
			return requested, nil
		}
		// Collision with a different UUID: allocate fresh below.
	}
	return s.nextShortID(rk)
}

func shortIDNumber(shortID string) int {
	n, _ := strconv.Atoi(shortID[1:])
	return n
}

// nextShortID allocates counter+1 (never below max existing + 1, so a
// preserved seed id or manual row cannot be reissued) and records it.
func (s *Store) nextShortID(rk refKind) (string, error) {
	var counter int
	err := s.db.QueryRow(`SELECT last_value FROM short_id_counters WHERE kind = ?`, rk.kind).Scan(&counter)
	if err == sql.ErrNoRows {
		counter = 0
	} else if err != nil {
		return "", fmt.Errorf("store: short_id counter %s: %w", rk.kind, err)
	}
	var maxExisting int
	err = s.db.QueryRow(`SELECT COALESCE(MAX(CAST(substr(short_id, 2) AS INTEGER)), 0) FROM ` + rk.table +
		` WHERE short_id IS NOT NULL AND short_id != ''`).Scan(&maxExisting)
	if err != nil {
		return "", fmt.Errorf("store: short_id max %s: %w", rk.kind, err)
	}
	next := counter
	if maxExisting > next {
		next = maxExisting
	}
	next++
	if err := s.bumpShortIDCounter(rk, next); err != nil {
		return "", err
	}
	return rk.shortPfx + strconv.Itoa(next), nil
}

func (s *Store) bumpShortIDCounter(rk refKind, atLeast int) error {
	_, err := s.db.Exec(`
		INSERT INTO short_id_counters(kind, last_value) VALUES (?, ?)
		ON CONFLICT(kind) DO UPDATE SET last_value = MAX(last_value, excluded.last_value)
	`, rk.kind, atLeast)
	if err != nil {
		return fmt.Errorf("store: bump short_id counter %s: %w", rk.kind, err)
	}
	return nil
}

// ShortIDFor returns the short id of a row, or "" for kinds without
// short ids / missing rows.
func (s *Store) ShortIDFor(kind, id string) string {
	rk, ok := refKinds[NormalizeRefKind(kind)]
	if !ok || !rk.shortCol {
		return ""
	}
	var shortID sql.NullString
	err := s.db.QueryRow(`SELECT short_id FROM `+rk.table+` WHERE id = ?`, id).Scan(&shortID)
	if err != nil {
		return ""
	}
	return shortID.String
}

// PeekNextShortIDs predicts the next n short ids for a kind without
// allocating them (batch dry-run). Prediction matches allocation
// unless another writer creates rows in between.
func (s *Store) PeekNextShortIDs(kind string, n int) ([]string, error) {
	rk, ok := refKinds[NormalizeRefKind(kind)]
	if !ok || !rk.shortCol {
		return nil, fmt.Errorf("store: kind %q has no short ids", kind)
	}
	var counter int
	err := s.db.QueryRow(`SELECT last_value FROM short_id_counters WHERE kind = ?`, rk.kind).Scan(&counter)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("store: short_id counter %s: %w", rk.kind, err)
	}
	var maxExisting int
	err = s.db.QueryRow(`SELECT COALESCE(MAX(CAST(substr(short_id, 2) AS INTEGER)), 0) FROM ` + rk.table +
		` WHERE short_id IS NOT NULL AND short_id != ''`).Scan(&maxExisting)
	if err != nil {
		return nil, fmt.Errorf("store: short_id max %s: %w", rk.kind, err)
	}
	next := counter
	if maxExisting > next {
		next = maxExisting
	}
	out := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, rk.shortPfx+strconv.Itoa(next+i))
	}
	return out, nil
}
