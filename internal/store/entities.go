package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Status values for semantic entities.
const (
	StatusActive     = "ACTIVE"
	StatusStale      = "STALE"
	StatusSuperseded = "SUPERSEDED"
)

// Goal is a durable intent entity.
type Goal struct {
	ID             string
	ShortID        string // human short id G<n> (mig 031), assigned at creation
	Title          string
	Body           string
	SourceType     string
	Confidence     float64
	Status         string
	CreatedAt      string
	UpdatedAt      string
	LastVerifiedAt *string
}

// Work-state values for tasks (separate from provenance Status).
const (
	WorkStatePending        = "PENDING"
	WorkStateInProgress     = "IN_PROGRESS"
	WorkStateAwaitingReview = "AWAITING_REVIEW"
	WorkStateBlocked        = "BLOCKED"
	WorkStateFailed         = "FAILED"
	WorkStateDone           = "DONE"
	WorkStateStale          = "STALE"
	WorkStateSkipped        = "SKIPPED"
)

// Task is a durable work entity (optional goal_id stub FK).
// WorkState is the task machine; Status is provenance (ACTIVE|STALE|SUPERSEDED).
type Task struct {
	ID             string
	ShortID        string // human short id T<n> (mig 031), assigned at creation
	GoalID         *string
	Title          string
	Body           string
	SourceType     string
	Confidence     float64
	Status         string
	WorkState      string
	CreatedAt      string
	UpdatedAt      string
	LastVerifiedAt *string
}

// Event is an append-only history row (DR-EVT). No update API; the
// sole delete path is timeline compaction (DeleteEvents), which the
// domain layer restricts to non-governance recorder events.
type Event struct {
	ID          string
	TS          string
	Type        string
	EntityType  string
	EntityID    string
	PayloadJSON string
}

// UpsertGoal inserts or replaces a goal by id. Empty ID allocates a UUID.
// A new row gets the next short id (G<n>); a requested ShortID (seed
// import) is kept when free, replaced with a fresh one on collision
// with a different UUID, and never clobbers an existing row's short id.
func (s *Store) UpsertGoal(g Goal) (Goal, error) {
	var out Goal
	err := s.WithTx(func(stx *Store) error {
		var err error
		out, err = stx.upsertGoal(g)
		return err
	})
	return out, err
}

func (s *Store) upsertGoal(g Goal) (Goal, error) {
	now := nowRFC3339()
	if g.ID == "" {
		g.ID = uuid.NewString()
	}
	if g.Status == "" {
		g.Status = StatusActive
	}
	if g.CreatedAt == "" {
		g.CreatedAt = now
	}
	g.UpdatedAt = now
	shortID, err := s.assignShortID("goal", g.ID, g.ShortID)
	if err != nil {
		return Goal{}, err
	}
	g.ShortID = shortID

	_, err = s.db.Exec(`
		INSERT INTO goals(id, short_id, title, body, source_type, confidence, status, created_at, updated_at, last_verified_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			short_id = CASE WHEN goals.short_id IS NULL OR goals.short_id = '' THEN excluded.short_id ELSE goals.short_id END,
			title = excluded.title,
			body = excluded.body,
			source_type = excluded.source_type,
			confidence = excluded.confidence,
			status = excluded.status,
			updated_at = excluded.updated_at,
			last_verified_at = excluded.last_verified_at
	`, g.ID, g.ShortID, g.Title, g.Body, g.SourceType, g.Confidence, g.Status, g.CreatedAt, g.UpdatedAt, nullStr(g.LastVerifiedAt))
	if err != nil {
		return Goal{}, fmt.Errorf("store: upsert goal: %w", err)
	}
	out, err := s.GetGoal(g.ID)
	if err != nil {
		return Goal{}, err
	}
	if err := s.SyncEntityFTS("goal", out.ID); err != nil {
		return Goal{}, err
	}
	return out, nil
}

// GetGoal loads a goal by id.
func (s *Store) GetGoal(id string) (Goal, error) {
	var g Goal
	var lastVerified, shortID sql.NullString
	err := s.db.QueryRow(`
		SELECT id, short_id, title, body, source_type, confidence, status, created_at, updated_at, last_verified_at
		FROM goals WHERE id = ?
	`, id).Scan(
		&g.ID, &shortID, &g.Title, &g.Body, &g.SourceType, &g.Confidence, &g.Status,
		&g.CreatedAt, &g.UpdatedAt, &lastVerified,
	)
	if err == sql.ErrNoRows {
		return Goal{}, notFound("goal", id)
	}
	if err != nil {
		return Goal{}, fmt.Errorf("store: get goal: %w", err)
	}
	g.LastVerifiedAt = nullStrPtr(lastVerified)
	g.ShortID = shortID.String
	return g, nil
}

