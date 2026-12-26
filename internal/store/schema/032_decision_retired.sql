-- Migration v32: retired lifecycle.
-- A retired decision no longer governs (excluded from rules/core/gate)
-- but its history is kept: retirement is curation, not deletion, and
-- unlike supersession there is no successor. SQLite cannot widen a
-- CHECK constraint in place, so rebuild the table preserving every
-- column added by migrations 030/031.
CREATE TABLE decisions_new (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL,
    body TEXT NOT NULL DEFAULT '',
    source_type TEXT NOT NULL DEFAULT '',
    confidence REAL NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'ACTIVE',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    last_verified_at TEXT,
    parent_id TEXT,
    layer INTEGER NOT NULL DEFAULT 0,
    rule TEXT NOT NULL DEFAULT '',
    decided_by TEXT NOT NULL DEFAULT '',
    change_authority TEXT NOT NULL DEFAULT 'agent'
        CHECK (change_authority IN ('user','agent','provisional')),
    lifecycle TEXT NOT NULL DEFAULT 'accepted'
        CHECK (lifecycle IN ('proposed','accepted','superseded','rejected','retired')),
    superseded_by_id TEXT,
    needs_review INTEGER NOT NULL DEFAULT 0,
    short_id TEXT
);
INSERT INTO decisions_new (id, title, body, source_type, confidence, status,
    created_at, updated_at, last_verified_at, parent_id, layer, rule,
    decided_by, change_authority, lifecycle, superseded_by_id, needs_review, short_id)
SELECT id, title, body, source_type, confidence, status,
    created_at, updated_at, last_verified_at, parent_id, layer, rule,
    decided_by, change_authority, lifecycle, superseded_by_id, needs_review, short_id
FROM decisions;
DROP TABLE decisions;
ALTER TABLE decisions_new RENAME TO decisions;
CREATE INDEX IF NOT EXISTS idx_decisions_parent ON decisions(parent_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_decisions_short_id ON decisions(short_id);
