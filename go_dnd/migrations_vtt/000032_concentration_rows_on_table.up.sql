-- Alembic c5e8b3a1d7f2 gave each concentration with no active spell a row (concentration started by an effect): a
-- campaign's gets its part on the table here, cast without the map. Run after that revision.
INSERT INTO dnd_vtt.active_spell_table (active_spell_id, campaign_id, placement)
SELECT s.id, s.campaign_id, 'none'
FROM dnd.active_spell s
WHERE s.campaign_id IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM dnd_vtt.active_spell_table t WHERE t.active_spell_id = s.id);
