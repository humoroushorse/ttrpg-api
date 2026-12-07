-- IF EXISTS: a database with this migration's first draft (character_state alone) rolls back with it too
DROP INDEX IF EXISTS dnd_vtt.ix_dnd_vtt_scene_token_effects;
ALTER TABLE dnd_vtt.scene_start_token DROP COLUMN IF EXISTS effects, DROP COLUMN IF EXISTS armor_class, DROP COLUMN IF EXISTS hp_temp, DROP COLUMN IF EXISTS hp_max, DROP COLUMN IF EXISTS hp_current;
ALTER TABLE dnd_vtt.scene_token DROP COLUMN IF EXISTS effects, DROP COLUMN IF EXISTS armor_class, DROP COLUMN IF EXISTS hp_temp, DROP COLUMN IF EXISTS hp_max, DROP COLUMN IF EXISTS hp_current;
DROP TABLE IF EXISTS dnd_vtt.character_state;
