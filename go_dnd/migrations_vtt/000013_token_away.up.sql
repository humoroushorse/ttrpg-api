-- Away tokens (docs/vtt/lld-dnd.md, "Away tokens"): a character's token (or a summon it controls) is away when
-- none of the players who play it, its owner and editors in the campaign, is on the token's scene: the active
-- one, or where the DM moved them. Assigned, not online, so it doesn't flicker.
--
-- The scenes a character's players are on, without repeats. Null when it never looks away: nobody in the
-- campaign plays it, or a DM does. Empty when its players are on no scene (none is up).
CREATE FUNCTION dnd_vtt.character_players_at(p_campaign_id uuid, p_character_id uuid) RETURNS uuid[]
    LANGUAGE sql STABLE AS $$
    WITH players AS (
        SELECT (m.role = 'dm' OR m.user_id = g.owner_id) AS dm, COALESCE(ms.scene_id, cs.active_scene_id) AS scene_id
        FROM dnd."character" c
        JOIN dnd.campaign g ON g.id = p_campaign_id
        JOIN dnd.campaign_member m ON m.campaign_id = p_campaign_id
             AND (m.user_id = c.owner_id
                  OR EXISTS (SELECT 1 FROM dnd.character_editor e WHERE e.character_id = c.id AND e.user_id = m.user_id))
        LEFT JOIN dnd_vtt.member_state ms ON ms.campaign_id = p_campaign_id AND ms.user_id = m.user_id
        LEFT JOIN dnd_vtt.campaign_state cs ON cs.campaign_id = p_campaign_id
        WHERE c.id = p_character_id
    )
    SELECT CASE WHEN count(*) = 0 OR bool_or(dm) THEN NULL
                ELSE COALESCE(array_agg(DISTINCT scene_id) FILTER (WHERE scene_id IS NOT NULL), '{}'::uuid[]) END
    FROM players
$$;
