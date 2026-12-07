-- A scene's start layout: where its tokens were when the DM saved it, so a reset can put the scene back
-- (the goblin that died returns, tokens placed since go, every token goes back to its spot). A snapshot
-- of rows, not start columns on scene_token, because a reset has to bring back tokens that were removed.
-- DMs only: players are never sent it.
--
-- The foreign key on start_saved_by checks every scene row when it's added (all null, so it only reads
-- them), under the lock ADD COLUMN takes. Fine while scene is small; on a big table, add it NOT VALID
-- here and VALIDATE it in a migration of its own.
ALTER TABLE dnd_vtt.scene
    -- when its start layout was last saved, and by whom; null: it has none, so it can't be reset
    ADD COLUMN start_saved_at timestamp with time zone,
    ADD COLUMN start_saved_by uuid,
    ADD CONSTRAINT fk_scene_start_saved_by_user FOREIGN KEY (start_saved_by) REFERENCES dnd."user"(id) ON DELETE SET NULL;
-- One row per token in a scene's start layout: the token as it was, under its own id, so a reset brings
-- back the same token that open tabs and the log know. Saving replaces the scene's rows. The columns are
-- scene_token's, so a column scene_token gains (rotation, elevation, a hex position) is added here too.
CREATE TABLE dnd_vtt.scene_start_token (
    campaign_id uuid NOT NULL,
    scene_id uuid NOT NULL,
    -- the token's id; a reset puts it back under this id
    token_id uuid NOT NULL,
    kind character varying NOT NULL,
    character_id uuid,
    controller_character_id uuid,
    name character varying,
    player_name character varying,
    number integer,
    disposition character varying NOT NULL,
    player_disposition character varying,
    image_url character varying,
    -- top-left corner, in cells; a reset keeps it on the scene if the scene has shrunk since
    x double precision NOT NULL,
    y double precision NOT NULL,
    size_cells double precision NOT NULL,
    layer character varying NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_scene_start_token PRIMARY KEY (scene_id, token_id),
    CONSTRAINT ck_scene_start_token_kind CHECK (kind IN ('character', 'marker')),
    CONSTRAINT ck_scene_start_token_character CHECK ((kind = 'character') = (character_id IS NOT NULL)),
    CONSTRAINT ck_scene_start_token_controller CHECK (controller_character_id IS NULL OR kind <> 'character'),
    CONSTRAINT ck_scene_start_token_name CHECK (kind = 'character' OR name IS NOT NULL),
    CONSTRAINT ck_scene_start_token_number CHECK (number > 0),
    CONSTRAINT ck_scene_start_token_disposition CHECK (disposition IN ('party', 'friendly', 'neutral', 'hostile')),
    CONSTRAINT ck_scene_start_token_player_disposition CHECK (player_disposition IN ('party', 'friendly', 'neutral', 'hostile')),
    CONSTRAINT ck_scene_start_token_size CHECK (size_cells > 0),
    CONSTRAINT ck_scene_start_token_layer CHECK (layer IN ('tokens', 'dm')),
    -- the scene's purge takes its start layout
    CONSTRAINT fk_scene_start_token_scene FOREIGN KEY (campaign_id, scene_id) REFERENCES dnd_vtt.scene(campaign_id, id) ON DELETE CASCADE,
    -- a character leaving the campaign leaves the start layouts too, as it leaves the scenes
    CONSTRAINT fk_scene_start_token_character FOREIGN KEY (campaign_id, character_id) REFERENCES dnd.campaign_character(campaign_id, character_id) ON DELETE CASCADE,
    CONSTRAINT fk_scene_start_token_controller_character FOREIGN KEY (campaign_id, controller_character_id) REFERENCES dnd.campaign_character(campaign_id, character_id) ON DELETE SET NULL (controller_character_id),
    CONSTRAINT fk_scene_start_token_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_scene_start_token_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
-- for the foreign keys to campaign_character (a character leaving the campaign)
CREATE INDEX ix_dnd_vtt_scene_start_token_campaign_id_character_id ON dnd_vtt.scene_start_token USING btree (campaign_id, character_id) WHERE (character_id IS NOT NULL);
CREATE INDEX ix_dnd_vtt_scene_start_token_campaign_id_controller ON dnd_vtt.scene_start_token USING btree (campaign_id, controller_character_id) WHERE (controller_character_id IS NOT NULL);
