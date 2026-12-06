-- +goose Up
-- Reminder times move into Settings: a morning and a night digest, each with a switch.
-- An empty morning time means the config's reminder_time, so existing installs keep
-- theirs; night starts off. Adds columns only.
ALTER TABLE preference ADD COLUMN morning_reminder boolean NOT NULL DEFAULT true;
ALTER TABLE preference ADD COLUMN morning_reminder_at text NOT NULL DEFAULT '';
ALTER TABLE preference ADD COLUMN night_reminder boolean NOT NULL DEFAULT false;
ALTER TABLE preference ADD COLUMN night_reminder_at text NOT NULL DEFAULT '21:00';

-- +goose Down
ALTER TABLE preference DROP COLUMN night_reminder_at;
ALTER TABLE preference DROP COLUMN night_reminder;
ALTER TABLE preference DROP COLUMN morning_reminder_at;
ALTER TABLE preference DROP COLUMN morning_reminder;
