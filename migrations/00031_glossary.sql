-- +goose Up
-- The glossary: how the voice should say terms, the way a person's say_as does for names.
CREATE TABLE glossary_term (
    id         bigserial PRIMARY KEY,
    term       text NOT NULL UNIQUE,
    say_as     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Eddy can suggest glossary terms on a card: fields holds {term, say_as}.
ALTER TABLE profile_suggestion DROP CONSTRAINT profile_suggestion_kind_check;
ALTER TABLE profile_suggestion ADD CONSTRAINT profile_suggestion_kind_check CHECK (kind IN ('about', 'timeline', 'identity', 'person', 'commitment', 'term'));

-- +goose Down
-- Going down removes the glossary and any term suggestions.
DELETE FROM profile_suggestion WHERE kind = 'term';
ALTER TABLE profile_suggestion DROP CONSTRAINT profile_suggestion_kind_check;
ALTER TABLE profile_suggestion ADD CONSTRAINT profile_suggestion_kind_check CHECK (kind IN ('about', 'timeline', 'identity', 'person', 'commitment'));
DROP TABLE glossary_term;
