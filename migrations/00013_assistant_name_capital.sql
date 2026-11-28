-- +goose Up
-- The assistant's default name is written as a name now: Eddy. The app is Eddystone.
ALTER TABLE profile ALTER COLUMN assistant_name SET DEFAULT 'Eddy';
UPDATE profile SET assistant_name = 'Eddy' WHERE assistant_name = 'eddy';

-- +goose Down
ALTER TABLE profile ALTER COLUMN assistant_name SET DEFAULT 'eddy';
UPDATE profile SET assistant_name = 'eddy' WHERE assistant_name = 'Eddy';
