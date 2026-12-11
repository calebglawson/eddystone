-- +goose Up
-- How dictation mishears a glossary term ("Seafaces" for C-FACIS), so transcripts can be
-- corrected the way person.heard_as corrects names. A term may now have only these, with
-- no spoken form, when the voice already says it right. Adds a column; no data is rewritten.
ALTER TABLE glossary_term ADD COLUMN heard_as text[] NOT NULL DEFAULT '{}';

-- +goose Down
-- Rolling back drops the heard-as forms and any term saved with only those.
DELETE FROM glossary_term WHERE say_as = '';
ALTER TABLE glossary_term DROP COLUMN heard_as;
