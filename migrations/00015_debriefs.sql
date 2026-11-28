-- +goose Up
-- A conversation is a chat export of the user talking with someone, outside therapy.
ALTER TABLE document DROP CONSTRAINT document_kind_check;
ALTER TABLE document ADD CONSTRAINT document_kind_check CHECK (kind IN ('transcript', 'personal_note', 'conversation'));

-- Descriptions of a chat export's images and transcripts of its audio, by path in the export.
ALTER TABLE document ADD COLUMN media jsonb NOT NULL DEFAULT '{}';

-- Media waiting to be described or transcribed. Rows go once processed: the media itself is never kept.
CREATE TABLE document_media (
    document_id bigint NOT NULL REFERENCES document(id) ON DELETE CASCADE,
    path        text NOT NULL,
    kind        text NOT NULL CHECK (kind IN ('image', 'audio')),
    sha256      text NOT NULL,
    data        bytea NOT NULL,
    PRIMARY KEY (document_id, path)
);

-- The document a session debriefs, if any.
ALTER TABLE session ADD COLUMN document_id bigint REFERENCES document(id) ON DELETE SET NULL;

-- Each greeting that offered to debrief a document.
CREATE TABLE debrief_offer (
    id          bigserial PRIMARY KEY,
    session_id  bigint NOT NULL REFERENCES session(id) ON DELETE CASCADE,
    document_id bigint NOT NULL REFERENCES document(id) ON DELETE CASCADE,
    offered_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX debrief_offer_document ON debrief_offer (document_id);

-- The user's settings. One row.
CREATE TABLE preference (
    id                      smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    debrief_offers          boolean NOT NULL DEFAULT true,
    debrief_offers_asked_at timestamptz
);
INSERT INTO preference (id) VALUES (1);

-- +goose Down
DROP TABLE preference;
DROP TABLE debrief_offer;
ALTER TABLE session DROP COLUMN document_id;
DROP TABLE document_media;
ALTER TABLE document DROP COLUMN media;
DELETE FROM document WHERE kind = 'conversation';
ALTER TABLE document DROP CONSTRAINT document_kind_check;
ALTER TABLE document ADD CONSTRAINT document_kind_check CHECK (kind IN ('transcript', 'personal_note'));
