package store

import (
	"database/sql"
	"fmt"
	"path"
	"strings"
)

// Decision governance vocabulary (mig 030).
const (
	AuthorityUser        = "user"
	AuthorityAgent       = "agent"
	AuthorityProvisional = "provisional"

	LifecycleProposed   = "proposed"
	LifecycleAccepted   = "accepted"
	LifecycleSuperseded = "superseded"
	LifecycleRejected   = "rejected"
	LifecycleRetired    = "retired"

	RelKindRefines       = "refines"
	RelKindConstrains    = "constrains"
	RelKindDependsOn     = "depends_on"
	RelKindConflictsWith = "conflicts_with"
	RelKindSupersedes    = "supersedes"
)

// DecisionRelation is one typed decision->decision edge.
type DecisionRelation struct {
	FromID    string `json:"from_id"`
	ToID      string `json:"to_id"`
	Kind      string `json:"kind"`
	CreatedAt string `json:"created_at,omitempty"`
}

// DecisionScope is one applies_to path glob governing code.
type DecisionScope struct {
	DecisionID string `json:"decision_id"`
	Pattern    string `json:"pattern"`
	CreatedAt  string `json:"created_at,omitempty"`
}

const decisionCols = `id, short_id, title, body, source_type, confidence, status, created_at, updated_at, last_verified_at,
	parent_id, layer, rule, decided_by, decided_by_model, change_authority, lifecycle, superseded_by_id, needs_review, session_id, parent_session_id, spawned_by`

func scanDecision(scan func(...any) error) (Decision, error) {
	var d Decision
	var lastVerified, parentID, supersededBy, shortID sql.NullString
	var needsReview int
	err := scan(&d.ID, &shortID, &d.Title, &d.Body, &d.SourceType, &d.Confidence, &d.Status,
		&d.CreatedAt, &d.UpdatedAt, &lastVerified,
		&parentID, &d.Layer, &d.Rule, &d.DecidedBy, &d.DecidedByModel, &d.ChangeAuthority, &d.Lifecycle,
		&supersededBy, &needsReview, &d.SessionID, &d.ParentSessionID, &d.SpawnedBy)
	if err != nil {
		return Decision{}, err
	}
	d.LastVerifiedAt = nullStrPtr(lastVerified)
	d.ShortID = shortID.String
	if parentID.Valid {
		d.ParentID = parentID.String
	}
	if supersededBy.Valid {
		d.SupersededByID = supersededBy.String
	}
	d.NeedsReview = needsReview != 0
	return d, nil
}

