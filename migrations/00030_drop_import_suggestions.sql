-- +goose Up
-- Import digests no longer suggest About-me additions. Undecided ones from earlier imports are
-- dismissed, not deleted; accepted ones are already in About me.
UPDATE profile_suggestion SET status = 'dismissed' WHERE document_id IS NOT NULL AND status = 'proposed';

-- +goose Down
SELECT 1;
