-- +goose Up
-- Suggestion cards get one table per kind instead of one wide table with a jsonb "fields"
-- column. Every suggestion is copied, with its id, status and values; nothing is dropped.
-- The ids come from one shared sequence, so a card's id stays unique across kinds, and the
-- view "suggestion" puts the rows back together in the old shape for reading.
CREATE SEQUENCE suggestion_id_seq;
SELECT setval('suggestion_id_seq', COALESCE((SELECT max(id) FROM profile_suggestion), 0) + 1, false);

CREATE TABLE about_suggestion (
    id          bigint PRIMARY KEY DEFAULT nextval('suggestion_id_seq'),
    session_id  bigint REFERENCES session (id) ON DELETE CASCADE,
    document_id bigint REFERENCES document (id) ON DELETE CASCADE,
    about_text  text NOT NULL DEFAULT '',
    reason      text NOT NULL DEFAULT '',
    status      text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'accepted', 'dismissed')),
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE timeline_suggestion (
    id            bigint PRIMARY KEY DEFAULT nextval('suggestion_id_seq'),
    session_id    bigint REFERENCES session (id) ON DELETE CASCADE,
    document_id   bigint REFERENCES document (id) ON DELETE CASCADE,
    occurred_on   date,
    occurred_time text CHECK (occurred_time ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
    period_label  text NOT NULL DEFAULT '',
    title         text NOT NULL,
    body_md       text NOT NULL DEFAULT '',
    category      text NOT NULL DEFAULT '',
    reason        text NOT NULL DEFAULT '',
    status        text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'accepted', 'dismissed')),
    created_at    timestamptz NOT NULL DEFAULT now()
);

-- An empty value leaves that part of the identity as it is.
CREATE TABLE identity_suggestion (
    id              bigint PRIMARY KEY DEFAULT nextval('suggestion_id_seq'),
    session_id      bigint REFERENCES session (id) ON DELETE CASCADE,
    document_id     bigint REFERENCES document (id) ON DELETE CASCADE,
    name            text NOT NULL DEFAULT '',
    say_as          text NOT NULL DEFAULT '',
    pronouns        text NOT NULL DEFAULT '',
    gender_identity text NOT NULL DEFAULT '',
    assistant_name  text NOT NULL DEFAULT '',
    reason          text NOT NULL DEFAULT '',
    status          text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'accepted', 'dismissed')),
    created_at      timestamptz NOT NULL DEFAULT now()
);

-- person_id is the person to update; null suggests a new person.
CREATE TABLE person_suggestion (
    id              bigint PRIMARY KEY DEFAULT nextval('suggestion_id_seq'),
    session_id      bigint REFERENCES session (id) ON DELETE CASCADE,
    document_id     bigint REFERENCES document (id) ON DELETE CASCADE,
    person_id       bigint REFERENCES person (id) ON DELETE CASCADE,
    name            text NOT NULL DEFAULT '',
    aliases         text[] NOT NULL DEFAULT '{}',
    heard_as        text[] NOT NULL DEFAULT '{}',
    say_as          text NOT NULL DEFAULT '',
    relationship    text NOT NULL DEFAULT '',
    pronouns        text NOT NULL DEFAULT '',
    gender_identity text NOT NULL DEFAULT '',
    notes           text NOT NULL DEFAULT '',
    notes_mode      text NOT NULL DEFAULT '' CHECK (notes_mode IN ('', 'replace')),
    reason          text NOT NULL DEFAULT '',
    status          text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'accepted', 'dismissed')),
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE term_suggestion (
    id          bigint PRIMARY KEY DEFAULT nextval('suggestion_id_seq'),
    session_id  bigint REFERENCES session (id) ON DELETE CASCADE,
    document_id bigint REFERENCES document (id) ON DELETE CASCADE,
    term        text NOT NULL DEFAULT '',
    say_as      text NOT NULL DEFAULT '',
    heard_as    text[] NOT NULL DEFAULT '{}',
    reason      text NOT NULL DEFAULT '',
    status      text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'accepted', 'dismissed')),
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- A change to an open commitment; a null column leaves that part as it is. due_time goes
-- with due_on (null there clears the time). goal_id has no foreign key: a deleted goal
-- should make accepting fail, not drop the link silently.
CREATE TABLE commitment_suggestion (
    id            bigint PRIMARY KEY DEFAULT nextval('suggestion_id_seq'),
    session_id    bigint REFERENCES session (id) ON DELETE CASCADE,
    document_id   bigint REFERENCES document (id) ON DELETE CASCADE,
    commitment_id bigint NOT NULL REFERENCES commitment (id) ON DELETE CASCADE,
    new_status    text CHECK (new_status IN ('done', 'dropped', 'later')),
    outcome_md    text,
    helpfulness   smallint CHECK (helpfulness BETWEEN 1 AND 5),
    description   text,
    due_on        date,
    due_time      text CHECK (due_time ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
    goal_id       bigint,
    reason        text NOT NULL DEFAULT '',
    status        text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'accepted', 'dismissed')),
    created_at    timestamptz NOT NULL DEFAULT now()
);

