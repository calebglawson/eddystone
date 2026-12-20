-- +goose Up
-- The "I'm wearing headphones" setting is gone: the speaker echo guard now applies everywhere,
-- and browser echo cancellation already lets the user talk over Eddy. This drops each user's
-- saved headphones choice (a single on/off preference); nothing else is touched.
ALTER TABLE preference DROP COLUMN headphones;

-- +goose Down
ALTER TABLE preference ADD COLUMN headphones boolean NOT NULL DEFAULT false;
