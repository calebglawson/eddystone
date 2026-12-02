-- +goose Up
-- An optional time of day beside each date, "HH:MM" on the user's clock (see preference.time_zone).
-- NULL means the date alone, as before; existing rows keep NULL.
ALTER TABLE commitment         ADD COLUMN due_time      text CHECK (due_time ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$');
ALTER TABLE goal               ADD COLUMN target_time   text CHECK (target_time ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$');
ALTER TABLE timeline_event     ADD COLUMN occurred_time text CHECK (occurred_time ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$');
ALTER TABLE document           ADD COLUMN occurred_time text CHECK (occurred_time ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$');
ALTER TABLE profile_suggestion ADD COLUMN occurred_time text CHECK (occurred_time ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$');
-- Timed reminders: when a commitment's due-time notification went out, so it goes once.
ALTER TABLE commitment         ADD COLUMN due_reminded_at timestamptz;

-- +goose Down
ALTER TABLE commitment DROP COLUMN due_time, DROP COLUMN due_reminded_at;
ALTER TABLE goal DROP COLUMN target_time;
ALTER TABLE timeline_event DROP COLUMN occurred_time;
ALTER TABLE document DROP COLUMN occurred_time;
ALTER TABLE profile_suggestion DROP COLUMN occurred_time;
