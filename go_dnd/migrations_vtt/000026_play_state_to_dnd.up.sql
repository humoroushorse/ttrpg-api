-- The game in progress moves to schema dnd (docs/vtt/lld-dnd.md, "Group inventory"): py_dnd's Alembic revision
-- d858510cb834 made dnd.campaign_character_state, dnd.active_spell and dnd.character_item.charges_used, and this
-- copies the rows into them. What's the table's own stays here: where a cast's area goes and its clock in a fight
-- (active_spell_table). dnd_vtt holds only the table's state.

-- A database built later has the state as dnd.character_state already (Alembic c7d2f9a4b1e8, mirror 000018), keyed
-- by the character; the copy goes to whichever there is.
DO $$
BEGIN
    IF (to_regclass('dnd.campaign_character_state') IS NULL AND to_regclass('dnd.character_state') IS NULL)
        OR to_regclass('dnd.active_spell') IS NULL
        OR NOT EXISTS (SELECT 1 FROM information_schema.columns
                       WHERE table_schema = 'dnd' AND table_name = 'character_item' AND column_name = 'charges_used') THEN
        RAISE EXCEPTION 'run py_dnd''s Alembic revision d858510cb834 first (make alembic-upgrade)';
    END IF;
    IF to_regclass('dnd.campaign_character_state') IS NOT NULL THEN
        INSERT INTO dnd.campaign_character_state (campaign_id, character_id, hp_current, hp_max, hp_temp, armor_class,
                                                  effects, exhaustion, death_successes, death_failures,
                                                  concentrating_on, slots_used, pact_slots_used, uses_used, created_at,
                                                  created_by, updated_at, updated_by)
        SELECT campaign_id, character_id, hp_current, hp_max, hp_temp, armor_class, effects, exhaustion,
               death_successes, death_failures, concentrating_on, slots_used, pact_slots_used, uses_used, created_at,
               created_by, updated_at, updated_by
        FROM dnd_vtt.character_state;
    ELSE
        -- concentrating_on left out: gone since Alembic c5e8b3a1d7f2 (mirror 000023), and a database built that
        -- late has nothing here to copy
        EXECUTE 'INSERT INTO dnd.character_state (character_id, hp_current, hp_max, hp_temp, armor_class, effects,
                                                 exhaustion, death_successes, death_failures,
                                                 slots_used, pact_slots_used, uses_used, created_at, created_by,
                                                 updated_at, updated_by)
                 SELECT character_id, hp_current, hp_max, hp_temp, armor_class, effects, exhaustion, death_successes,
                        death_failures, slots_used, pact_slots_used, uses_used, created_at,
                        created_by, updated_at, updated_by
                 FROM dnd_vtt.character_state';
    END IF;
END $$;

INSERT INTO dnd.active_spell (id, campaign_id, character_id, spell_id, spell_name, level, slot, concentration, duration,
                              rounds_left, created_at, created_by, updated_at, updated_by)
SELECT id, campaign_id, character_id, spell_id, spell_name, level, slot, concentration, duration, rounds_left,
       created_at, created_by, updated_at, updated_by
FROM dnd_vtt.active_spell;

-- an active spell's part on the table: one row each
CREATE TABLE dnd_vtt.active_spell_table (
    active_spell_id uuid NOT NULL,
    campaign_id uuid NOT NULL,
    -- placed: its area is on the map; waiting: cast from the sheet, its area still to place; none: cast without the map
    placement character varying NOT NULL,
    -- when: the scene, and in a fight its round and whose turn
    cast_scene_id uuid,
    cast_round integer,
    cast_combatant_id uuid,
    -- the fight's deadline it counts down to, as an effect's ({encounter_id, round, combatant_id, at})
    deadline jsonb,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_active_spell_table PRIMARY KEY (active_spell_id),
    CONSTRAINT ck_active_spell_table_placement CHECK (placement IN ('placed', 'waiting', 'none')),
    CONSTRAINT ck_active_spell_table_deadline CHECK (jsonb_typeof(deadline) = 'object'),
    CONSTRAINT fk_active_spell_table_active_spell FOREIGN KEY (campaign_id, active_spell_id)
        REFERENCES dnd.active_spell(campaign_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_active_spell_table_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_active_spell_table_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);

INSERT INTO dnd_vtt.active_spell_table (active_spell_id, campaign_id, placement, cast_scene_id, cast_round,
                                        cast_combatant_id, deadline, created_at, created_by, updated_at, updated_by)
SELECT id, campaign_id, placement, cast_scene_id, cast_round, cast_combatant_id, deadline, created_at, created_by,
       updated_at, updated_by
FROM dnd_vtt.active_spell;

-- an active spell as the table reads it: the game's part and its own, the columns in their old order
CREATE VIEW dnd_vtt.active_spell_view AS
SELECT s.id, s.campaign_id, s.character_id, s.spell_id, s.spell_name, s.level, s.slot, s.concentration, t.placement,
       s.duration, t.cast_scene_id, t.cast_round, t.cast_combatant_id, s.rounds_left, s.created_at, s.created_by,
       s.updated_at, s.updated_by, t.deadline
FROM dnd.active_spell s
JOIN dnd_vtt.active_spell_table t ON t.active_spell_id = s.id;

-- a cast's areas end with it
ALTER TABLE dnd_vtt.scene_area DROP CONSTRAINT fk_scene_area_active_spell;
ALTER TABLE dnd_vtt.scene_area
    ADD CONSTRAINT fk_scene_area_active_spell FOREIGN KEY (campaign_id, active_spell_id)
        REFERENCES dnd.active_spell(campaign_id, id) ON DELETE SET NULL (active_spell_id);

UPDATE dnd.character_item ci SET charges_used = ic.used
FROM dnd_vtt.item_charge ic
WHERE ic.character_item_id = ci.id;

DROP TABLE dnd_vtt.item_charge;
DROP TABLE dnd_vtt.active_spell;
DROP TABLE dnd_vtt.character_state;
