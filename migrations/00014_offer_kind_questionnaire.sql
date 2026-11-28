-- +goose Up
-- A questionnaire offer is called that everywhere now, not "measure".
ALTER TABLE session_offer DROP CONSTRAINT session_offer_kind_check;
UPDATE session_offer SET kind = 'questionnaire' WHERE kind = 'measure';
ALTER TABLE session_offer ADD CONSTRAINT session_offer_kind_check CHECK (kind IN ('voice', 'questionnaire'));

-- +goose Down
ALTER TABLE session_offer DROP CONSTRAINT session_offer_kind_check;
UPDATE session_offer SET kind = 'measure' WHERE kind = 'questionnaire';
ALTER TABLE session_offer ADD CONSTRAINT session_offer_kind_check CHECK (kind IN ('voice', 'measure'));
