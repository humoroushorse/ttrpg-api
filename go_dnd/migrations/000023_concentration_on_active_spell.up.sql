-- Mirror of py_dnd's Alembic revision c5e8b3a1d7f2 (concentration on active_spell).
-- A caster's concentration is its one active_spell row with concentration, so character_state.concentrating_on goes.
-- Before the index: a caster with two concentration rows keeps the newer, and a concentration with no row (started
-- by an effect, not a cast) gets one. dnd_vtt's 000032 gives a campaign's new rows their part on the table.
DELETE FROM dnd.active_spell s
USING dnd.active_spell newer
WHERE s.concentration AND newer.concentration AND newer.character_id = s.character_id
    AND (newer.created_at, newer.id) > (s.created_at, s.id);
INSERT INTO dnd.active_spell (campaign_id, character_id, spell_name, level, slot, concentration)
SELECT cc.campaign_id, cs.character_id, left(cs.concentrating_on, 200), 0, 'none', true
FROM dnd.character_state cs
LEFT JOIN dnd.campaign_character cc ON cc.character_id = cs.character_id
WHERE cs.concentrating_on IS NOT NULL AND cs.concentrating_on <> ''
    AND NOT EXISTS (SELECT 1 FROM dnd.active_spell a WHERE a.character_id = cs.character_id AND a.concentration);
CREATE UNIQUE INDEX uq_dnd_active_spell_concentration ON dnd.active_spell USING btree (character_id) WHERE concentration;
ALTER TABLE dnd.character_state DROP COLUMN concentrating_on;
