package store

import (
	"database/sql"
	"fmt"

	"github.com/google/uuid"
)

// Minimal persistence for the B2 bridge types (see changes_bridge.go).
// Tables still exist via untouched migrations; delete with the bridge.

func scanChange(row interface{ Scan(...any) error }) (Change, error) {
	var c Change
	var lastVerified sql.NullString
	err := row.Scan(&c.ID, &c.TaskID, &c.GitCommit, &c.ParentChangeID, &c.Actor,
		&c.Reason, &c.Status, &c.SourceType, &c.Confidence, &c.CreatedAt,
		&c.UpdatedAt, &lastVerified)
	if err != nil {
		return Change{}, err
	}
	c.LastVerifiedAt = nullStrPtr(lastVerified)
	return c, nil
}

const changeCols = `id, task_id, git_commit, parent_change_id, actor, reason, status,
	source_type, confidence, created_at, updated_at, last_verified_at`

func (s *Store) UpsertChange(c Change) (Change, error) {
	now := nowRFC3339()
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	if c.TaskID == "" {
		return Change{}, fmt.Errorf("store: upsert change: task_id required")
	}
	if c.Status == "" {
		c.Status = ChangeStatusOpen
	}
	if c.CreatedAt == "" {
		c.CreatedAt = now
	}
	c.UpdatedAt = now
	_, err := s.db.Exec(`INSERT INTO changes(`+changeCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET task_id=excluded.task_id,
			git_commit=excluded.git_commit, parent_change_id=excluded.parent_change_id,
			actor=excluded.actor, reason=excluded.reason, status=excluded.status,
			source_type=excluded.source_type, confidence=excluded.confidence,
			updated_at=excluded.updated_at, last_verified_at=excluded.last_verified_at`,
		c.ID, c.TaskID, c.GitCommit, c.ParentChangeID, c.Actor, c.Reason, c.Status,
		c.SourceType, c.Confidence, c.CreatedAt, c.UpdatedAt, nullStr(c.LastVerifiedAt))
	if err != nil {
		return Change{}, fmt.Errorf("store: upsert change: %w", err)
	}
	return s.GetChange(c.ID)
}

func (s *Store) getChange(id string) (Change, error) {
	c, err := scanChange(s.db.QueryRow(`SELECT `+changeCols+` FROM changes WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return Change{}, notFound("change", id)
	}
	return c, err
}

func (s *Store) ListChangesByTaskIDReal(taskID string) ([]Change, error) {
	rows, err := s.db.Query(`SELECT `+changeCols+` FROM changes WHERE task_id = ? ORDER BY created_at, id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		c, err := scanChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) InsertChangePath(p ChangePath) (ChangePath, error) {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO change_paths(change_id, path, status, symbol_id)
		VALUES (?, ?, ?, ?)`, p.ChangeID, p.Path, p.Status, p.SymbolID)
	return p, err
}

func (s *Store) listChangePathsReal(changeID string) ([]ChangePath, error) {
	rows, err := s.db.Query(`SELECT change_id, path, status, symbol_id FROM change_paths
		WHERE change_id = ? ORDER BY path`, changeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChangePath{}
	for rows.Next() {
		var p ChangePath
		var status, symbol sql.NullString
		if err := rows.Scan(&p.ChangeID, &p.Path, &status, &symbol); err != nil {
			return nil, err
		}
		p.Status, p.SymbolID = status.String, symbol.String
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) UpsertEffect(e Effect) (Effect, error) {
	now := nowRFC3339()
	if e.ID == "" {
		e.ID = uuid.NewString()
	}
	if e.CreatedAt == "" {
		e.CreatedAt = now
	}
	e.UpdatedAt = now
	_, err := s.db.Exec(`INSERT INTO effects(id, change_id, dimension, expected, actual,
			comparison, confidence, source_type, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET expected=excluded.expected, actual=excluded.actual,
			comparison=excluded.comparison, confidence=excluded.confidence,
			source_type=excluded.source_type, updated_at=excluded.updated_at`,
		e.ID, e.ChangeID, e.Dimension, e.Expected, e.Actual, e.Comparison,
		e.Confidence, e.SourceType, e.CreatedAt, e.UpdatedAt)
	if err != nil {
		return Effect{}, fmt.Errorf("store: upsert effect: %w", err)
	}
	return s.GetEffect(e.ID)
}

func (s *Store) getEffect(id string) (Effect, error) {
	var e Effect
	err := s.db.QueryRow(`SELECT id, change_id, dimension, expected, actual, comparison,
		confidence, source_type, created_at, updated_at FROM effects WHERE id = ?`, id).
		Scan(&e.ID, &e.ChangeID, &e.Dimension, &e.Expected, &e.Actual, &e.Comparison,
			&e.Confidence, &e.SourceType, &e.CreatedAt, &e.UpdatedAt)
	if err == sql.ErrNoRows {
		return Effect{}, notFound("effect", id)
	}
	return e, err
}

func (s *Store) ListEffectsByChangeID(changeID string) ([]Effect, error) {
	rows, err := s.db.Query(`SELECT id, change_id, dimension, expected, actual, comparison,
		confidence, source_type, created_at, updated_at FROM effects
		WHERE change_id = ? ORDER BY created_at, id`, changeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Effect{}
	for rows.Next() {
		var e Effect
		if err := rows.Scan(&e.ID, &e.ChangeID, &e.Dimension, &e.Expected, &e.Actual,
			&e.Comparison, &e.Confidence, &e.SourceType, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
