-- +goose Up
-- The browser's IANA time zone (e.g. America/Denver), so dates, Eddy's clock and reminders follow the user. '' until a browser reports one.
ALTER TABLE preference ADD COLUMN time_zone text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE preference DROP COLUMN time_zone;
