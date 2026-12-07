-- A monster on the map is a marker linked to its catalog stat block (docs/vtt/lld-dnd.md, "Monster instances").
-- Its numbers are copied onto the token when it's placed. The catalog's bulk load upserts on (source, slug), so
-- ids survive a reload; only a hard delete unlinks a token. This depends on dnd.monster (Alembic 7d2f4c9a1e83):
-- roll this back before downgrading that.
--
-- NOT VALID skips scanning the existing rows under the ALTER's exclusive lock: the column is new, so every one of
-- them is null and passes. New and changed rows are checked as usual. The indexes are 000009 and 000010, built
-- concurrently.
ALTER TABLE dnd_vtt.scene_token
    ADD COLUMN monster_id uuid,
    ADD CONSTRAINT ck_scene_token_monster CHECK (monster_id IS NULL OR kind = 'marker') NOT VALID,
    ADD CONSTRAINT fk_scene_token_monster FOREIGN KEY (monster_id) REFERENCES dnd.monster(id) ON DELETE SET NULL NOT VALID;
ALTER TABLE dnd_vtt.scene_start_token
    ADD COLUMN monster_id uuid,
    ADD CONSTRAINT ck_scene_start_token_monster CHECK (monster_id IS NULL OR kind = 'marker') NOT VALID,
    ADD CONSTRAINT fk_scene_start_token_monster FOREIGN KEY (monster_id) REFERENCES dnd.monster(id) ON DELETE SET NULL NOT VALID;
