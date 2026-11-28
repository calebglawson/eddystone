-- +goose Up
-- Who the user is (name, how it's said, pronouns) and what they call Eddy.
ALTER TABLE profile
    ADD COLUMN name            text NOT NULL DEFAULT '',
    ADD COLUMN say_as          text NOT NULL DEFAULT '',
    ADD COLUMN pronouns        text NOT NULL DEFAULT '',
    ADD COLUMN gender_identity text NOT NULL DEFAULT '',
    ADD COLUMN assistant_name  text NOT NULL DEFAULT 'eddy';

-- People the user talks about. heard_as lists how dictation mishears the name.
CREATE TABLE person (
    id              bigserial PRIMARY KEY,
    name            text NOT NULL,
    aliases         text[] NOT NULL DEFAULT '{}',
    heard_as        text[] NOT NULL DEFAULT '{}',
    say_as          text NOT NULL DEFAULT '',
    relationship    text NOT NULL DEFAULT '',
    pronouns        text NOT NULL DEFAULT '',
    gender_identity text NOT NULL DEFAULT '',
    notes_md        text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

-- Suggestions also cover identity fields and people: fields holds the proposed
-- values; person_id is the person to update, or null to add a new one.
ALTER TABLE profile_suggestion DROP CONSTRAINT profile_suggestion_kind_check;
ALTER TABLE profile_suggestion ADD CONSTRAINT profile_suggestion_kind_check CHECK (kind IN ('about', 'timeline', 'identity', 'person'));
ALTER TABLE profile_suggestion ADD COLUMN person_id bigint REFERENCES person (id) ON DELETE CASCADE;
ALTER TABLE profile_suggestion ADD COLUMN fields jsonb NOT NULL DEFAULT '{}';

-- +goose Down
DELETE FROM profile_suggestion WHERE kind IN ('identity', 'person');
ALTER TABLE profile_suggestion DROP COLUMN fields, DROP COLUMN person_id;
ALTER TABLE profile_suggestion DROP CONSTRAINT profile_suggestion_kind_check;
ALTER TABLE profile_suggestion ADD CONSTRAINT profile_suggestion_kind_check CHECK (kind IN ('about', 'timeline'));
DROP TABLE person;
ALTER TABLE profile DROP COLUMN name, DROP COLUMN say_as, DROP COLUMN pronouns, DROP COLUMN gender_identity, DROP COLUMN assistant_name;
