-- +goose Up
-- When the user confirmed everyone agreed to a recording or uploaded transcript. Null for
-- notes and for anything added before consent was asked.
ALTER TABLE document ADD COLUMN consent_confirmed_at timestamptz;

-- The user's acceptance of the "not medical care" notice. One row; version is the notice they accepted.
CREATE TABLE acknowledgment (
    id              smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    version         text NOT NULL,
    acknowledged_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE acknowledgment;
ALTER TABLE document DROP COLUMN consent_confirmed_at;
