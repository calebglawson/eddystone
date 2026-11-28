-- +goose Up
-- Feelings named with a target ("anger toward daniel") become a plain feeling and
-- who it's about ({"name": "anger", "about": "daniel"}), so the chart has one line
-- per feeling. Feelings that already have "about" are left alone, so this is idempotent.
UPDATE session_note n SET feelings = (
    SELECT coalesce(jsonb_agg(
        CASE
            WHEN f ? 'about' THEN f
            WHEN m IS NULL THEN f || jsonb_build_object('about', '')
            ELSE jsonb_build_object('name', btrim(m[1]), 'about', btrim(m[2]), 'intensity', f -> 'intensity')
        END ORDER BY ord), '[]'::jsonb)
    FROM jsonb_array_elements(n.feelings) WITH ORDINALITY AS e(f, ord),
         LATERAL (SELECT regexp_match(f ->> 'name', '^(.+?)\s+(?:towards?|about|at|by|with|for|over)\s+(.+)$', 'i') AS m) AS x
)
WHERE jsonb_typeof(n.feelings) = 'array' AND jsonb_array_length(n.feelings) > 0;

-- +goose Down
-- The split is kept: older code ignores the "about" key.
SELECT 1;
