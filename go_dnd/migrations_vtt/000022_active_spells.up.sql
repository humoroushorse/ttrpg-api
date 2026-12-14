-- Casting from the sheet (docs/vtt/lld-dnd.md, "Casting from the sheet and active spells"): the slots a character has
-- used, and each spell it cast that's still going, with the areas it put on the map.
ALTER TABLE dnd_vtt.character_state
    -- used per spell level, 1 to 9 (index 1 is level 1); empty: none used. A long rest empties it
    ADD COLUMN slots_used smallint[] DEFAULT '{}'::smallint[] NOT NULL,
    -- a warlock's pact slots used; a short rest empties them
    ADD COLUMN pact_slots_used smallint DEFAULT 0 NOT NULL,
    ADD CONSTRAINT ck_character_state_slots CHECK (cardinality(slots_used) <= 9 AND pact_slots_used >= 0);

CREATE TABLE dnd_vtt.active_spell (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    -- the caster
    character_id uuid NOT NULL,
    -- the catalog spell; its name stays if the spell is deleted
    spell_id uuid,
    spell_name character varying NOT NULL,
    -- the level cast at; 0 for a cantrip
    level smallint NOT NULL,
    -- what it spent: a slot of that level, a pact slot, or nothing (a scroll, the DM's say-so, a cantrip)
    slot character varying NOT NULL,
    -- held up by the caster's concentration: it ends when that does
    concentration boolean DEFAULT false NOT NULL,
    -- placed: its area is on the map; waiting: cast from the sheet, its area still to place; none: cast without the map
    placement character varying NOT NULL,
    -- {amount, unit}, as an effect's
    duration jsonb,
    -- when: the scene, and in a fight its round and whose turn
    cast_scene_id uuid,
    cast_round integer,
    cast_combatant_id uuid,
    -- what's left of a duration counted in rounds, kept when a fight ends
    rounds_left integer,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_active_spell PRIMARY KEY (id),
    CONSTRAINT uq_active_spell_campaign_id_id UNIQUE (campaign_id, id),
    CONSTRAINT ck_active_spell_level CHECK (level BETWEEN 0 AND 9),
    CONSTRAINT ck_active_spell_slot CHECK (slot IN ('slot', 'pact', 'none')),
    CONSTRAINT ck_active_spell_placement CHECK (placement IN ('placed', 'waiting', 'none')),
    CONSTRAINT ck_active_spell_spell_name CHECK (char_length(spell_name) BETWEEN 1 AND 200),
    -- leaving the campaign ends a character's spells there
    CONSTRAINT fk_active_spell_character FOREIGN KEY (campaign_id, character_id) REFERENCES dnd.campaign_character(campaign_id, character_id) ON DELETE CASCADE,
    CONSTRAINT fk_active_spell_spell FOREIGN KEY (spell_id) REFERENCES dnd.spell(id) ON DELETE SET NULL,
    CONSTRAINT fk_active_spell_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_active_spell_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
CREATE INDEX ix_active_spell_campaign_id_character_id ON dnd_vtt.active_spell (campaign_id, character_id);

-- The areas a cast put on the map, which end with it. An active spell gone some other way (its caster left) leaves
-- them as plain spell areas.
ALTER TABLE dnd_vtt.scene_area
    ADD COLUMN active_spell_id uuid,
    ADD CONSTRAINT fk_scene_area_active_spell FOREIGN KEY (campaign_id, active_spell_id)
        REFERENCES dnd_vtt.active_spell(campaign_id, id) ON DELETE SET NULL (active_spell_id);
CREATE INDEX ix_scene_area_active_spell_id ON dnd_vtt.scene_area (active_spell_id) WHERE active_spell_id IS NOT NULL;
