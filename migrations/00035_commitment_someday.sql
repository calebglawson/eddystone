-- +goose Up
-- Someday: commitments parked until one of the active ones finishes, with a cap on
-- how many are active at once (preference.max_active_commitments). Adds a status and
-- a column; no data is rewritten.
ALTER TABLE commitment DROP CONSTRAINT commitment_status_check;
ALTER TABLE commitment ADD CONSTRAINT commitment_status_check CHECK (status IN ('proposed', 'active', 'done', 'dropped', 'someday'));
ALTER TABLE preference ADD COLUMN max_active_commitments integer NOT NULL DEFAULT 5 CHECK (max_active_commitments BETWEEN 1 AND 20);

-- +goose Down
-- Rolling back returns parked commitments to active, since the old schema has no Someday.
UPDATE commitment SET status = 'active' WHERE status = 'someday';
ALTER TABLE preference DROP COLUMN max_active_commitments;
ALTER TABLE commitment DROP CONSTRAINT commitment_status_check;
ALTER TABLE commitment ADD CONSTRAINT commitment_status_check CHECK (status IN ('proposed', 'active', 'done', 'dropped'));