// UpsertTask inserts or replaces a task by id. Empty ID allocates a UUID.
// Empty WorkState defaults to PENDING. Short id (T<n>) semantics match
// UpsertGoal.
func (s *Store) UpsertTask(t Task) (Task, error) {
	return s.upsertTaskTx(t, false)
}

func (s *Store) upsertTaskTx(t Task, fromSeed bool) (Task, error) {
	var out Task
	err := s.WithTx(func(stx *Store) error {
		var err error
		out, err = stx.upsertTask(t, fromSeed)
		return err
	})
	return out, err
}

func (s *Store) upsertTask(t Task, fromSeed bool) (Task, error) {
	now := nowRFC3339()
	if t.ID == "" {
		t.ID = uuid.NewString()
	}
	if t.Status == "" {
		t.Status = StatusActive
	}
	if t.WorkState == "" {
		t.WorkState = WorkStatePending
	}
	if t.CreatedAt == "" {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	shortID, err := s.assignShortID("task", t.ID, t.ShortID)
	if err != nil {
		return Task{}, err
	}
	t.ShortID = shortID

	workStateUpdate := "work_state = excluded.work_state,"
	if fromSeed {
		workStateUpdate = "" // seed import preserves local work_state
	}
	_, err = s.db.Exec(`
		INSERT INTO tasks(id, short_id, goal_id, title, body, source_type, confidence, status, work_state, created_at, updated_at, last_verified_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			short_id = CASE WHEN tasks.short_id IS NULL OR tasks.short_id = '' THEN excluded.short_id ELSE tasks.short_id END,
			goal_id = excluded.goal_id,
			title = excluded.title,
			body = excluded.body,
			source_type = excluded.source_type,
			confidence = excluded.confidence,
			status = excluded.status,
			`+workStateUpdate+`
			updated_at = excluded.updated_at,
			last_verified_at = excluded.last_verified_at
	`, t.ID, t.ShortID, nullStr(t.GoalID), t.Title, t.Body, t.SourceType, t.Confidence, t.Status, t.WorkState, t.CreatedAt, t.UpdatedAt, nullStr(t.LastVerifiedAt))
	if err != nil {
		return Task{}, fmt.Errorf("store: upsert task: %w", err)
	}
	out, err := s.GetTask(t.ID)
	if err != nil {
		return Task{}, err
	}
	if err := s.SyncEntityFTS("task", out.ID); err != nil {
		return Task{}, err
	}
	return out, nil
}

// UpsertTaskFromSeed upserts a task from seed import. On conflict, work_state is preserved.
func (s *Store) UpsertTaskFromSeed(t Task) (Task, error) {
	return s.upsertTaskTx(t, true)
}

// GetTask loads a task by id.
func (s *Store) GetTask(id string) (Task, error) {
	var t Task
	var goalID, lastVerified, shortID sql.NullString
	err := s.db.QueryRow(`
		SELECT id, short_id, goal_id, title, body, source_type, confidence, status, work_state, created_at, updated_at, last_verified_at
		FROM tasks WHERE id = ?
	`, id).Scan(
		&t.ID, &shortID, &goalID, &t.Title, &t.Body, &t.SourceType, &t.Confidence, &t.Status, &t.WorkState,
		&t.CreatedAt, &t.UpdatedAt, &lastVerified,
	)
	if err == sql.ErrNoRows {
		return Task{}, notFound("task", id)
	}
	if err != nil {
		return Task{}, fmt.Errorf("store: get task: %w", err)
	}
	t.GoalID = nullStrPtr(goalID)
	t.LastVerifiedAt = nullStrPtr(lastVerified)
	t.ShortID = shortID.String
	return t, nil
}

// AppendEvent inserts an event. Empty ID/TS/PayloadJSON get defaults.
// There is no Update for events; DeleteEvents exists only for
// timeline compaction.
func (s *Store) AppendEvent(e Event) (Event, error) {
	if e.ID == "" {
		e.ID = uuid.NewString()
	}
	if e.TS == "" {
		// Nanosecond precision: a flight recorder whose events share a
		// one-second timestamp cannot order a burst of agent actions.
		e.TS = nowRFC3339Nano()
	}
	if e.PayloadJSON == "" {
		e.PayloadJSON = "{}"
	}
	if e.Type == "" || e.EntityType == "" || e.EntityID == "" {
		return Event{}, fmt.Errorf("store: append event: type, entity_type, and entity_id are required")
	}

	_, err := s.db.Exec(`
		INSERT INTO events(id, ts, type, entity_type, entity_id, payload_json)
		VALUES (?, ?, ?, ?, ?, ?)
	`, e.ID, e.TS, e.Type, e.EntityType, e.EntityID, e.PayloadJSON)
	if err != nil {
		return Event{}, fmt.Errorf("store: append event: %w", err)
	}
	return e, nil
}

// ListEventsByEntity returns events for an entity in insertion (rowid) order.
// Ordering by ts is wrong for a recorder: timestamps can tie or move
// backwards (clock skew, imported history), insertion order cannot.
func (s *Store) ListEventsByEntity(entityType, entityID string) ([]Event, error) {
	rows, err := s.db.Query(`
		SELECT id, ts, type, entity_type, entity_id, payload_json
		FROM events
		WHERE entity_type = ? AND entity_id = ?
		ORDER BY rowid ASC
	`, entityType, entityID)
	if err != nil {
		return nil, fmt.Errorf("store: list events by entity: %w", err)
	}
	defer rows.Close()
	return scanEvents(rows)
}

// ListRecentEvents returns the most recent events (newest first), limited.
func (s *Store) ListRecentEvents(limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`
		SELECT id, ts, type, entity_type, entity_id, payload_json
		FROM events
		ORDER BY rowid DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list recent events: %w", err)
	}
	defer rows.Close()
	return scanEvents(rows)
}

// ListAllEvents returns every event in insertion order (seed export).
func (s *Store) ListAllEvents() ([]Event, error) {
	rows, err := s.db.Query(`
		SELECT id, ts, type, entity_type, entity_id, payload_json
		FROM events
		ORDER BY rowid ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("store: list all events: %w", err)
	}
	defer rows.Close()
	return scanEvents(rows)
}

