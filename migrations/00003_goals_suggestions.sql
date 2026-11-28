-- +goose Up
CREATE TABLE goal (
    id         bigserial PRIMARY KEY,
    session_id bigint REFERENCES session (id) ON DELETE SET NULL,
    title      text NOT NULL,
    why_md     text NOT NULL DEFAULT '',
    status     text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'active', 'achieved', 'dropped')),
    target_on  date,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX goal_status_idx ON goal (status);

ALTER TABLE commitment ADD COLUMN goal_id bigint REFERENCES goal (id) ON DELETE SET NULL;

-- Additions to the About me page or the timeline, proposed by a session or an import digest.
CREATE TABLE profile_suggestion (
    id           bigserial PRIMARY KEY,
    session_id   bigint REFERENCES session (id) ON DELETE CASCADE,
    document_id  bigint REFERENCES document (id) ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('about', 'timeline')),
    about_text   text NOT NULL DEFAULT '',
    occurred_on  date,
    period_label text NOT NULL DEFAULT '',
    title        text NOT NULL DEFAULT '',
    body_md      text NOT NULL DEFAULT '',
    category     text NOT NULL DEFAULT '',
    reason       text NOT NULL DEFAULT '',
    status       text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'accepted', 'dismissed')),
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX profile_suggestion_status_idx ON profile_suggestion (status);

-- Existing digests' About-me suggestions become reviewable rows.
INSERT INTO profile_suggestion (document_id, kind, about_text)
SELECT d.id, 'about', s.text
FROM document d, jsonb_array_elements_text(d.digest -> 'profile_suggestions') AS s(text)
WHERE d.digest IS NOT NULL AND btrim(s.text) <> '';

ALTER TABLE instrument_response ADD COLUMN explanation_md text;

ALTER TABLE skill_draft_job
    ADD COLUMN batches_done  int NOT NULL DEFAULT 0,
    ADD COLUMN batches_total int NOT NULL DEFAULT 1;

-- +goose Down
ALTER TABLE skill_draft_job DROP COLUMN batches_done, DROP COLUMN batches_total;
ALTER TABLE instrument_response DROP COLUMN explanation_md;
DROP TABLE profile_suggestion;
ALTER TABLE commitment DROP COLUMN goal_id;
DROP TABLE goal;
