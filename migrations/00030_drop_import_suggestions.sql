-- +goose Up
-- Import digests no longer suggest About-me additions, and nothing shows the ones they made.
-- As the maintainer decided, they are deleted, whatever their status; accepted ones were
-- already copied into About me.
DELETE FROM profile_suggestion WHERE document_id IS NOT NULL;

-- +goose Down
SELECT 1;
