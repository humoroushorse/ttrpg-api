DROP TABLE IF EXISTS dnd_vtt.dice_roll;
ALTER TABLE dnd_vtt.scene_measure DROP CONSTRAINT IF EXISTS ck_scene_measure_audience;
ALTER TABLE dnd_vtt.scene_measure DROP COLUMN IF EXISTS audience;
DELETE FROM dnd_vtt.event WHERE audience IN ('self', 'self_dms');
ALTER TABLE dnd_vtt.event DROP CONSTRAINT ck_event_audience;
ALTER TABLE dnd_vtt.event ADD CONSTRAINT ck_event_audience CHECK (audience IN ('all', 'dms'));
