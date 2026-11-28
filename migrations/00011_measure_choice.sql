-- +goose Up
-- Which questionnaires the user does. No row means the default (see instruments.DefaultActive).
CREATE TABLE measure_choice (
    code       text PRIMARY KEY,
    active     boolean NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE measure_choice;
