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