// ListDecisions returns all decisions ordered by layer, short-id
// number (stable human order), created_at, id.
func (s *Store) ListDecisions() ([]Decision, error) {
	rows, err := s.db.Query(`SELECT ` + decisionCols + ` FROM decisions ORDER BY layer ASC, COALESCE(CAST(substr(short_id, 2) AS INTEGER), 999999999) ASC, created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: list decisions: %w", err)
	}
	defer rows.Close()
	out := []Decision{}
	for rows.Next() {
		d, err := scanDecision(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("store: scan decision: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListDecisionsLimited kept for existing callers; limit<0 unbounded.
func (s *Store) ListDecisionsLimited(limit int) ([]Decision, error) {
	all, err := s.ListDecisions()
	if err != nil || limit < 0 {
		return all, err
	}
	if limit < len(all) {
		return all[:limit], nil
	}
	return all, nil
}

// DecisionChildren returns direct children of a decision.
func (s *Store) DecisionChildren(parentID string) ([]Decision, error) {
	all, err := s.ListDecisions()
	if err != nil {
		return nil, err
	}
	out := []Decision{}
	for _, d := range all {
		if d.ParentID == parentID {
			out = append(out, d)
		}
	}
	return out, nil
}

// DecisionAncestors returns the parent chain, root first, excluding id itself.
func (s *Store) DecisionAncestors(id string) ([]Decision, error) {
	byID, err := s.decisionByID()
	if err != nil {
		return nil, err
	}
	var chain []Decision
	seen := map[string]bool{id: true}
	cur, ok := byID[id]
	if !ok {
		return nil, notFound("decision", id)
	}
	for cur.ParentID != "" {
		if seen[cur.ParentID] {
			return nil, fmt.Errorf("store: decision parent cycle at %q", cur.ParentID)
		}
		seen[cur.ParentID] = true
		parent, ok := byID[cur.ParentID]
		if !ok {
			break // dangling parent: stop, do not invent
		}
		chain = append([]Decision{parent}, chain...)
		cur = parent
	}
	if chain == nil {
		chain = []Decision{}
	}
	return chain, nil
}

// DecisionDescendants returns all transitive children (BFS, layer order).
func (s *Store) DecisionDescendants(id string) ([]Decision, error) {
	all, err := s.ListDecisions()
	if err != nil {
		return nil, err
	}
	children := map[string][]Decision{}
	for _, d := range all {
		if d.ParentID != "" {
			children[d.ParentID] = append(children[d.ParentID], d)
		}
	}
	out := []Decision{}
	seen := map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, c := range children[cur] {
			if seen[c.ID] {
				continue
			}
			seen[c.ID] = true
			out = append(out, c)
			queue = append(queue, c.ID)
		}
	}
	return out, nil
}

func (s *Store) decisionByID() (map[string]Decision, error) {
	all, err := s.ListDecisions()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]Decision, len(all))
	for _, d := range all {
		byID[d.ID] = d
	}
	return byID, nil
}

// InsertDecisionRelation adds a typed edge (idempotent).
func (s *Store) InsertDecisionRelation(r DecisionRelation) error {
	if r.CreatedAt == "" {
		r.CreatedAt = nowRFC3339()
	}
	_, err := s.db.Exec(`INSERT OR IGNORE INTO decision_relations(from_id,to_id,kind,created_at) VALUES (?,?,?,?)`,
		r.FromID, r.ToID, r.Kind, r.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: insert decision relation: %w", err)
	}
	return nil
}

// DeleteDecisionRelation removes one typed edge; reports whether it existed.
func (s *Store) DeleteDecisionRelation(fromID, kind, toID string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM decision_relations WHERE from_id=? AND kind=? AND to_id=?`, fromID, kind, toID)
	if err != nil {
		return false, fmt.Errorf("store: delete decision relation: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RetypeDecisionRelation changes an edge kind in place, preserving
// created_at; reports whether the old edge existed. If the new edge
// already exists, the old is simply removed.
func (s *Store) RetypeDecisionRelation(fromID, oldKind, newKind, toID string) (bool, error) {
	var created string
	err := s.db.QueryRow(`SELECT created_at FROM decision_relations WHERE from_id=? AND kind=? AND to_id=?`, fromID, oldKind, toID).Scan(&created)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, nil
		}
		return false, fmt.Errorf("store: retype decision relation: %w", err)
	}
	if _, err := s.db.Exec(`DELETE FROM decision_relations WHERE from_id=? AND kind=? AND to_id=?`, fromID, oldKind, toID); err != nil {
		return false, fmt.Errorf("store: retype decision relation: %w", err)
	}
	if err := s.InsertDecisionRelation(DecisionRelation{FromID: fromID, ToID: toID, Kind: newKind, CreatedAt: created}); err != nil {
		return false, err
	}
	return true, nil
}

// RestoreDecisionRelationCreatedAt sets an edge's created_at verbatim
// (seed import fidelity; auto-created parent edges stamp now first).
func (s *Store) RestoreDecisionRelationCreatedAt(fromID, kind, toID, createdAt string) error {
	if createdAt == "" {
		return nil
	}
	_, err := s.db.Exec(`UPDATE decision_relations SET created_at=? WHERE from_id=? AND kind=? AND to_id=?`, createdAt, fromID, kind, toID)
	if err != nil {
		return fmt.Errorf("store: restore relation created_at: %w", err)
	}
	return nil
}

// ListDecisionRelations returns all decision->decision edges.
func (s *Store) ListDecisionRelations() ([]DecisionRelation, error) {
	rows, err := s.db.Query(`SELECT from_id,to_id,kind,created_at FROM decision_relations ORDER BY created_at ASC, from_id ASC, to_id ASC, kind ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: list decision relations: %w", err)
	}
	defer rows.Close()
	out := []DecisionRelation{}
	for rows.Next() {
		var r DecisionRelation
		if err := rows.Scan(&r.FromID, &r.ToID, &r.Kind, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetDecisionScopes replaces a decision's applies_to patterns.
func (s *Store) SetDecisionScopes(decisionID string, patterns []string) error {
	if _, err := s.db.Exec(`DELETE FROM decision_scopes WHERE decision_id=?`, decisionID); err != nil {
		return fmt.Errorf("store: clear decision scopes: %w", err)
	}
	now := nowRFC3339()
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, err := s.db.Exec(`INSERT OR IGNORE INTO decision_scopes(decision_id,pattern,created_at) VALUES (?,?,?)`,
			decisionID, p, now); err != nil {
			return fmt.Errorf("store: insert decision scope: %w", err)
		}
	}
	return nil
}

// ListDecisionScopes returns all applies_to patterns.
func (s *Store) ListDecisionScopes() ([]DecisionScope, error) {
	rows, err := s.db.Query(`SELECT decision_id,pattern,created_at FROM decision_scopes ORDER BY decision_id ASC, pattern ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: list decision scopes: %w", err)
	}
	defer rows.Close()
	out := []DecisionScope{}
	for rows.Next() {
		var sc DecisionScope
		if err := rows.Scan(&sc.DecisionID, &sc.Pattern, &sc.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

// DecisionScopesFor returns patterns for one decision.
func (s *Store) DecisionScopesFor(decisionID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT pattern FROM decision_scopes WHERE decision_id=? ORDER BY pattern ASC`, decisionID)
	if err != nil {
		return nil, fmt.Errorf("store: decision scopes: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// MatchPathGlob reports whether an applies_to pattern governs a
// project-relative path. Semantics:
//   - `**` matches zero or more whole segments; `*`/`?` match within a segment.
//   - A pattern matching an ancestor directory governs everything under it
//     (app/**/signup* governs app/admin/signup/page.tsx).
//   - A pattern with no slash matches any single segment (basename-style).
//   - Leading ./ and trailing / are ignored on both sides.
func MatchPathGlob(pattern, p string) bool {
	pattern = cleanGlobPath(pattern)
	p = cleanGlobPath(p)
	if pattern == "" || p == "" {
		return false
	}
	patSegs := strings.Split(pattern, "/")
	pathSegs := strings.Split(p, "/")
	if len(patSegs) == 1 && patSegs[0] != "**" {
		for _, seg := range pathSegs {
			if ok, _ := path.Match(patSegs[0], seg); ok {
				return true
			}
		}
		return false
	}
	// Match against the path and each ancestor prefix.
	for n := len(pathSegs); n >= 1; n-- {
		if matchSegments(patSegs, pathSegs[:n]) {
			return true
		}
	}
	return false
}

func cleanGlobPath(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\\", "/"))
	s = strings.TrimPrefix(s, "./")
	s = strings.TrimSuffix(s, "/")
	return s
}

func matchSegments(pat, segs []string) bool {
	if len(pat) == 0 {
		return len(segs) == 0
	}
	if pat[0] == "**" {
		// ** consumes zero or more segments.
		for i := 0; i <= len(segs); i++ {
			if matchSegments(pat[1:], segs[i:]) {
				return true
			}
		}
		return false
	}
	if len(segs) == 0 {
		return false
	}
	ok, err := path.Match(pat[0], segs[0])
	if err != nil || !ok {
		return false
	}
	return matchSegments(pat[1:], segs[1:])
}

// GoverningDecisions returns accepted decisions whose applies_to scopes
// match path (direct matches only; ancestor inheritance is domain logic).
func (s *Store) GoverningDecisions(path string) ([]Decision, error) {
	scopes, err := s.ListDecisionScopes()
	if err != nil {
		return nil, err
	}
	matched := map[string]bool{}
	for _, sc := range scopes {
		if MatchPathGlob(sc.Pattern, path) {
			matched[sc.DecisionID] = true
		}
	}
	all, err := s.ListDecisions()
	if err != nil {
		return nil, err
	}
	out := []Decision{}
	for _, d := range all {
		if matched[d.ID] && d.Lifecycle == LifecycleAccepted {
			out = append(out, d)
		}
	}
	return out, nil
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
