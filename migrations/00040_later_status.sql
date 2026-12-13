-- +goose Up
-- Someday is now called Later in the app and the API, so the stored status follows.
-- The maintainer decided on the rename; this rewrites the status of parked commitments
-- from 'someday' to 'later', in commitments and in suggested commitment changes, and nothing else. The column someday_review_on keeps its name
-- (database names stay, see CONTRIBUTING.md).
ALTER TABLE commitment DROP CONSTRAINT commitment_status_check;
UPDATE commitment SET status = 'later' WHERE status = 'someday';
UPDATE profile_suggestion SET fields = jsonb_set(fields, '{status}', '"later"') WHERE fields->>'status' = 'someday';
ALTER TABLE commitment ADD CONSTRAINT commitment_status_check CHECK (status IN ('proposed', 'active', 'done', 'dropped', 'later'));

-- +goose Down
ALTER TABLE commitment DROP CONSTRAINT commitment_status_check;
UPDATE commitment SET status = 'someday' WHERE status = 'later';
UPDATE profile_suggestion SET fields = jsonb_set(fields, '{status}', '"someday"') WHERE fields->>'status' = 'later';
ALTER TABLE commitment ADD CONSTRAINT commitment_status_check CHECK (status IN ('proposed', 'active', 'done', 'dropped', 'someday'));
