-- +goose Up
-- A merge suggestion whose combined draft has been written but not yet approved or discarded.
-- It leaves the open list while the draft waits, and goes back to 'proposed' if the draft is discarded.
ALTER TABLE skill_merge_suggestion DROP CONSTRAINT skill_merge_suggestion_status_check;
ALTER TABLE skill_merge_suggestion ADD CONSTRAINT skill_merge_suggestion_status_check
    CHECK (status IN ('proposed', 'drafted', 'dismissed', 'merged'));

-- +goose Down
UPDATE skill_merge_suggestion SET status = 'proposed' WHERE status = 'drafted';
ALTER TABLE skill_merge_suggestion DROP CONSTRAINT skill_merge_suggestion_status_check;
ALTER TABLE skill_merge_suggestion ADD CONSTRAINT skill_merge_suggestion_status_check
    CHECK (status IN ('proposed', 'dismissed', 'merged'));
