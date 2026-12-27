-- Migration v35: actor/session spawn lineage (#136/#137).
CREATE TABLE IF NOT EXISTS sessions (
  id TEXT PRIMARY KEY,
  actor TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  parent_session_id TEXT NOT NULL DEFAULT '',
  spawned_by TEXT NOT NULL DEFAULT '',
  started_at TEXT NOT NULL DEFAULT '',
  ended_at TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_sessions_parent ON sessions(parent_session_id);
ALTER TABLE decisions ADD COLUMN session_id TEXT NOT NULL DEFAULT '';
ALTER TABLE decisions ADD COLUMN parent_session_id TEXT NOT NULL DEFAULT '';
ALTER TABLE decisions ADD COLUMN spawned_by TEXT NOT NULL DEFAULT '';
