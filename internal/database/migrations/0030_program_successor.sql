-- +goose Up

-- The assignment that replaced this one with a version of the same lineage
-- and took over its sessions (ADR 029, ADR 031). A session backfilled later
-- into the replaced assignment is stored on the successor, next to the rest
-- of that history. Replacements made before this migration stay NULL: the
-- backfill goes to the assignment named, as before.
ALTER TABLE athlete_programs ADD COLUMN successor_id INTEGER REFERENCES athlete_programs(id) ON DELETE SET NULL;

-- +goose Down

ALTER TABLE athlete_programs DROP COLUMN successor_id;
