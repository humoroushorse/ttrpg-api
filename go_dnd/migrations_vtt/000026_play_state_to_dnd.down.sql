-- Back to dnd_vtt, as 000025 left it; then py_dnd's Alembic downgrade can drop the dnd tables.

CREATE TABLE dnd_vtt.character_state (
    campaign_id uuid NOT NULL,
    character_id uuid NOT NULL,
    hp_current integer,
    hp_max integer,
    armor_class integer,
    hp_temp integer DEFAULT 0 NOT NULL,
    effects jsonb DEFAULT '[]'::jsonb NOT NULL,
    exhaustion smallint DEFAULT 0 NOT NULL,
    death_successes smallint DEFAULT 0 NOT NULL,
    death_failures smallint DEFAULT 0 NOT NULL,
    concentrating_on character varying,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    slots_used smallint[] DEFAULT '{}'::smallint[] NOT NULL,
    pact_slots_used smallint DEFAULT 0 NOT NULL,
    uses_used jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT pk_character_state PRIMARY KEY (campaign_id, character_id),
    CONSTRAINT ck_character_state_death_saves CHECK (death_successes BETWEEN 0 AND 3 AND death_failures BETWEEN 0 AND 3),
    CONSTRAINT ck_character_state_effects CHECK (jsonb_typeof(effects) = 'array'),
    CONSTRAINT ck_character_state_exhaustion CHECK (exhaustion BETWEEN 0 AND 6),
    CONSTRAINT ck_character_state_hp CHECK (hp_current >= 0 AND hp_max >= 1 AND hp_temp >= 0 AND armor_class >= 0),
    CONSTRAINT ck_character_state_slots CHECK (cardinality(slots_used) <= 9 AND pact_slots_used >= 0),
    CONSTRAINT ck_character_state_uses CHECK (jsonb_typeof(uses_used) = 'object'),
    CONSTRAINT fk_character_state_character FOREIGN KEY (campaign_id, character_id)
        REFERENCES dnd.campaign_character(campaign_id, character_id) ON DELETE CASCADE,
    CONSTRAINT fk_character_state_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_character_state_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
CREATE INDEX ix_dnd_vtt_character_state_effects ON dnd_vtt.character_state USING gin (effects jsonb_path_ops)
    WHERE effects <> '[]'::jsonb;

INSERT INTO dnd_vtt.character_state (campaign_id, character_id, hp_current, hp_max, armor_class, hp_temp, effects,
                                     exhaustion, death_successes, death_failures, concentrating_on, created_at,
                                     created_by, updated_at, updated_by, slots_used, pact_slots_used, uses_used)
SELECT campaign_id, character_id, hp_current, hp_max, armor_class, hp_temp, effects, exhaustion, death_successes,
       death_failures, concentrating_on, created_at, created_by, updated_at, updated_by, slots_used, pact_slots_used,
       uses_used
FROM dnd.campaign_character_state;

CREATE TABLE dnd_vtt.active_spell (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    character_id uuid NOT NULL,
    spell_id uuid,
    spell_name character varying NOT NULL,
    level smallint NOT NULL,
    slot character varying NOT NULL,
    concentration boolean DEFAULT false NOT NULL,
    placement character varying NOT NULL,
    duration jsonb,
    cast_scene_id uuid,
    cast_round integer,
    cast_combatant_id uuid,
    rounds_left integer,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    deadline jsonb,
    CONSTRAINT pk_active_spell PRIMARY KEY (id),
    CONSTRAINT uq_active_spell_campaign_id_id UNIQUE (campaign_id, id),
    CONSTRAINT ck_active_spell_level CHECK (level BETWEEN 0 AND 9),
    CONSTRAINT ck_active_spell_slot CHECK (slot IN ('slot', 'pact', 'none')),
    CONSTRAINT ck_active_spell_placement CHECK (placement IN ('placed', 'waiting', 'none')),
    CONSTRAINT ck_active_spell_spell_name CHECK (char_length(spell_name) BETWEEN 1 AND 200),
    CONSTRAINT ck_active_spell_deadline CHECK (jsonb_typeof(deadline) = 'object'),
    CONSTRAINT fk_active_spell_character FOREIGN KEY (campaign_id, character_id)
        REFERENCES dnd.campaign_character(campaign_id, character_id) ON DELETE CASCADE,
    CONSTRAINT fk_active_spell_spell FOREIGN KEY (spell_id) REFERENCES dnd.spell(id) ON DELETE SET NULL,
    CONSTRAINT fk_active_spell_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_active_spell_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
CREATE INDEX ix_active_spell_campaign_id_character_id ON dnd_vtt.active_spell (campaign_id, character_id);

INSERT INTO dnd_vtt.active_spell (id, campaign_id, character_id, spell_id, spell_name, level, slot, concentration,
                                  placement, duration, cast_scene_id, cast_round, cast_combatant_id, rounds_left,
                                  created_at, created_by, updated_at, updated_by, deadline)
SELECT s.id, s.campaign_id, s.character_id, s.spell_id, s.spell_name, s.level, s.slot, s.concentration,
       COALESCE(t.placement, 'none'), s.duration, t.cast_scene_id, t.cast_round, t.cast_combatant_id, s.rounds_left,
       s.created_at, s.created_by, s.updated_at, s.updated_by, t.deadline
FROM dnd.active_spell s
LEFT JOIN dnd_vtt.active_spell_table t ON t.active_spell_id = s.id;

ALTER TABLE dnd_vtt.scene_area DROP CONSTRAINT fk_scene_area_active_spell;
ALTER TABLE dnd_vtt.scene_area
    ADD CONSTRAINT fk_scene_area_active_spell FOREIGN KEY (campaign_id, active_spell_id)
        REFERENCES dnd_vtt.active_spell(campaign_id, id) ON DELETE SET NULL (active_spell_id);

CREATE TABLE dnd_vtt.item_charge (
    character_item_id uuid NOT NULL,
    used smallint DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_item_charge PRIMARY KEY (character_item_id),
    CONSTRAINT ck_item_charge_used CHECK (used BETWEEN 0 AND 100),
    CONSTRAINT fk_item_charge_character_item FOREIGN KEY (character_item_id) REFERENCES dnd.character_item(id) ON DELETE CASCADE,
    CONSTRAINT fk_item_charge_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_item_charge_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
INSERT INTO dnd_vtt.item_charge (character_item_id, used)
SELECT id, charges_used FROM dnd.character_item WHERE charges_used > 0;

DROP VIEW dnd_vtt.active_spell_view;
DROP TABLE dnd_vtt.active_spell_table;
DELETE FROM dnd.active_spell;
DELETE FROM dnd.campaign_character_state;
UPDATE dnd.character_item SET charges_used = 0 WHERE charges_used > 0;
