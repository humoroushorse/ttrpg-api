-- Mirror of py_dnd Alembic revision d858510cb834 (group inventory and play state). Never applied to the shared
-- database: Alembic owns it. See README.md here.
--
-- The party's stash and its coins, the campaign's change log, an item's charges and the DMs' flags, and the game in
-- progress (each character's state in play, the spells it has going). go_dnd's vtt migration 000026 copies the rows
-- that were in dnd_vtt.

-- the party's stash's coins: {cp, sp, ep, gp, pp}, no history
ALTER TABLE dnd.campaign ADD COLUMN currency jsonb DEFAULT '{}'::jsonb NOT NULL;

ALTER TABLE dnd.character_item
    -- how many it has is read from its text ("has 7 charges"); these stay with it wherever it goes
    ADD COLUMN charges_used smallint DEFAULT '0'::smallint NOT NULL,
    -- a DM's: bound to this character, so it can't be given, put in the stash or dropped
    ADD COLUMN pinned boolean DEFAULT false NOT NULL,
    -- a DM's: listed under Quest items for the whole party; holder_hidden keeps who has it from players
    ADD COLUMN quest boolean DEFAULT false NOT NULL,
    ADD COLUMN holder_hidden boolean DEFAULT false NOT NULL;
ALTER TABLE dnd.character_item ADD CONSTRAINT ck_character_item_charges_used CHECK (charges_used BETWEEN 0 AND 100);

CREATE TABLE dnd.campaign_item (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    item_id uuid,
    custom_name character varying,
    custom_description character varying,
    quantity integer DEFAULT 1 NOT NULL,
    note character varying,
    charges_used smallint DEFAULT '0'::smallint NOT NULL,
    quest boolean DEFAULT false NOT NULL,
    holder_hidden boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT ck_campaign_item_item_or_custom CHECK (item_id IS NOT NULL OR custom_name IS NOT NULL),
    CONSTRAINT ck_campaign_item_quantity CHECK (quantity >= 1),
    CONSTRAINT ck_campaign_item_charges_used CHECK (charges_used BETWEEN 0 AND 100),
    CONSTRAINT fk_campaign_item_campaign_id_campaign FOREIGN KEY (campaign_id) REFERENCES dnd.campaign(id) ON DELETE CASCADE,
    CONSTRAINT fk_campaign_item_item_id_item FOREIGN KEY (item_id) REFERENCES dnd.item(id),
    CONSTRAINT fk_campaign_item_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_campaign_item_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT pk_campaign_item PRIMARY KEY (id)
);
CREATE INDEX ix_dnd_campaign_item_campaign_id ON dnd.campaign_item (campaign_id);
CREATE INDEX ix_dnd_campaign_item_updated_at ON dnd.campaign_item (updated_at);

-- append-only: created_* but no updated_*
CREATE TABLE dnd.campaign_change (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    action character varying NOT NULL,
    entity character varying,
    entity_id uuid,
    before jsonb,
    after jsonb,
    note character varying,
    op_id uuid,
    CONSTRAINT fk_campaign_change_campaign_id_campaign FOREIGN KEY (campaign_id) REFERENCES dnd.campaign(id) ON DELETE CASCADE,
    CONSTRAINT fk_campaign_change_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT pk_campaign_change PRIMARY KEY (id),
    CONSTRAINT uq_campaign_change_op_id UNIQUE (op_id)
);
CREATE INDEX ix_dnd_campaign_change_campaign_id_created_at ON dnd.campaign_change (campaign_id, created_at);

CREATE TABLE dnd.campaign_character_state (
    campaign_id uuid NOT NULL,
    character_id uuid NOT NULL,
    hp_current integer,
    hp_max integer,
    hp_temp integer DEFAULT 0 NOT NULL,
    armor_class integer,
    effects jsonb DEFAULT '[]'::jsonb NOT NULL,
    exhaustion smallint DEFAULT '0'::smallint NOT NULL,
    death_successes smallint DEFAULT '0'::smallint NOT NULL,
    death_failures smallint DEFAULT '0'::smallint NOT NULL,
    concentrating_on character varying,
    slots_used smallint[] DEFAULT '{}'::smallint[] NOT NULL,
    pact_slots_used smallint DEFAULT '0'::smallint NOT NULL,
    uses_used jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT ck_campaign_character_state_hp CHECK (hp_current >= 0 AND hp_max >= 1 AND hp_temp >= 0 AND armor_class >= 0),
    CONSTRAINT ck_campaign_character_state_effects CHECK (jsonb_typeof(effects) = 'array'),
    CONSTRAINT ck_campaign_character_state_exhaustion CHECK (exhaustion BETWEEN 0 AND 6),
    CONSTRAINT ck_campaign_character_state_death_saves CHECK (death_successes BETWEEN 0 AND 3 AND death_failures BETWEEN 0 AND 3),
    CONSTRAINT ck_campaign_character_state_slots CHECK (cardinality(slots_used) <= 9 AND pact_slots_used >= 0),
    CONSTRAINT ck_campaign_character_state_uses CHECK (jsonb_typeof(uses_used) = 'object'),
    CONSTRAINT fk_campaign_character_state_campaign_id_campaign_character FOREIGN KEY (campaign_id, character_id)
        REFERENCES dnd.campaign_character(campaign_id, character_id) ON DELETE CASCADE,
    CONSTRAINT fk_campaign_character_state_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_campaign_character_state_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT pk_campaign_character_state PRIMARY KEY (campaign_id, character_id)
);
-- what a caster's concentration holds up, what a turn ends (effects @> ...)
CREATE INDEX ix_dnd_campaign_character_state_effects ON dnd.campaign_character_state USING gin (effects jsonb_path_ops)
    WHERE effects <> '[]'::jsonb;
CREATE INDEX ix_dnd_campaign_character_state_updated_at ON dnd.campaign_character_state (updated_at);

-- where its area goes and its clock in a fight are the table's (dnd_vtt.active_spell_table)
CREATE TABLE dnd.active_spell (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    character_id uuid NOT NULL,
    spell_id uuid,
    spell_name character varying NOT NULL,
    level smallint NOT NULL,
    slot character varying NOT NULL,
    concentration boolean DEFAULT false NOT NULL,
    duration jsonb,
    rounds_left integer,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT ck_active_spell_level CHECK (level BETWEEN 0 AND 9),
    CONSTRAINT ck_active_spell_slot CHECK (slot IN ('slot', 'pact', 'none')),
    CONSTRAINT ck_active_spell_spell_name CHECK (char_length(spell_name) BETWEEN 1 AND 200),
    CONSTRAINT fk_active_spell_campaign_id_campaign_character FOREIGN KEY (campaign_id, character_id)
        REFERENCES dnd.campaign_character(campaign_id, character_id) ON DELETE CASCADE,
    CONSTRAINT fk_active_spell_spell_id_spell FOREIGN KEY (spell_id) REFERENCES dnd.spell(id) ON DELETE SET NULL,
    CONSTRAINT fk_active_spell_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_active_spell_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT pk_active_spell PRIMARY KEY (id),
    CONSTRAINT uq_active_spell_campaign_id_id UNIQUE (campaign_id, id)
);
CREATE INDEX ix_dnd_active_spell_campaign_id_character_id ON dnd.active_spell (campaign_id, character_id);
CREATE INDEX ix_dnd_active_spell_updated_at ON dnd.active_spell (updated_at);
