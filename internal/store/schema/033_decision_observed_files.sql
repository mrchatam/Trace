-- Migration v33: observed-affects logging.
-- Files actually touched (reported file.edited / allowed edit gate)
-- under a governing decision, deduped per decision+path with
-- first/last seen and a touch count. Declared applies_to is intent;
-- this is observed blast radius. Only reported/gated touches are seen.
CREATE TABLE IF NOT EXISTS decision_observed_files (
    decision_id TEXT NOT NULL,
    path TEXT NOT NULL,
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    touch_count INTEGER NOT NULL DEFAULT 1,
    last_commit TEXT NOT NULL DEFAULT '',
    last_source TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (decision_id, path)
);
CREATE INDEX IF NOT EXISTS idx_decision_observed_path ON decision_observed_files(path);
