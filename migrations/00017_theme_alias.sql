-- +goose Up
-- Near-duplicate themes ("deadline worry", "worry about deadlines") counted as one.
-- Notes and digests keep their own wording; Insights maps each theme here before counting.
CREATE TABLE theme_alias (
    theme     text PRIMARY KEY CHECK (theme = lower(trim(theme))),
    canonical text NOT NULL CHECK (canonical <> '')
);

-- +goose Down
DROP TABLE theme_alias;
