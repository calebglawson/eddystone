-- +goose Up
-- A skill row now also edits a built-in (same slug, approved) or retires a skill
-- (status retired), and a merged draft records the skills it replaces.
ALTER TABLE skill DROP CONSTRAINT skill_status_check;
ALTER TABLE skill ADD CONSTRAINT skill_status_check CHECK (status IN ('draft', 'approved', 'retired'));
ALTER TABLE skill ADD COLUMN merged_into text;
ALTER TABLE skill ADD COLUMN replaces text[] NOT NULL DEFAULT '{}';

-- Groups of skills Claude found overlapping; dismissed groups are not suggested again.
CREATE TABLE skill_merge_suggestion (
    id         bigserial PRIMARY KEY,
    slugs      text[] NOT NULL,
    reason     text NOT NULL,
    status     text NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'dismissed', 'merged')),
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE skill_merge_suggestion;
DELETE FROM skill WHERE status = 'retired';
ALTER TABLE skill DROP COLUMN replaces;
ALTER TABLE skill DROP COLUMN merged_into;
ALTER TABLE skill DROP CONSTRAINT skill_status_check;
ALTER TABLE skill ADD CONSTRAINT skill_status_check CHECK (status IN ('draft', 'approved'));
