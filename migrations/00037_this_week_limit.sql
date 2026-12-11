-- +goose Up
-- Time frames for commitments: a limit on how many active ones are due within the next
-- seven days (preference.max_this_week_commitments), and an optional date to look at a
-- Someday one again (commitment.someday_review_on). Adds columns; no data is rewritten.
ALTER TABLE preference ADD COLUMN max_this_week_commitments integer NOT NULL DEFAULT 3 CHECK (max_this_week_commitments BETWEEN 1 AND 10);
ALTER TABLE commitment ADD COLUMN someday_review_on date;

-- +goose Down
-- Rolling back drops the limit and the look-again dates.
ALTER TABLE commitment DROP COLUMN someday_review_on;
ALTER TABLE preference DROP COLUMN max_this_week_commitments;
