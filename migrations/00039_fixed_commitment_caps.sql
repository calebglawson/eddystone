-- +goose Up
-- The caps on active commitments (5) and on ones due this week (3) are fixed in code
-- (database.MaxActiveCommitments, MaxThisWeek) instead of being settings. The maintainer
-- decided to remove the settings; this drops the two preference columns, losing any value
-- a user chose. No other data changes.
ALTER TABLE preference DROP COLUMN max_active_commitments;
ALTER TABLE preference DROP COLUMN max_this_week_commitments;

-- +goose Down
ALTER TABLE preference ADD COLUMN max_active_commitments integer NOT NULL DEFAULT 5 CHECK (max_active_commitments BETWEEN 1 AND 20);
ALTER TABLE preference ADD COLUMN max_this_week_commitments integer NOT NULL DEFAULT 3 CHECK (max_this_week_commitments BETWEEN 1 AND 10);
