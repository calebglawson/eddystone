-- +goose Up
-- Commitments the user adds on the Trying page belong to no session.
ALTER TABLE commitment ALTER COLUMN session_id DROP NOT NULL;

-- +goose Down
DELETE FROM commitment WHERE session_id IS NULL;
ALTER TABLE commitment ALTER COLUMN session_id SET NOT NULL;
