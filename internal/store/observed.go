package store

import (
	"fmt"
	"time"
)

// DecisionObservedFile is one file actually touched under a governing
// decision (reported file.edited or allowed edit gate), deduped per
// decision+path.
type DecisionObservedFile struct {
	DecisionID  string `json:"decision_id"`
	Path        string `json:"path"`
	FirstSeenAt string `json:"first_seen_at"`
	LastSeenAt  string `json:"last_seen_at"`
	TouchCount  int    `json:"touch_count"`
	LastCommit  string `json:"last_commit,omitempty"`
	LastSource  string `json:"last_source,omitempty"`
}

// UpsertDecisionObservedFile records one touch, updating last-seen and
// count on repeat instead of adding unbounded rows. Empty ts = now;
// explicit ts (seed import) is preserved, count kept as given.
func (s *Store) UpsertDecisionObservedFile(o DecisionObservedFile) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if o.FirstSeenAt == "" {
		o.FirstSeenAt = now
	}
	if o.LastSeenAt == "" {
		o.LastSeenAt = o.FirstSeenAt
	}
	if o.TouchCount <= 0 {
		o.TouchCount = 1
	}
	_, err := s.db.Exec(`
INSERT INTO decision_observed_files(decision_id,path,first_seen_at,last_seen_at,touch_count,last_commit,last_source)
VALUES(?,?,?,?,?,?,?)
ON CONFLICT(decision_id,path) DO UPDATE SET
  last_seen_at=MAX(last_seen_at,excluded.last_seen_at),
  touch_count=touch_count+excluded.touch_count,
  last_commit=CASE WHEN excluded.last_commit<>'' THEN excluded.last_commit ELSE last_commit END,
  last_source=CASE WHEN excluded.last_source<>'' THEN excluded.last_source ELSE last_source END`,
		o.DecisionID, o.Path, o.FirstSeenAt, o.LastSeenAt, o.TouchCount, o.LastCommit, o.LastSource)
	if err != nil {
		return fmt.Errorf("store: observed file upsert: %w", err)
	}
	return nil
}

// RestoreDecisionObservedFile inserts verbatim (seed import fidelity):
// existing row wins, no count inflation on re-import.
func (s *Store) RestoreDecisionObservedFile(o DecisionObservedFile) error {
	_, err := s.db.Exec(`
INSERT OR IGNORE INTO decision_observed_files(decision_id,path,first_seen_at,last_seen_at,touch_count,last_commit,last_source)
VALUES(?,?,?,?,?,?,?)`,
		o.DecisionID, o.Path, o.FirstSeenAt, o.LastSeenAt, o.TouchCount, o.LastCommit, o.LastSource)
	if err != nil {
		return fmt.Errorf("store: observed file restore: %w", err)
	}
	return nil
}

func (s *Store) ListDecisionObservedFiles(decisionID string) ([]DecisionObservedFile, error) {
	rows, err := s.db.Query(`SELECT decision_id,path,first_seen_at,last_seen_at,touch_count,last_commit,last_source
FROM decision_observed_files WHERE decision_id=? ORDER BY path ASC`, decisionID)
	if err != nil {
		return nil, fmt.Errorf("store: observed files: %w", err)
	}
	defer rows.Close()
	out := []DecisionObservedFile{}
	for rows.Next() {
		var o DecisionObservedFile
		if err := rows.Scan(&o.DecisionID, &o.Path, &o.FirstSeenAt, &o.LastSeenAt, &o.TouchCount, &o.LastCommit, &o.LastSource); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) ListAllDecisionObservedFiles() ([]DecisionObservedFile, error) {
	rows, err := s.db.Query(`SELECT decision_id,path,first_seen_at,last_seen_at,touch_count,last_commit,last_source
FROM decision_observed_files ORDER BY decision_id ASC, path ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: observed files: %w", err)
	}
	defer rows.Close()
	out := []DecisionObservedFile{}
	for rows.Next() {
		var o DecisionObservedFile
		if err := rows.Scan(&o.DecisionID, &o.Path, &o.FirstSeenAt, &o.LastSeenAt, &o.TouchCount, &o.LastCommit, &o.LastSource); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
