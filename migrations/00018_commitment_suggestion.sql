-- +goose Up
-- Eddy can suggest closing out or editing an open commitment: fields holds the
-- proposed change; commitment_id is the commitment it applies to.
ALTER TABLE profile_suggestion DROP CONSTRAINT profile_suggestion_kind_check;
ALTER TABLE profile_suggestion ADD CONSTRAINT profile_suggestion_kind_check CHECK (kind IN ('about', 'timeline', 'identity', 'person', 'commitment'));
ALTER TABLE profile_suggestion ADD COLUMN commitment_id bigint REFERENCES commitment (id) ON DELETE CASCADE;

-- +goose Down
DELETE FROM profile_suggestion WHERE kind = 'commitment';
ALTER TABLE profile_suggestion DROP COLUMN commitment_id;
ALTER TABLE profile_suggestion DROP CONSTRAINT profile_suggestion_kind_check;
ALTER TABLE profile_suggestion ADD CONSTRAINT profile_suggestion_kind_check CHECK (kind IN ('about', 'timeline', 'identity', 'person'));
