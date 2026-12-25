-- +goose Up
-- Memory work still to do, so an outage or restart can't lose it: a rebuild after a session was
-- deleted, and ended sessions not folded in yet. Adds columns; no existing data changes.
ALTER TABLE client_memory ADD COLUMN rebuild_pending boolean NOT NULL DEFAULT false;
ALTER TABLE session ADD COLUMN memory_pending boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE session DROP COLUMN memory_pending;
ALTER TABLE client_memory DROP COLUMN rebuild_pending;
