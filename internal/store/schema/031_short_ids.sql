-- Migration v31: human short ids for decisions/tasks/goals.
-- D1,D2… / T1,T2… / G1,G2… assigned at creation, unique per kind within
-- this project's store (one .trace/trace.db per project root), shown
-- alongside the UUID and accepted anywhere an id is accepted.
-- Existing rows backfill in creation order (created_at, id); the counter
-- table records the last value handed out per kind so new creations
-- continue the sequence and never reuse a number.
ALTER TABLE decisions ADD COLUMN short_id TEXT;
ALTER TABLE tasks ADD COLUMN short_id TEXT;
ALTER TABLE goals ADD COLUMN short_id TEXT;

CREATE TABLE IF NOT EXISTS short_id_counters (
    kind TEXT PRIMARY KEY,
    last_value INTEGER NOT NULL DEFAULT 0
);

UPDATE decisions SET short_id = (
    SELECT 'D' || rn FROM (
        SELECT id, ROW_NUMBER() OVER (ORDER BY created_at ASC, id ASC) AS rn
        FROM decisions
    ) WHERE id = decisions.id
);
UPDATE tasks SET short_id = (
    SELECT 'T' || rn FROM (
        SELECT id, ROW_NUMBER() OVER (ORDER BY created_at ASC, id ASC) AS rn
        FROM tasks
    ) WHERE id = tasks.id
);
UPDATE goals SET short_id = (
    SELECT 'G' || rn FROM (
        SELECT id, ROW_NUMBER() OVER (ORDER BY created_at ASC, id ASC) AS rn
        FROM goals
    ) WHERE id = goals.id
);

INSERT INTO short_id_counters(kind, last_value)
    SELECT 'decision', COUNT(*) FROM decisions WHERE true
    ON CONFLICT(kind) DO UPDATE SET last_value = excluded.last_value;
INSERT INTO short_id_counters(kind, last_value)
    SELECT 'task', COUNT(*) FROM tasks WHERE true
    ON CONFLICT(kind) DO UPDATE SET last_value = excluded.last_value;
INSERT INTO short_id_counters(kind, last_value)
    SELECT 'goal', COUNT(*) FROM goals WHERE true
    ON CONFLICT(kind) DO UPDATE SET last_value = excluded.last_value;

CREATE UNIQUE INDEX IF NOT EXISTS idx_decisions_short_id ON decisions(short_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_tasks_short_id ON tasks(short_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_goals_short_id ON goals(short_id);
