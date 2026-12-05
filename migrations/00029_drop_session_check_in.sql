-- +goose Up
-- Session length is a fixed schedule now (check-ins at 45/60/75, wrap-up at 85, over at 90), so the
-- check-in setting goes. This drops each user's chosen value, as the maintainer decided.
ALTER TABLE preference DROP COLUMN session_check_in_minutes;

-- +goose Down
ALTER TABLE preference ADD COLUMN session_check_in_minutes int NOT NULL DEFAULT 45;
