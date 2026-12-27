package store

import (
	"database/sql"
	"fmt"
)

// ActorClaim is one advisory presence claim (#139/#140): session/actor
// is working on TaskID and/or Path (a project-relative path or glob)
// until ExpiresAt, unless released earlier. Claims warn, never lock.
type ActorClaim struct {
	ID         string `json:"id"`
	SessionID  string `json:"session_id,omitempty"`
	Actor      string `json:"actor,omitempty"`
	TaskID     string `json:"task_id,omitempty"`
	Path       string `json:"path,omitempty"`
	Note       string `json:"note,omitempty"`
	ClaimedAt  string `json:"claimed_at,omitempty"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	ReleasedAt string `json:"released_at,omitempty"`
}

const actorClaimCols = `id, session_id, actor, task_id, path, note, claimed_at, expires_at, released_at`

func scanActorClaim(scan func(...any) error) (ActorClaim, error) {
	var c ActorClaim
	err := scan(&c.ID, &c.SessionID, &c.Actor, &c.TaskID, &c.Path, &c.Note,
		&c.ClaimedAt, &c.ExpiresAt, &c.ReleasedAt)
	return c, err
}

// UpsertActorClaim inserts or replaces a claim verbatim (domain owns
// timestamps/expiry semantics; seed restore uses the same path).
func (s *Store) UpsertActorClaim(in ActorClaim) (ActorClaim, error) {
	if in.ID == "" {
		return ActorClaim{}, fmt.Errorf("store: actor claim id required")
	}
	_, err := s.db.Exec(`INSERT INTO actor_claims(`+actorClaimCols+`) VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET session_id=excluded.session_id, actor=excluded.actor,
			task_id=excluded.task_id, path=excluded.path, note=excluded.note,
			claimed_at=excluded.claimed_at, expires_at=excluded.expires_at,
			released_at=excluded.released_at`,
		in.ID, in.SessionID, in.Actor, in.TaskID, in.Path, in.Note,
		in.ClaimedAt, in.ExpiresAt, in.ReleasedAt)
	if err != nil {
		return ActorClaim{}, fmt.Errorf("store: upsert actor claim: %w", err)
	}
	return s.GetActorClaim(in.ID)
}

func (s *Store) GetActorClaim(id string) (ActorClaim, error) {
	row := s.db.QueryRow(`SELECT `+actorClaimCols+` FROM actor_claims WHERE id = ?`, id)
	out, err := scanActorClaim(row.Scan)
	if err == sql.ErrNoRows {
		return ActorClaim{}, notFound("actor_claim", id)
	}
	if err != nil {
		return ActorClaim{}, fmt.Errorf("store: get actor claim: %w", err)
	}
	return out, nil
}

// ListActorClaims returns every claim (active, expired, released),
// oldest first; domain filters by expiry.
func (s *Store) ListActorClaims() ([]ActorClaim, error) {
	rows, err := s.db.Query(`SELECT ` + actorClaimCols + ` FROM actor_claims ORDER BY claimed_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: list actor claims: %w", err)
	}
	defer rows.Close()
	out := []ActorClaim{}
	for rows.Next() {
		v, err := scanActorClaim(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
