-- Areas (docs/vtt/lld-dnd.md, "Areas"): a named set of cells on a scene, not necessarily touching. cells holds runs
-- per row, [[y, x_from, x_to]], both ends included, sorted and merged: a Difficult terrain over a whole 100 × 100 map
-- is 100 runs, not 10,000 cells. cell_count keeps the total the API allows (at most 10,000).
CREATE TABLE dnd_vtt.scene_area (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    scene_id uuid NOT NULL,
    -- arrival (one a scene) and spell areas come in later slices; the check allows them already
    kind character varying NOT NULL,
    name character varying NOT NULL,
    -- the hover text; null: the kind's own
    description character varying,
    -- off: only the DMs see it, faded, and it does nothing
    active boolean DEFAULT true NOT NULL,
    shown boolean DEFAULT true NOT NULL,
    -- the measure tool counts double movement over it
    difficult boolean DEFAULT false NOT NULL,
    cells jsonb NOT NULL,
    cell_count integer NOT NULL,
    -- a spell area's
    caster_character_id uuid,
    spell_name character varying,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_scene_area PRIMARY KEY (id),
    CONSTRAINT ck_scene_area_kind CHECK (kind IN ('arrival', 'difficult_terrain', 'trap', 'spell', 'other')),
    CONSTRAINT ck_scene_area_name CHECK (char_length(name) BETWEEN 1 AND 200),
    CONSTRAINT ck_scene_area_description CHECK (char_length(description) <= 1000),
    CONSTRAINT ck_scene_area_cells CHECK (jsonb_typeof(cells) = 'array'),
    CONSTRAINT ck_scene_area_cell_count CHECK (cell_count BETWEEN 1 AND 10000),
    -- trashing the scene keeps them; purging it takes them
    CONSTRAINT fk_scene_area_scene FOREIGN KEY (campaign_id, scene_id) REFERENCES dnd_vtt.scene(campaign_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_scene_area_caster FOREIGN KEY (caster_character_id) REFERENCES dnd."character"(id) ON DELETE SET NULL,
    CONSTRAINT fk_scene_area_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_scene_area_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
-- a scene's areas, read with its tokens
CREATE INDEX ix_dnd_vtt_scene_area_scene_id ON dnd_vtt.scene_area USING btree (scene_id);
-- the caster's foreign key
CREATE INDEX ix_dnd_vtt_scene_area_caster_character_id ON dnd_vtt.scene_area USING btree (caster_character_id)
    WHERE (caster_character_id IS NOT NULL);
