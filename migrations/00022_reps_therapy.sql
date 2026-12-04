-- +goose Up
-- Practice reps: each time the user practised an open commitment, with what happened.
-- target_reps is how many the commitment asks for, when it names a number ("three rehearsals").
ALTER TABLE commitment ADD COLUMN target_reps integer CHECK (target_reps BETWEEN 1 AND 100);
CREATE TABLE commitment_rep (
    id            bigserial PRIMARY KEY,
    commitment_id bigint NOT NULL REFERENCES commitment (id) ON DELETE CASCADE,
    -- The session Eddy logged it in; deleting that session deletes the rep with it. NULL when the user logged it.
    session_id    bigint REFERENCES session (id) ON DELETE CASCADE,
    done_on       date NOT NULL,
    note_md       text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX commitment_rep_commitment_idx ON commitment_rep (commitment_id, done_on);

-- Things set aside to bring to therapy, so they don't get lost in memory.
CREATE TABLE therapy_item (
    id          bigserial PRIMARY KEY,
    body_md     text NOT NULL,
    session_id  bigint REFERENCES session (id) ON DELETE CASCADE,
    status      text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'brought', 'dropped')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz
);

-- +goose Down
DROP TABLE therapy_item;
DROP TABLE commitment_rep;
ALTER TABLE commitment DROP COLUMN target_reps;
