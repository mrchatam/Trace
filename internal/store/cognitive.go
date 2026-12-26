package store

import (
	"database/sql"
	"fmt"

	"github.com/google/uuid"
)

// Decision reconsideration trigger vocabulary.
const (
	ReconsiderTriggerContradictedEffect    = "contradicted_effect"
	ReconsiderTriggerNewEvidence           = "new_evidence"
	ReconsiderTriggerInvalidatedAssumption = "invalidated_assumption"
)

// Decision reconsideration status: OPEN = watch; FIRED = trigger satisfied now.
const (
	ReconsiderStatusOpen  = "OPEN"
	ReconsiderStatusFired = "FIRED"
)

// DecisionReconsideration is an append-only child row on a decision.
type DecisionReconsideration struct {
	ID           string
	DecisionID   string
	Trigger      string
	Status       string
	Reason       string
	RelatedType  string
	RelatedID    string
	ReconsiderAt string
	CreatedAt    string
}

// InsertDecisionReconsideration appends a reconsideration row. Empty ID allocates a UUID.
// There is no update/delete API (Law 11).
func (s *Store) InsertDecisionReconsideration(r DecisionReconsideration) (DecisionReconsideration, error) {
	now := nowRFC3339()
	if r.DecisionID == "" {
		return DecisionReconsideration{}, fmt.Errorf("store: insert decision reconsideration: decision_id required")
	}
	if r.Trigger == "" {
		return DecisionReconsideration{}, fmt.Errorf("store: insert decision reconsideration: trigger required")
	}
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	if r.Status == "" {
		r.Status = ReconsiderStatusFired
	}
	if r.ReconsiderAt == "" {
		r.ReconsiderAt = now
	}
	if r.CreatedAt == "" {
		r.CreatedAt = now
	}

	_, err := s.db.Exec(`
		INSERT INTO decision_reconsiderations(
			id, decision_id, trigger, status, reason, related_type, related_id,
			reconsider_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, r.ID, r.DecisionID, r.Trigger, r.Status, r.Reason, r.RelatedType, r.RelatedID,
		r.ReconsiderAt, r.CreatedAt)
	if err != nil {
		return DecisionReconsideration{}, fmt.Errorf("store: insert decision reconsideration: %w", err)
	}
	return s.GetDecisionReconsideration(r.ID)
}

// GetDecisionReconsideration loads a reconsideration by id.
func (s *Store) GetDecisionReconsideration(id string) (DecisionReconsideration, error) {
	if id == "" {
		return DecisionReconsideration{}, fmt.Errorf("store: get decision reconsideration: id required")
	}
	var r DecisionReconsideration
	err := s.db.QueryRow(`
		SELECT id, decision_id, trigger, status, reason, related_type, related_id,
			reconsider_at, created_at
		FROM decision_reconsiderations WHERE id = ?
	`, id).Scan(
		&r.ID, &r.DecisionID, &r.Trigger, &r.Status, &r.Reason, &r.RelatedType, &r.RelatedID,
		&r.ReconsiderAt, &r.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return DecisionReconsideration{}, notFound("decision_reconsideration", id)
	}
	if err != nil {
		return DecisionReconsideration{}, fmt.Errorf("store: get decision reconsideration: %w", err)
	}
	return r, nil
}

// ListAllDecisionReconsiderations returns every decision reconsideration row.
func (s *Store) ListAllDecisionReconsiderations() ([]DecisionReconsideration, error) {
	rows, err := s.db.Query(`
		SELECT id, decision_id, trigger, status, reason, related_type, related_id,
			reconsider_at, created_at
		FROM decision_reconsiderations
		ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("store: list all decision reconsiderations: %w", err)
	}
	defer rows.Close()
	var out []DecisionReconsideration
	for rows.Next() {
		var r DecisionReconsideration
		if err := rows.Scan(
			&r.ID, &r.DecisionID, &r.Trigger, &r.Status, &r.Reason, &r.RelatedType, &r.RelatedID,
			&r.ReconsiderAt, &r.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("store: scan decision reconsideration: %w", err)
		}
		out = append(out, r)
	}
	if out == nil {
		out = []DecisionReconsideration{}
	}
	return out, rows.Err()
}

// UpsertDecisionReconsideration inserts or replaces a reconsideration by id.
func (s *Store) UpsertDecisionReconsideration(r DecisionReconsideration) (DecisionReconsideration, error) {
	now := nowRFC3339()
	if r.DecisionID == "" {
		return DecisionReconsideration{}, fmt.Errorf("store: upsert decision reconsideration: decision_id required")
	}
	if r.Trigger == "" {
		return DecisionReconsideration{}, fmt.Errorf("store: upsert decision reconsideration: trigger required")
	}
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	if r.Status == "" {
		r.Status = ReconsiderStatusFired
	}
	if r.ReconsiderAt == "" {
		r.ReconsiderAt = now
	}
	if r.CreatedAt == "" {
		r.CreatedAt = now
	}

	_, err := s.db.Exec(`
		INSERT INTO decision_reconsiderations(
			id, decision_id, trigger, status, reason, related_type, related_id,
			reconsider_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			decision_id = excluded.decision_id,
			trigger = excluded.trigger,
			status = excluded.status,
			reason = excluded.reason,
			related_type = excluded.related_type,
			related_id = excluded.related_id,
			reconsider_at = excluded.reconsider_at
	`, r.ID, r.DecisionID, r.Trigger, r.Status, r.Reason, r.RelatedType, r.RelatedID,
		r.ReconsiderAt, r.CreatedAt)
	if err != nil {
		return DecisionReconsideration{}, fmt.Errorf("store: upsert decision reconsideration: %w", err)
	}
	return s.GetDecisionReconsideration(r.ID)
}

// ListDecisionReconsiderationsByDecisionID returns append-only reconsideration rows for a decision.
func (s *Store) ListDecisionReconsiderationsByDecisionID(decisionID string) ([]DecisionReconsideration, error) {
	if decisionID == "" {
		return nil, fmt.Errorf("store: list decision reconsiderations: decision_id required")
	}
	rows, err := s.db.Query(`
		SELECT id, decision_id, trigger, status, reason, related_type, related_id,
			reconsider_at, created_at
		FROM decision_reconsiderations
		WHERE decision_id = ?
		ORDER BY created_at ASC, id ASC
	`, decisionID)
	if err != nil {
		return nil, fmt.Errorf("store: list decision reconsiderations: %w", err)
	}
	defer rows.Close()
	var out []DecisionReconsideration
	for rows.Next() {
		var r DecisionReconsideration
		if err := rows.Scan(
			&r.ID, &r.DecisionID, &r.Trigger, &r.Status, &r.Reason, &r.RelatedType, &r.RelatedID,
			&r.ReconsiderAt, &r.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("store: scan decision reconsideration: %w", err)
		}
		out = append(out, r)
	}
	if out == nil {
		out = []DecisionReconsideration{}
	}
	return out, rows.Err()
}
