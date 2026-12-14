-- name: CampaignRules :one
SELECT rules FROM dnd.campaign WHERE id = @id::uuid;

-- name: MonsterToPlace :one
-- What monster.place copies onto its tokens, and what the content rules need: whether the campaign's
-- base edition has a live version of it (other_edition: if_missing).
SELECT m.id, m.name, m.size, m.hit_points, m.hit_dice, m.armor_class, m.token_url, m.is_srd,
       m.dnd_version_year, m.is_unearthed_arcana, (m.deleted_at IS NOT NULL)::bool AS deleted,
       s.slug AS source_slug,
       EXISTS (SELECT 1 FROM dnd.monster b
               WHERE b.version_key = m.version_key AND b.dnd_version_year = @base_edition::int AND b.deleted_at IS NULL)::bool
           AS base_has_version
FROM dnd.monster m
JOIN dnd.source s ON s.id = m.source_id
WHERE m.id = @id::uuid;

-- name: MonsterInitiativeBonuses :many
-- The catalog's bonus for each of these tokens that is a monster, for its combatant.
SELECT t.id AS token_id, m.initiative_bonus::int AS initiative_bonus
FROM dnd_vtt.scene_token t
JOIN dnd.monster m ON m.id = t.monster_id
WHERE t.id = ANY(@token_ids::uuid[]) AND t.campaign_id = @campaign_id::uuid AND m.initiative_bonus IS NOT NULL;
-- Summons from spells (internal/tabletop/summons.go).
-- name: SpellToSummon :one
-- A live catalog spell with its VTT block, for what it summons.
SELECT sp.id, sp.name, sp.slug, sp.level, sp.dnd_version_year, sp.vtt, s.slug AS source_slug
FROM dnd.spell sp
JOIN dnd.source s ON s.id = sp.source_id
WHERE sp.id = @id::uuid AND sp.deleted_at IS NULL;
-- name: SummonMonstersBySlug :many
-- The stat blocks a summon names (bare slugs, unique in an edition).
SELECT m.id, m.name, m.slug, m.size, m.creature_type, m.challenge_rating, m.is_srd, s.slug AS source_slug
FROM dnd.monster m
JOIN dnd.source s ON s.id = m.source_id
WHERE m.dnd_version_year = @year::int AND m.slug = ANY(@slugs::text[]) AND m.deleted_at IS NULL
ORDER BY m.name, m.id;
-- name: SummonMonstersByQuery :many
-- An edition's monsters a summon's query allows: any of its creature types (a compound type, "Celestial, Fey or
-- Fiend", counts as each) and subtypes (lowercase; none: any), a challenge rating at most cr_max, and a smallest
-- size at most size_max (1 Tiny to 6 Gargantuan). Lowest challenge rating first.
SELECT m.id, m.name, m.slug, m.size, m.creature_type, m.challenge_rating, m.is_srd, s.slug AS source_slug
FROM dnd.monster m
JOIN dnd.source s ON s.id = m.source_id
WHERE m.dnd_version_year = @year::int AND m.deleted_at IS NULL
  AND (cardinality(@creature_types::text[]) = 0
       OR regexp_split_to_array(lower(m.creature_type), ',\s*|\s+or\s+') && @creature_types::text[])
  AND (cardinality(@creature_subtypes::text[]) = 0
       OR (SELECT array_agg(lower(st)) FROM unnest(m.creature_subtypes) AS st) && @creature_subtypes::text[])
  AND (sqlc.narg(cr_max)::float8 IS NULL
       OR (CASE WHEN m.challenge_rating ~ '^[0-9]+$' THEN m.challenge_rating::float8
                WHEN m.challenge_rating ~ '^[0-9]+/[0-9]+$'
                    THEN split_part(m.challenge_rating, '/', 1)::float8
                         / NULLIF(split_part(m.challenge_rating, '/', 2)::float8, 0) END) <= sqlc.narg(cr_max)::float8)
  AND (sqlc.narg(size_max)::int IS NULL
       OR (SELECT min(array_position(ARRAY['tiny', 'small', 'medium', 'large', 'huge', 'gargantuan'], lower(sz)))
           FROM unnest(m.size) AS sz) <= sqlc.narg(size_max)::int)
ORDER BY (CASE WHEN m.challenge_rating ~ '^[0-9]+$' THEN m.challenge_rating::float8
               WHEN m.challenge_rating ~ '^[0-9]+/[0-9]+$'
                   THEN split_part(m.challenge_rating, '/', 1)::float8
                        / NULLIF(split_part(m.challenge_rating, '/', 2)::float8, 0) END) NULLS LAST, m.name, m.id
LIMIT 200;
