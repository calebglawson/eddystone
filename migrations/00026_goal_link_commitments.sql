-- +goose Up
-- A suggested goal can offer to link open commitments that serve it; accepting the goal links them.
ALTER TABLE goal ADD COLUMN link_commitment_ids bigint[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE goal DROP COLUMN link_commitment_ids;
