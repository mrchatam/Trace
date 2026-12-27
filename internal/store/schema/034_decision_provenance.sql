-- Migration v34: decision provenance (#49).
-- Which model/agent produced a decision, alongside existing confidence.
-- Optional; empty means unrecorded (human or legacy decisions).
ALTER TABLE decisions ADD COLUMN decided_by_model TEXT NOT NULL DEFAULT '';
