-- As 000009, for the start layouts.
CREATE INDEX CONCURRENTLY ix_dnd_vtt_scene_start_token_monster_id ON dnd_vtt.scene_start_token USING btree (monster_id) WHERE (monster_id IS NOT NULL);