// EventExists reports whether an event id is already recorded (seed import
// idempotence: re-importing a recorder history must not duplicate it).
func (s *Store) EventExists(id string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM events WHERE id = ?`, id).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("store: event exists: %w", err)
	}
	return n > 0, nil
}

// DeleteEvents removes events by id and returns how many rows went.
// This is the ONLY event delete in the store, existing solely for
// domain.CompactTimeline, which never passes decision/governance
// event ids (that invariant is enforced and tested in the domain
// layer, not here). Callers run it inside WithTx together with the
// summary-event appends so compaction is atomic.
func (s *Store) DeleteEvents(ids []string) (int, error) {
	deleted := 0
	for _, id := range ids {
		res, err := s.db.Exec(`DELETE FROM events WHERE id = ?`, id)
		if err != nil {
			return deleted, fmt.Errorf("store: delete event %s: %w", id, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return deleted, fmt.Errorf("store: delete event %s: %w", id, err)
		}
		deleted += int(n)
	}
	return deleted, nil
}

func scanEvents(rows *sql.Rows) ([]Event, error) {
	var out []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.TS, &e.Type, &e.EntityType, &e.EntityID, &e.PayloadJSON); err != nil {
			return nil, fmt.Errorf("store: scan event: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func nullStr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullStrPtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	s := ns.String
	return &s
}

// NormalizePath forces canonical repo-relative forward-slash paths:
// backslashes become separators, repeated separators collapse, and a leading
// "/" or "./" is trimmed. This is the repo's single path canonicaliser —
// every writer (UpsertFile et al.) and every lookup (GetFileByPath, seeds,
// Engine.Exact) runs through it, so caller shapes like "/pkg/x.go" or
// "pkg//x.go" resolve to the same stored row instead of missing.
func NormalizePath(path string) string {
	path = strings.ReplaceAll(path, "\\", "/")
	for strings.Contains(path, "//") {
		path = strings.ReplaceAll(path, "//", "/")
	}
	for {
		before := path
		path = strings.TrimPrefix(path, "./")
		path = strings.TrimPrefix(path, "/")
		if path == before {
			break
		}
	}
	return path
}

// EnsureRFC3339 returns t formatted as RFC3339 UTC, or now if zero.
func EnsureRFC3339(t time.Time) string {
	if t.IsZero() {
		return nowRFC3339()
	}
	return t.UTC().Format(time.RFC3339)
}

// RestoreSeedTimestamps sets created_at/updated_at verbatim after a
// seed upsert (which stamps now). Table is whitelisted; empty values
// leave the column untouched. Seed import fidelity (Loop 5).
func (s *Store) RestoreSeedTimestamps(table, id, createdAt, updatedAt string) error {
	switch table {
	case "goals", "tasks", "decisions", "assumptions", "discoveries",
		"plan_changes", "claims", "evidence", "scopes",
		"decision_impact_findings", "decision_alternatives":
	default:
		return fmt.Errorf("store: restore timestamps: unknown table %q", table)
	}
	if createdAt != "" {
		if _, err := s.db.Exec(`UPDATE `+table+` SET created_at=? WHERE id=?`, createdAt, id); err != nil {
			return fmt.Errorf("store: restore created_at: %w", err)
		}
	}
	if updatedAt != "" {
		if _, err := s.db.Exec(`UPDATE `+table+` SET updated_at=? WHERE id=?`, updatedAt, id); err != nil {
			return fmt.Errorf("store: restore updated_at: %w", err)
		}
	}
	return nil
}