INSERT INTO about_suggestion (id, session_id, document_id, about_text, reason, status, created_at)
SELECT id, session_id, document_id, about_text, reason, status, created_at FROM profile_suggestion WHERE kind = 'about';

INSERT INTO timeline_suggestion (id, session_id, document_id, occurred_on, occurred_time, period_label, title, body_md, category, reason, status, created_at)
SELECT id, session_id, document_id, occurred_on, occurred_time, period_label, title, body_md, category, reason, status, created_at
FROM profile_suggestion WHERE kind = 'timeline';

INSERT INTO identity_suggestion (id, session_id, document_id, name, say_as, pronouns, gender_identity, assistant_name, reason, status, created_at)
SELECT id, session_id, document_id, COALESCE(fields->>'name', ''), COALESCE(fields->>'say_as', ''), COALESCE(fields->>'pronouns', ''),
       COALESCE(fields->>'gender_identity', ''), COALESCE(fields->>'assistant_name', ''), reason, status, created_at
FROM profile_suggestion WHERE kind = 'identity';

INSERT INTO person_suggestion (id, session_id, document_id, person_id, name, aliases, heard_as, say_as, relationship, pronouns, gender_identity, notes, notes_mode, reason, status, created_at)
SELECT id, session_id, document_id, person_id, COALESCE(fields->>'name', ''),
       ARRAY(SELECT jsonb_array_elements_text(CASE WHEN jsonb_typeof(fields->'aliases') = 'array' THEN fields->'aliases' ELSE '[]' END)),
       ARRAY(SELECT jsonb_array_elements_text(CASE WHEN jsonb_typeof(fields->'heard_as') = 'array' THEN fields->'heard_as' ELSE '[]' END)),
       COALESCE(fields->>'say_as', ''), COALESCE(fields->>'relationship', ''), COALESCE(fields->>'pronouns', ''),
       COALESCE(fields->>'gender_identity', ''), COALESCE(fields->>'notes', ''),
       CASE WHEN fields->>'notes_mode' = 'replace' THEN 'replace' ELSE '' END, reason, status, created_at
FROM profile_suggestion WHERE kind = 'person';

INSERT INTO term_suggestion (id, session_id, document_id, term, say_as, heard_as, reason, status, created_at)
SELECT id, session_id, document_id, COALESCE(fields->>'term', ''), COALESCE(fields->>'say_as', ''),
       ARRAY(SELECT jsonb_array_elements_text(CASE WHEN jsonb_typeof(fields->'heard_as') = 'array' THEN fields->'heard_as' ELSE '[]' END)),
       reason, status, created_at
FROM profile_suggestion WHERE kind = 'term';

INSERT INTO commitment_suggestion (id, session_id, document_id, commitment_id, new_status, outcome_md, helpfulness, description, due_on, due_time, goal_id, reason, status, created_at)
SELECT id, session_id, document_id, commitment_id, fields->>'status', fields->>'outcome_md', (fields->>'helpfulness')::smallint,
       fields->>'description', (fields->>'due_on')::date, fields->>'due_time', (fields->>'goal_id')::bigint, reason, status, created_at
FROM profile_suggestion WHERE kind = 'commitment' AND commitment_id IS NOT NULL;

DROP TABLE profile_suggestion;

