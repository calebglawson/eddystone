-- +goose Up
-- A commitment suggestion can now link the commitment to a library skill. Adds a nullable
-- column and a view field; no existing data changes.
ALTER TABLE commitment_suggestion ADD COLUMN skill_slug text;

CREATE OR REPLACE VIEW suggestion AS
SELECT id, session_id, document_id, 'about'::text AS kind, about_text, NULL::date AS occurred_on, NULL::text AS occurred_time,
       ''::text AS period_label, ''::text AS title, ''::text AS body_md, ''::text AS category, '{}'::jsonb AS fields,
       NULL::bigint AS person_id, NULL::bigint AS commitment_id, reason, status, created_at, NULL::bigint AS timeline_event_id
FROM about_suggestion
UNION ALL
SELECT id, session_id, document_id, 'timeline', '', occurred_on, occurred_time, period_label, title, body_md, category, '{}',
       NULL, NULL, reason, status, created_at, timeline_event_id
FROM timeline_suggestion
UNION ALL
SELECT id, session_id, document_id, 'identity', '', NULL, NULL, '', '', '', '',
       jsonb_build_object('name', name, 'say_as', say_as, 'pronouns', pronouns, 'gender_identity', gender_identity, 'assistant_name', assistant_name),
       NULL, NULL, reason, status, created_at, NULL
FROM identity_suggestion
UNION ALL
SELECT id, session_id, document_id, 'person', '', NULL, NULL, '', '', '', '',
       jsonb_build_object('name', name, 'aliases', to_jsonb(aliases), 'heard_as', to_jsonb(heard_as), 'say_as', say_as, 'relationship', relationship,
                          'pronouns', pronouns, 'gender_identity', gender_identity, 'notes', notes)
         || CASE WHEN notes_mode = '' THEN '{}'::jsonb ELSE jsonb_build_object('notes_mode', notes_mode) END,
       person_id, NULL, reason, status, created_at, NULL
FROM person_suggestion
UNION ALL
SELECT id, session_id, document_id, 'term', '', NULL, NULL, '', '', '', '',
       jsonb_build_object('term', term, 'say_as', say_as, 'heard_as', to_jsonb(heard_as)),
       NULL, NULL, reason, status, created_at, NULL
FROM term_suggestion
UNION ALL
SELECT id, session_id, document_id, 'commitment', '', NULL, NULL, '', '', '', '',
       jsonb_build_object('status', new_status, 'outcome_md', outcome_md, 'helpfulness', helpfulness, 'description', description,
                          'due_on', due_on, 'due_time', due_time, 'goal_id', goal_id, 'skill_slug', skill_slug),
       NULL, commitment_id, reason, status, created_at, NULL
FROM commitment_suggestion;


-- +goose Down
CREATE OR REPLACE VIEW suggestion AS
SELECT id, session_id, document_id, 'about'::text AS kind, about_text, NULL::date AS occurred_on, NULL::text AS occurred_time,
       ''::text AS period_label, ''::text AS title, ''::text AS body_md, ''::text AS category, '{}'::jsonb AS fields,
       NULL::bigint AS person_id, NULL::bigint AS commitment_id, reason, status, created_at, NULL::bigint AS timeline_event_id
FROM about_suggestion
UNION ALL
SELECT id, session_id, document_id, 'timeline', '', occurred_on, occurred_time, period_label, title, body_md, category, '{}',
       NULL, NULL, reason, status, created_at, timeline_event_id
FROM timeline_suggestion
UNION ALL
SELECT id, session_id, document_id, 'identity', '', NULL, NULL, '', '', '', '',
       jsonb_build_object('name', name, 'say_as', say_as, 'pronouns', pronouns, 'gender_identity', gender_identity, 'assistant_name', assistant_name),
       NULL, NULL, reason, status, created_at, NULL
FROM identity_suggestion
UNION ALL
SELECT id, session_id, document_id, 'person', '', NULL, NULL, '', '', '', '',
       jsonb_build_object('name', name, 'aliases', to_jsonb(aliases), 'heard_as', to_jsonb(heard_as), 'say_as', say_as, 'relationship', relationship,
                          'pronouns', pronouns, 'gender_identity', gender_identity, 'notes', notes)
         || CASE WHEN notes_mode = '' THEN '{}'::jsonb ELSE jsonb_build_object('notes_mode', notes_mode) END,
       person_id, NULL, reason, status, created_at, NULL
FROM person_suggestion
UNION ALL
SELECT id, session_id, document_id, 'term', '', NULL, NULL, '', '', '', '',
       jsonb_build_object('term', term, 'say_as', say_as, 'heard_as', to_jsonb(heard_as)),
       NULL, NULL, reason, status, created_at, NULL
FROM term_suggestion
UNION ALL
SELECT id, session_id, document_id, 'commitment', '', NULL, NULL, '', '', '', '',
       jsonb_build_object('status', new_status, 'outcome_md', outcome_md, 'helpfulness', helpfulness, 'description', description,
                          'due_on', due_on, 'due_time', due_time, 'goal_id', goal_id),
       NULL, commitment_id, reason, status, created_at, NULL
FROM commitment_suggestion;


ALTER TABLE commitment_suggestion DROP COLUMN skill_slug;
