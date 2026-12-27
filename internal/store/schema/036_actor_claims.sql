-- Migration v36: concurrent actor presence/claims (#139/#140).
-- Advisory work claims: a session/actor announces it is working on a
-- task and/or path (glob) until expires_at. Claims never lock: the
-- gate warns on overlap, it does not block (live coordination is
-- opt-in presence, not a hard dependency — #140). Distinct from the
-- epistemic `claims` entity table.
CREATE TABLE IF NOT EXISTS actor_claims (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL DEFAULT '',
  actor TEXT NOT NULL DEFAULT '',
  task_id TEXT NOT NULL DEFAULT '',
  path TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  claimed_at TEXT NOT NULL DEFAULT '',
  expires_at TEXT NOT NULL DEFAULT '',
  released_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_actor_claims_session ON actor_claims(session_id);
CREATE INDEX IF NOT EXISTS idx_actor_claims_task ON actor_claims(task_id);
CREATE INDEX IF NOT EXISTS idx_actor_claims_path ON actor_claims(path);
CREATE INDEX IF NOT EXISTS idx_actor_claims_expires ON actor_claims(expires_at);
