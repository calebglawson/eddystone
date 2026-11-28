-- +goose Up
-- A live recording is a transcript document in status 'recording' until it is finished.
ALTER TABLE document DROP CONSTRAINT document_status_check;
ALTER TABLE document ADD CONSTRAINT document_status_check CHECK (status IN ('recording', 'pending', 'digested', 'failed'));
ALTER TABLE document ADD COLUMN other_label text;

CREATE TABLE recording_segment (
    id          bigserial PRIMARY KEY,
    document_id bigint NOT NULL REFERENCES document (id) ON DELETE CASCADE,
    speaker     text NOT NULL CHECK (speaker IN ('you', 'them')),
    start_ms    int NOT NULL,
    text        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (document_id, speaker, start_ms)
);

-- +goose Down
DROP TABLE recording_segment;
DELETE FROM document WHERE status = 'recording';
ALTER TABLE document DROP COLUMN other_label;
ALTER TABLE document DROP CONSTRAINT document_status_check;
ALTER TABLE document ADD CONSTRAINT document_status_check CHECK (status IN ('pending', 'digested', 'failed'));
