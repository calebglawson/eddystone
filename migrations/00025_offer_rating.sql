-- +goose Up
-- Eddy can offer a card to rate a feeling (code is the feeling, about its person or topic).
ALTER TABLE session_offer DROP CONSTRAINT session_offer_kind_check;
ALTER TABLE session_offer ADD CONSTRAINT session_offer_kind_check CHECK (kind IN ('voice', 'questionnaire', 'rating'));
ALTER TABLE session_offer ADD COLUMN about text NOT NULL DEFAULT '';

-- +goose Down
DELETE FROM session_offer WHERE kind = 'rating';
ALTER TABLE session_offer DROP COLUMN about;
ALTER TABLE session_offer DROP CONSTRAINT session_offer_kind_check;
ALTER TABLE session_offer ADD CONSTRAINT session_offer_kind_check CHECK (kind IN ('voice', 'questionnaire'));
