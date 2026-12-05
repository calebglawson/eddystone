-- +goose Up
-- The evidence log and old patterns are retired: goals and the commitments toward them (with their
-- outcomes and practice reps) cover the same ground. The user chose to drop the feature and its data.
DROP TABLE evidence;
DROP TABLE old_pattern;

-- +goose Down
-- Recreates the tables as 00024 made them, empty.
CREATE TABLE old_pattern (
    id             bigserial PRIMARY KEY,
    name           text NOT NULL,
    description_md text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX old_pattern_name_idx ON old_pattern (lower(name));
CREATE TABLE evidence (
    id          bigserial PRIMARY KEY,
    pattern_id  bigint REFERENCES old_pattern (id) ON DELETE SET NULL,
    body_md     text NOT NULL,
    occurred_on date NOT NULL,
    session_id  bigint REFERENCES session (id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX evidence_pattern_idx ON evidence (pattern_id, occurred_on);
