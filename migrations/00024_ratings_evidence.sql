-- +goose Up
-- Feelings the user rated themselves during a session (0-10). The session note copies them
-- in as their own ratings when it's written; they go with the session.
CREATE TABLE feeling_rating (
    id         bigserial PRIMARY KEY,
    session_id bigint NOT NULL REFERENCES session (id) ON DELETE CASCADE,
    name       text NOT NULL,
    about      text NOT NULL DEFAULT '',
    intensity  smallint NOT NULL CHECK (intensity BETWEEN 0 AND 10),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX feeling_rating_session_idx ON feeling_rating (session_id);

-- Old patterns the user is working against (in their words), and moments that went against them.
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
    -- The session Eddy logged it in; deleting that session deletes it. NULL when the user added it.
    session_id  bigint REFERENCES session (id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX evidence_pattern_idx ON evidence (pattern_id, occurred_on);

-- +goose Down
DROP TABLE evidence;
DROP TABLE old_pattern;
DROP TABLE feeling_rating;
