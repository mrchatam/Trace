-- Migration v30: decision governance.
-- Decisions become binding rules: layered tree (parent_id/layer), an
-- enforceable rule statement, who decided, who may change it
-- (change_authority), and a lifecycle separate from the provenance
-- status column (status stays ACTIVE/STALE/... provenance).
-- Existing rows: lifecycle defaults to 'accepted' (they were recorded
-- as settled choices), authority defaults to 'agent'.
-- Rationale lives in the existing body column.
ALTER TABLE decisions ADD COLUMN parent_id TEXT;
ALTER TABLE decisions ADD COLUMN layer INTEGER NOT NULL DEFAULT 0;
ALTER TABLE decisions ADD COLUMN rule TEXT NOT NULL DEFAULT '';
ALTER TABLE decisions ADD COLUMN decided_by TEXT NOT NULL DEFAULT '';
ALTER TABLE decisions ADD COLUMN change_authority TEXT NOT NULL DEFAULT 'agent'
    CHECK (change_authority IN ('user','agent','provisional'));
ALTER TABLE decisions ADD COLUMN lifecycle TEXT NOT NULL DEFAULT 'accepted'
    CHECK (lifecycle IN ('proposed','accepted','superseded','rejected'));
ALTER TABLE decisions ADD COLUMN superseded_by_id TEXT;
ALTER TABLE decisions ADD COLUMN needs_review INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS decision_relations (
    from_id TEXT NOT NULL,
    to_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('refines','constrains','depends_on','conflicts_with','supersedes')),
    created_at TEXT NOT NULL,
    PRIMARY KEY (from_id, to_id, kind)
);
CREATE INDEX IF NOT EXISTS idx_decision_relations_to ON decision_relations(to_id, kind);
CREATE INDEX IF NOT EXISTS idx_decisions_parent ON decisions(parent_id);

CREATE TABLE IF NOT EXISTS decision_scopes (
    decision_id TEXT NOT NULL,
    pattern TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (decision_id, pattern)
);
