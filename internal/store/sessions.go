package store

import (
	"database/sql"
	"fmt"
)

// Session is one agent/user work session with spawn lineage (#137):
// who ran it, under which parent session, spawned by whom.
type Session struct {
	ID              string `json:"id"`
	Actor           string `json:"actor,omitempty"`
	Model           string `json:"model,omitempty"`
	ParentSessionID string `json:"parent_session_id,omitempty"`
	SpawnedBy       string `json:"spawned_by,omitempty"`
	StartedAt       string `json:"started_at,omitempty"`
	EndedAt         string `json:"ended_at,omitempty"`
	Summary         string `json:"summary,omitempty"`
}

const sessionCols = `id, actor, model, parent_session_id, spawned_by, started_at, ended_at, summary`

func scanSession(scan func(...any) error) (Session, error) {
	var s Session
	err := scan(&s.ID, &s.Actor, &s.Model, &s.ParentSessionID, &s.SpawnedBy, &s.StartedAt, &s.EndedAt, &s.Summary)
	return s, err
}

// UpsertSession inserts or enriches a session: non-empty fields win,
// empty fields never erase recorded lineage, started_at is first-seen.
func (s *Store) UpsertSession(in Session) (Session, error) {
	if in.ID == "" {
		return Session{}, fmt.Errorf("store: session id required")
	}
	if in.StartedAt == "" {
		in.StartedAt = nowRFC3339()
	}
	_, err := s.db.Exec(`INSERT INTO sessions(`+sessionCols+`) VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			actor = CASE WHEN excluded.actor != '' THEN excluded.actor ELSE sessions.actor END,
			model = CASE WHEN excluded.model != '' THEN excluded.model ELSE sessions.model END,
			parent_session_id = CASE WHEN excluded.parent_session_id != '' THEN excluded.parent_session_id ELSE sessions.parent_session_id END,
			spawned_by = CASE WHEN excluded.spawned_by != '' THEN excluded.spawned_by ELSE sessions.spawned_by END,
			ended_at = CASE WHEN excluded.ended_at != '' THEN excluded.ended_at ELSE sessions.ended_at END,
			summary = CASE WHEN excluded.summary != '' THEN excluded.summary ELSE sessions.summary END`,
		in.ID, in.Actor, in.Model, in.ParentSessionID, in.SpawnedBy, in.StartedAt, in.EndedAt, in.Summary)
	if err != nil {
		return Session{}, fmt.Errorf("store: upsert session: %w", err)
	}
	return s.GetSession(in.ID)
}

// RestoreSession inserts a seed session verbatim (no timestamp minting).
func (s *Store) RestoreSession(in Session) error {
	_, err := s.db.Exec(`INSERT INTO sessions(`+sessionCols+`) VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET actor=excluded.actor, model=excluded.model,
		parent_session_id=excluded.parent_session_id, spawned_by=excluded.spawned_by,
		started_at=excluded.started_at, ended_at=excluded.ended_at, summary=excluded.summary`,
		in.ID, in.Actor, in.Model, in.ParentSessionID, in.SpawnedBy, in.StartedAt, in.EndedAt, in.Summary)
	if err != nil {
		return fmt.Errorf("store: restore session: %w", err)
	}
	return nil
}

func (s *Store) GetSession(id string) (Session, error) {
	row := s.db.QueryRow(`SELECT `+sessionCols+` FROM sessions WHERE id = ?`, id)
	out, err := scanSession(row.Scan)
	if err == sql.ErrNoRows {
		return Session{}, notFound("session", id)
	}
	if err != nil {
		return Session{}, fmt.Errorf("store: get session: %w", err)
	}
	return out, nil
}

func (s *Store) ListSessions() ([]Session, error) {
	rows, err := s.db.Query(`SELECT ` + sessionCols + ` FROM sessions ORDER BY started_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: list sessions: %w", err)
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		v, err := scanSession(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
