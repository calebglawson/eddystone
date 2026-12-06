-- +goose Up
-- Web lookups send a short query to Anthropic's search. A new install starts with
-- them off; an existing one (it has sessions) keeps them on, as before.
ALTER TABLE preference ADD COLUMN web_lookups boolean NOT NULL DEFAULT false;
UPDATE preference SET web_lookups = EXISTS (SELECT 1 FROM session);
-- support_region is a city or region the user types, used only when finding support groups.
ALTER TABLE preference ADD COLUMN support_region text NOT NULL DEFAULT '';
-- safety_noted_at marks a session where Eddy responded to a safety concern; web lookups stop for it.
ALTER TABLE session ADD COLUMN safety_noted_at timestamptz;

-- +goose Down
ALTER TABLE session DROP COLUMN safety_noted_at;
ALTER TABLE preference DROP COLUMN support_region;
ALTER TABLE preference DROP COLUMN web_lookups;
