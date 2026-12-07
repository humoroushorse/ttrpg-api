-- One statement, so golang-migrate runs it outside a transaction, as CONCURRENTLY needs. A failed build leaves an
-- invalid index: drop it and run this again. Partial: only monster tokens, for the foreign key's deletes.
CREATE INDEX CONCURRENTLY ix_dnd_vtt_scene_token_monster_id ON dnd_vtt.scene_token USING btree (monster_id) WHERE (monster_id IS NOT NULL);
