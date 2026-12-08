-- +goose Up
-- The short labels of the tools an assistant turn ran ("Found skills: ..."), so
-- the session view can show them after the reply is stored. Adds a column only.
ALTER TABLE message ADD COLUMN tool_notes text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE message DROP COLUMN tool_notes;
