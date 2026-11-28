-- +goose Up
-- The working state of the reflection work, rewritten after each session. Lasting
-- facts stay in profile and timeline_event.
CREATE TABLE client_memory (
    id                smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    body_md           text NOT NULL DEFAULT '',
    source_session_id bigint REFERENCES session (id) ON DELETE SET NULL,
    updated_at        timestamptz NOT NULL DEFAULT now()
);
INSERT INTO client_memory (id) VALUES (1);

-- +goose Down
DROP TABLE client_memory;
