-- +goose Up
-- When Eddy was last asked to reflect back how much time the user spends in sessions, and in
-- which session, so the note stays for that session and comes back at most every two weeks.
ALTER TABLE preference ADD COLUMN time_noted_at timestamptz, ADD COLUMN time_noted_session bigint;

-- +goose Down
ALTER TABLE preference DROP COLUMN time_noted_at, DROP COLUMN time_noted_session;
