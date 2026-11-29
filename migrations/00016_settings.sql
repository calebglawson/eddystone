-- +goose Up
-- Appearance and voice settings, kept on the server so a browser that clears its storage keeps them.
-- voice_mode is null until the user picks one; the app then chooses from what's set up.
ALTER TABLE preference
    ADD COLUMN theme      text    NOT NULL DEFAULT 'system' CHECK (theme IN ('system', 'light', 'dark')),
    ADD COLUMN voice_mode text    CHECK (voice_mode IN ('type', 'talk')),
    ADD COLUMN read_aloud boolean NOT NULL DEFAULT true,
    ADD COLUMN voice      text    NOT NULL DEFAULT '',
    ADD COLUMN headphones boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE preference DROP COLUMN theme, DROP COLUMN voice_mode, DROP COLUMN read_aloud, DROP COLUMN voice, DROP COLUMN headphones;
