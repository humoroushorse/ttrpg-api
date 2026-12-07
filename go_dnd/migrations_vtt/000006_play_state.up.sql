-- What's going on with characters and markers in play: hit points, armor class, effects (conditions,
-- spells, curses, anything the table tracks), exhaustion, death saves and concentration.
--
-- A character's is on the character in its campaign (character_state), so it's the same in every scene
-- it has a token in. Go-only (the table and, later, the sheet read it through go_dnd), so it lives here
-- rather than on dnd.character, which Alembic owns. A marker's is on its token: a marker is one thing in
-- one scene. Character tokens leave the token columns at their defaults.
--
-- A character's maximum hit points and armor class are the sheet's, computed from the build, which takes
-- several queries. hp_max and armor_class keep the last values read (when its HP changes, or its card is
-- opened), so a scene's HP bars and AC shields come from one join instead of a sheet per token. A
-- marker's are the DM's.
--
-- effects is a JSON list the API validates (internal/tabletop/effects.go): each has an id, a name, a
-- kind (condition, spell, custom), a polarity (good, bad, neutral), who may see it (all, owner, dms), and
-- optionally a duration, a key flag, and the character whose concentration holds it up.
CREATE TABLE dnd_vtt.character_state (
    campaign_id uuid NOT NULL,
    character_id uuid NOT NULL,
    -- null: at full hit points, whatever the maximum becomes (a level up keeps a rested character full)
    hp_current integer,
    -- the sheet's maximum and armor class when last read; null until then
    hp_max integer,
    armor_class integer,
    -- temporary hit points: lost first, and a new grant replaces them (they don't add up)
    hp_temp integer DEFAULT 0 NOT NULL,
    effects jsonb DEFAULT '[]'::jsonb NOT NULL,
    -- exhaustion level, 0 to 6
    exhaustion smallint DEFAULT 0 NOT NULL,
    -- at 0 hit points: three successes stabilize, three failures kill
    death_successes smallint DEFAULT 0 NOT NULL,
    death_failures smallint DEFAULT 0 NOT NULL,
    -- the spell it's concentrating on; effects it holds up name it as their source
    concentrating_on character varying,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_character_state PRIMARY KEY (campaign_id, character_id),
    CONSTRAINT ck_character_state_hp CHECK (hp_current >= 0 AND hp_max >= 1 AND hp_temp >= 0 AND armor_class >= 0),
    CONSTRAINT ck_character_state_exhaustion CHECK (exhaustion BETWEEN 0 AND 6),
    CONSTRAINT ck_character_state_death_saves CHECK (death_successes BETWEEN 0 AND 3 AND death_failures BETWEEN 0 AND 3),
    CONSTRAINT ck_character_state_effects CHECK (jsonb_typeof(effects) = 'array'),
    -- leaving the campaign ends its play state there
    CONSTRAINT fk_character_state_character FOREIGN KEY (campaign_id, character_id) REFERENCES dnd.campaign_character(campaign_id, character_id) ON DELETE CASCADE,
    CONSTRAINT fk_character_state_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_character_state_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
-- a caster dropping concentration finds what it held up (effects @> [{source_character_id, concentration}])
CREATE INDEX ix_dnd_vtt_character_state_effects ON dnd_vtt.character_state USING gin (effects jsonb_path_ops) WHERE (effects <> '[]'::jsonb);

-- A marker's play state, on its token (the same columns in its start layout, so a reset brings back the
-- goblin at full hit points). Constant defaults, so adding them doesn't rewrite the tables.
ALTER TABLE dnd_vtt.scene_token
    ADD COLUMN hp_current integer,
    ADD COLUMN hp_max integer,
    ADD COLUMN hp_temp integer DEFAULT 0 NOT NULL,
    ADD COLUMN armor_class integer,
    ADD COLUMN effects jsonb DEFAULT '[]'::jsonb NOT NULL;
ALTER TABLE dnd_vtt.scene_start_token
    ADD COLUMN hp_current integer,
    ADD COLUMN hp_max integer,
    ADD COLUMN hp_temp integer DEFAULT 0 NOT NULL,
    ADD COLUMN armor_class integer,
    ADD COLUMN effects jsonb DEFAULT '[]'::jsonb NOT NULL;
-- Only markers with effects are indexed, so a move (x, y) stays a HOT update and the index stays small.
-- Changing a marker's effects isn't HOT, which is rare next to moves.
CREATE INDEX ix_dnd_vtt_scene_token_effects ON dnd_vtt.scene_token USING gin (effects jsonb_path_ops) WHERE (effects <> '[]'::jsonb);
