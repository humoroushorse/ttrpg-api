DROP TABLE IF EXISTS dnd_vtt.item_charge;
ALTER TABLE dnd_vtt.character_state DROP CONSTRAINT IF EXISTS ck_character_state_uses;
ALTER TABLE dnd_vtt.character_state DROP COLUMN IF EXISTS uses_used;
