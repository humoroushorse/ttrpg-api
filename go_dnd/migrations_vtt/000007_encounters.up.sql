-- Encounters (docs/vtt/lld-dnd.md, "Encounters"). An ended encounter is deleted: the log keeps its
-- history. The columns that change every turn (round, the turn, reaction_used, sort) aren't indexed, so
-- those updates stay HOT. At the design's peak: about 10k encounters, 100k combatants and 480k
-- combatant_known rows, about 150 MB with indexes.

-- One a scene, so a split party can fight on two at once. turn_sort keeps the turn's place when its
-- combatant leaves (turn_combatant_id goes null).
CREATE TABLE dnd_vtt.encounter (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    scene_id uuid NOT NULL,
    -- 0 while initiative is rolled
    round integer DEFAULT 0 NOT NULL,
    turn_combatant_id uuid,
    turn_sort integer,
    -- the event that started this turn: turn commands send it as from, so two clicks can't skip a turn,
    -- and turn.previous reads it with one lookup
    turn_seq bigint,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_encounter PRIMARY KEY (id),
    CONSTRAINT uq_encounter_scene_id UNIQUE (scene_id),
    CONSTRAINT ck_encounter_round CHECK (round >= 0),
    CONSTRAINT ck_encounter_turn CHECK ((round = 0 AND turn_combatant_id IS NULL AND turn_sort IS NULL)
                                        OR (round > 0 AND turn_sort IS NOT NULL)),
    CONSTRAINT ck_encounter_turn_seq CHECK (turn_seq > 0),
    -- trashing or resetting a scene ends its fight first, through the API
    CONSTRAINT fk_encounter_scene FOREIGN KEY (campaign_id, scene_id) REFERENCES dnd_vtt.scene(campaign_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_encounter_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_encounter_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
) WITH (fillfactor = 70);

-- A token, not a character: a character with tokens on two scenes fights through the one there.
--
-- sort has no unique index, so its updates stay HOT; the API keeps it distinct and renumbers the few rows a
-- change moves, and readers break a tie by id.
CREATE TABLE dnd_vtt.combatant (
    id uuid DEFAULT uuidv7() NOT NULL,
    encounter_id uuid NOT NULL,
    token_id uuid NOT NULL,
    -- null until rolled; a DM may set it outright
    initiative integer,
    initiative_bonus integer DEFAULT 0 NOT NULL,
    -- the d20; null when a DM set the total
    roll integer,
    sort integer NOT NULL,
    reaction_used boolean DEFAULT false NOT NULL,
    -- while on the DM layer: what players last saw, so a player who knew it keeps it, unchanged, across
    -- reloads
    hidden_snapshot jsonb,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_combatant PRIMARY KEY (id),
    CONSTRAINT uq_combatant_token_id UNIQUE (token_id),
    -- the target of the encounter's turn foreign key
    CONSTRAINT uq_combatant_encounter_id_id UNIQUE (encounter_id, id),
    CONSTRAINT ck_combatant_initiative CHECK (initiative BETWEEN -100 AND 100),
    CONSTRAINT ck_combatant_initiative_bonus CHECK (initiative_bonus BETWEEN -50 AND 50),
    CONSTRAINT ck_combatant_roll CHECK (roll BETWEEN 1 AND 20),
    CONSTRAINT ck_combatant_sort CHECK (sort >= 0),
    CONSTRAINT ck_combatant_hidden_snapshot CHECK (jsonb_typeof(hidden_snapshot) = 'object'),
    CONSTRAINT fk_combatant_encounter FOREIGN KEY (encounter_id) REFERENCES dnd_vtt.encounter(id) ON DELETE CASCADE,
    CONSTRAINT fk_combatant_token FOREIGN KEY (token_id) REFERENCES dnd_vtt.scene_token(id) ON DELETE CASCADE,
    CONSTRAINT fk_combatant_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_combatant_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
) WITH (fillfactor = 80);

-- Added after combatant, which points back at encounter.
ALTER TABLE dnd_vtt.encounter
    ADD CONSTRAINT fk_encounter_turn_combatant FOREIGN KEY (id, turn_combatant_id)
        REFERENCES dnd_vtt.combatant(encounter_id, id) ON DELETE SET NULL (turn_combatant_id);

-- Which players have seen which combatants. Rows, not a replay of the log: a state load answers
-- "what does this player know" in one indexed read. Never updated: written ON CONFLICT DO NOTHING when a
-- combatant is visible to players on its scene.
CREATE TABLE dnd_vtt.combatant_known (
    combatant_id uuid NOT NULL,
    campaign_id uuid NOT NULL,
    -- DMs see every combatant and have no rows
    user_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_combatant_known PRIMARY KEY (combatant_id, user_id),
    CONSTRAINT fk_combatant_known_combatant FOREIGN KEY (combatant_id) REFERENCES dnd_vtt.combatant(id) ON DELETE CASCADE,
    CONSTRAINT fk_combatant_known_member FOREIGN KEY (campaign_id, user_id) REFERENCES dnd.campaign_member(campaign_id, user_id) ON DELETE CASCADE,
    CONSTRAINT fk_combatant_known_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_combatant_known_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
-- for the foreign key to campaign_member: without it, a member leaving scans every row
CREATE INDEX ix_dnd_vtt_combatant_known_campaign_id_user_id ON dnd_vtt.combatant_known USING btree (campaign_id, user_id);
