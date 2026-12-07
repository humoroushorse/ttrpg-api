-- Who sees a token besides the DMs (docs/vtt/lld-dnd.md, "Who sees a token"): everyone, or only whoever plays it
-- (its character's owner and editors, a summon's controller). The DM layer stays as it was, and never hides a token
-- from whoever plays it. A constant default, so adding the column doesn't rewrite the tables; NOT VALID, as every
-- existing row has the default.
ALTER TABLE dnd_vtt.scene_token
    ADD COLUMN seen_by character varying DEFAULT 'everyone' NOT NULL,
    ADD CONSTRAINT ck_scene_token_seen_by CHECK (seen_by IN ('everyone', 'players_of_it')) NOT VALID;
ALTER TABLE dnd_vtt.scene_start_token
    ADD COLUMN seen_by character varying DEFAULT 'everyone' NOT NULL,
    ADD CONSTRAINT ck_scene_start_token_seen_by CHECK (seen_by IN ('everyone', 'players_of_it')) NOT VALID;
