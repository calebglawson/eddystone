-- +goose Up
-- A setup session walks a new user through Eddystone; its prompt carries an agenda.
ALTER TABLE session ADD COLUMN kind text NOT NULL DEFAULT 'regular' CHECK (kind IN ('regular', 'setup'));

-- Cards Eddy shows in a session that aren't suggestions: pick a voice, take a questionnaire.
CREATE TABLE session_offer (
    id         bigserial PRIMARY KEY,
    session_id bigint NOT NULL REFERENCES session (id) ON DELETE CASCADE,
    kind       text NOT NULL CHECK (kind IN ('voice', 'measure')),
    code       text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX session_offer_session_idx ON session_offer (session_id);

-- +goose Down
DROP TABLE session_offer;
ALTER TABLE session DROP COLUMN kind;