-- Every suggestion in the shape the API sends: the common columns, the timeline and about
-- columns (empty for other kinds), and the other kinds' values as "fields".
CREATE VIEW suggestion AS
SELECT id, session_id, document_id, 'about'::text AS kind, about_text, NULL::date AS occurred_on, NULL::text AS occurred_time,
       ''::text AS period_label, ''::text AS title, ''::text AS body_md, ''::text AS category, '{}'::jsonb AS fields,
       NULL::bigint AS person_id, NULL::bigint AS commitment_id, reason, status, created_at
FROM about_suggestion
UNION ALL
SELECT id, session_id, document_id, 'timeline', '', occurred_on, occurred_time, period_label, title, body_md, category, '{}',
       NULL, NULL, reason, status, created_at
FROM timeline_suggestion
UNION ALL
SELECT id, session_id, document_id, 'identity', '', NULL, NULL, '', '', '', '',
       jsonb_build_object('name', name, 'say_as', say_as, 'pronouns', pronouns, 'gender_identity', gender_identity, 'assistant_name', assistant_name),
       NULL, NULL, reason, status, created_at
FROM identity_suggestion
UNION ALL
SELECT id, session_id, document_id, 'person', '', NULL, NULL, '', '', '', '',
       jsonb_build_object('name', name, 'aliases', to_jsonb(aliases), 'heard_as', to_jsonb(heard_as), 'say_as', say_as, 'relationship', relationship,
                          'pronouns', pronouns, 'gender_identity', gender_identity, 'notes', notes)
         || CASE WHEN notes_mode = '' THEN '{}'::jsonb ELSE jsonb_build_object('notes_mode', notes_mode) END,
       person_id, NULL, reason, status, created_at
FROM person_suggestion
UNION ALL
SELECT id, session_id, document_id, 'term', '', NULL, NULL, '', '', '', '',
       jsonb_build_object('term', term, 'say_as', say_as, 'heard_as', to_jsonb(heard_as)),
       NULL, NULL, reason, status, created_at
FROM term_suggestion
UNION ALL
SELECT id, session_id, document_id, 'commitment', '', NULL, NULL, '', '', '', '',
       jsonb_build_object('status', new_status, 'outcome_md', outcome_md, 'helpfulness', helpfulness, 'description', description,
                          'due_on', due_on, 'due_time', due_time, 'goal_id', goal_id),
       NULL, commitment_id, reason, status, created_at
FROM commitment_suggestion;

-- +goose Down
CREATE TABLE profile_suggestion (
    id            bigserial PRIMARY KEY,
    session_id    bigint REFERENCES session (id) ON DELETE CASCADE,
    document_id   bigint REFERENCES document (id) ON DELETE CASCADE,
    kind          text NOT NULL CHECK (kind IN ('about', 'timeline', 'identity', 'person', 'commitment', 'term')),
    about_text    text NOT NULL DEFAULT '',
    occurred_on   date,
    period_label  text NOT NULL DEFAULT '',
    title         text NOT NULL DEFAULT '',
    body_md       text NOT NULL DEFAULT '',
    category      text NOT NULL DEFAULT '',
    reason        text NOT NULL DEFAULT '',
    status        text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'accepted', 'dismissed')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    person_id     bigint REFERENCES person (id) ON DELETE CASCADE,
    fields        jsonb NOT NULL DEFAULT '{}',
    commitment_id bigint REFERENCES commitment (id) ON DELETE CASCADE,
    occurred_time text CHECK (occurred_time ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$')
);
CREATE INDEX profile_suggestion_status_idx ON profile_suggestion (status);
INSERT INTO profile_suggestion (id, session_id, document_id, kind, about_text, occurred_on, period_label, title, body_md, category, reason, status, created_at, person_id, fields, commitment_id, occurred_time)
SELECT id, session_id, document_id, kind, about_text, occurred_on, period_label, title, body_md, category, reason, status, created_at, person_id, fields, commitment_id, occurred_time
FROM suggestion;
SELECT setval('profile_suggestion_id_seq', COALESCE((SELECT max(id) FROM profile_suggestion), 0) + 1, false);
DROP VIEW suggestion;
DROP TABLE about_suggestion, timeline_suggestion, identity_suggestion, person_suggestion, term_suggestion, commitment_suggestion;
DROP SEQUENCE suggestion_id_seq;
