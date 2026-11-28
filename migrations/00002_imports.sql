-- +goose Up
CREATE TABLE document (
    id          bigserial PRIMARY KEY,
    kind        text NOT NULL CHECK (kind IN ('transcript', 'personal_note')),
    title       text NOT NULL,
    occurred_on date,
    filename    text NOT NULL,
    content     text NOT NULL,
    self_label  text,
    status      text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'digested', 'failed')),
    error       text,
    digest      jsonb,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX document_status_idx ON document (status);

CREATE TABLE document_chunk (
    id            bigserial PRIMARY KEY,
    document_id   bigint NOT NULL REFERENCES document (id) ON DELETE CASCADE,
    seq           int NOT NULL,
    speaker       text,
    start_seconds int,
    text          text NOT NULL,
    tsv           tsvector GENERATED ALWAYS AS (to_tsvector('english', text)) STORED,
    UNIQUE (document_id, seq)
);
CREATE INDEX document_chunk_tsv_idx ON document_chunk USING gin (tsv);

-- array_to_string is only STABLE, which generated columns reject.
-- +goose StatementBegin
CREATE FUNCTION immutable_array_to_string(text[]) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$ SELECT array_to_string($1, ' ') $$;
-- +goose StatementEnd

ALTER TABLE session_note ADD COLUMN tsv tsvector
    GENERATED ALWAYS AS (to_tsvector('english', summary_md || ' ' || immutable_array_to_string(themes))) STORED;

ALTER TABLE message ADD COLUMN tsv tsvector GENERATED ALWAYS AS (to_tsvector('english', text)) STORED;
CREATE INDEX message_tsv_idx ON message USING gin (tsv);

CREATE TABLE book (
    id         bigserial PRIMARY KEY,
    title      text NOT NULL,
    author     text NOT NULL,
    filename   text NOT NULL,
    page_count int NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE skill_draft_job (
    id          bigserial PRIMARY KEY,
    book_id     bigint NOT NULL REFERENCES book (id) ON DELETE CASCADE,
    first_page  int NOT NULL,
    last_page   int NOT NULL,
    page_offset int NOT NULL DEFAULT 0,
    focus       text NOT NULL DEFAULT '',
    status      text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'done', 'failed')),
    error       text,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE skill (
    slug       text PRIMARY KEY,
    markdown   text NOT NULL,
    status     text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'approved')),
    job_id     bigint REFERENCES skill_draft_job (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE skill, skill_draft_job, book, document_chunk, document;
ALTER TABLE message DROP COLUMN tsv;
ALTER TABLE session_note DROP COLUMN tsv;
DROP FUNCTION immutable_array_to_string(text[]);
