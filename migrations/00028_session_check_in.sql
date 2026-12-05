-- +goose Up
-- After this many active minutes in one session, Eddy checks in once about keeping going; 0 is off.
ALTER TABLE preference ADD COLUMN session_check_in_minutes int NOT NULL DEFAULT 45;

-- +goose Down
ALTER TABLE preference DROP COLUMN session_check_in_minutes;
