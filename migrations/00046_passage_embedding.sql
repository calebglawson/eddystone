-- +goose Up
-- One vector per searchable passage, for search by meaning (embed_url). Derived data: a row
-- goes when its passage does, and the API refills whatever is missing, so emptying the table
-- is safe (do it after changing the model). Adds a table; no existing data changes.
CREATE TABLE passage_embedding (
    message_id        bigint UNIQUE REFERENCES message (id) ON DELETE CASCADE,
    session_note_id   bigint UNIQUE REFERENCES session_note (session_id) ON DELETE CASCADE,
    document_chunk_id bigint UNIQUE REFERENCES document_chunk (id) ON DELETE CASCADE,
    part text NOT NULL GENERATED ALWAYS AS (CASE WHEN message_id IS NOT NULL THEN 'message' WHEN session_note_id IS NOT NULL THEN 'note' ELSE 'chunk' END) STORED,
    pid  bigint NOT NULL GENERATED ALWAYS AS (COALESCE(message_id, session_note_id, document_chunk_id)) STORED,
    embedding bytea NOT NULL, -- little-endian float32s, unit length
    PRIMARY KEY (part, pid),
    CHECK (num_nonnulls(message_id, session_note_id, document_chunk_id) = 1)
);

-- +goose Down
DROP TABLE passage_embedding;
