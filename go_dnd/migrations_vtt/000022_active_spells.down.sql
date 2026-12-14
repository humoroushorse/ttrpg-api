ALTER TABLE dnd_vtt.scene_area DROP CONSTRAINT IF EXISTS fk_scene_area_active_spell;
DROP INDEX IF EXISTS dnd_vtt.ix_scene_area_active_spell_id;
ALTER TABLE dnd_vtt.scene_area DROP COLUMN IF EXISTS active_spell_id;
DROP TABLE IF EXISTS dnd_vtt.active_spell;
ALTER TABLE dnd_vtt.character_state DROP CONSTRAINT IF EXISTS ck_character_state_slots;
ALTER TABLE dnd_vtt.character_state DROP COLUMN IF EXISTS pact_slots_used;
ALTER TABLE dnd_vtt.character_state DROP COLUMN IF EXISTS slots_used;
