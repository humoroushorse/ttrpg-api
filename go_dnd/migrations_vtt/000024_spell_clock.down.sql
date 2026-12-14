ALTER TABLE dnd_vtt.active_spell DROP CONSTRAINT IF EXISTS ck_active_spell_deadline;
ALTER TABLE dnd_vtt.active_spell DROP COLUMN IF EXISTS deadline;
