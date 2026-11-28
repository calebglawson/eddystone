-- +goose Up
CREATE TABLE profile (
    id         smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    about_md   text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO profile (id) VALUES (1);

CREATE TABLE timeline_event (
    id           bigserial PRIMARY KEY,
    occurred_on  date,
    period_label text NOT NULL DEFAULT '',
    title        text NOT NULL,
    body_md      text NOT NULL DEFAULT '',
    category     text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE instrument_response (
    id              bigserial PRIMARY KEY,
    instrument_code text NOT NULL,
    answers         jsonb NOT NULL,
    scores          jsonb NOT NULL,
    completed_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX instrument_response_code_idx ON instrument_response (instrument_code, completed_at DESC);

CREATE TABLE session (
    id         bigserial PRIMARY KEY,
    title      text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL DEFAULT now(),
    ended_at   timestamptz
);

-- One row per API turn. text is what the UI shows (empty for tool-result turns);
-- blocks is the exact API content, replayed unchanged so thinking blocks stay valid.
CREATE TABLE message (
    id         bigserial PRIMARY KEY,
    session_id bigint NOT NULL REFERENCES session (id) ON DELETE CASCADE,
    role       text NOT NULL CHECK (role IN ('user', 'assistant')),
    text       text NOT NULL DEFAULT '',
    blocks     jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX message_session_idx ON message (session_id, id);

CREATE TABLE session_note (
    session_id       bigint PRIMARY KEY REFERENCES session (id) ON DELETE CASCADE,
    summary_md       text NOT NULL,
    themes           text[] NOT NULL DEFAULT '{}',
    feelings         jsonb NOT NULL DEFAULT '[]',
    skills_discussed text[] NOT NULL DEFAULT '{}',
    created_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE commitment (
    id             bigserial PRIMARY KEY,
    session_id     bigint NOT NULL REFERENCES session (id) ON DELETE CASCADE,
    skill_slug     text,
    description    text NOT NULL,
    due_on         date,
    status         text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'active', 'done', 'dropped')),
    outcome_md     text,
    helpfulness    smallint CHECK (helpfulness BETWEEN 1 AND 5),
    followed_up_at timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX commitment_status_idx ON commitment (status);

-- +goose Down
DROP TABLE commitment, session_note, message, session, instrument_response, timeline_event, profile;
