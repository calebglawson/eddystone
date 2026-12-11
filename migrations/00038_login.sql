-- +goose Up
-- Eddystone's own sign-in, replacing basic auth in front of it: the one user's login, and
-- the browsers signed in with it (by a hash of their cookie). Adds tables; no data is rewritten.
CREATE TABLE login (
    id integer PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    username text NOT NULL,
    password_hash text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sign_in (
    token_hash bytea PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
-- Rolling back drops the login; Caddy's basic auth has to protect the app again.
DROP TABLE sign_in;
DROP TABLE login;
