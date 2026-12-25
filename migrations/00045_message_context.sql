-- +goose Up
-- The session state (time, goals, cards) sent to the model right before a reply. Later requests
-- resend it in place, because the model rejects its earlier thinking when what came before it is
-- missing. Adds a column; no existing data changes.
ALTER TABLE message ADD COLUMN context text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE message DROP COLUMN context;
