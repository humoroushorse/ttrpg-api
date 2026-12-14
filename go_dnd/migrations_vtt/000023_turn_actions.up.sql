-- A turn's actions and movement (docs/vtt/lld-dnd.md, "Actions and movement on a turn"): what each combatant has
-- used this turn, its speed, each move's cost for Undo, a character's favorite and recently used actions, and the
-- shape of a spell with no duration, which goes when the turn moves on.
ALTER TABLE dnd_vtt.combatant
    ADD COLUMN action_used boolean DEFAULT false NOT NULL,
    ADD COLUMN bonus_action_used boolean DEFAULT false NOT NULL,
    -- feet moved this turn, counted from its moves' paths
    ADD COLUMN movement_used integer DEFAULT 0 NOT NULL,
    -- feet added to its speed this turn: a Dash, a DM's extra
    ADD COLUMN movement_extra integer DEFAULT 0 NOT NULL,
    -- walking speed in feet, from the sheet or the stat block when last counted; null: not known
    ADD COLUMN speed integer,
    ADD CONSTRAINT ck_combatant_movement CHECK (movement_used BETWEEN 0 AND 10000 AND movement_extra BETWEEN 0 AND 10000),
    ADD CONSTRAINT ck_combatant_speed CHECK (speed BETWEEN 0 AND 10000);

ALTER TABLE dnd_vtt.scene_area
    -- an instantaneous spell's shape: removed when the fight's turn moves on
    ADD COLUMN ends_with_turn boolean DEFAULT false NOT NULL;

-- Each token move, kept a day for Undo: where it came from, and the movement it spent on whose turn.
CREATE TABLE dnd_vtt.token_move (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    scene_id uuid NOT NULL,
    token_id uuid NOT NULL,
    -- the moves of one tokens.move, undone together
    batch_id uuid NOT NULL,
    from_x double precision NOT NULL,
    from_y double precision NOT NULL,
    to_x double precision NOT NULL,
    to_y double precision NOT NULL,
    -- feet counted against the turn; 0 when it wasn't the token's turn
    feet integer DEFAULT 0 NOT NULL,
    -- the turn it was counted on (the encounter's turn_seq), for giving it back
    combatant_id uuid,
    turn_seq bigint,
    undone boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_token_move PRIMARY KEY (id),
    CONSTRAINT ck_token_move_feet CHECK (feet >= 0),
    CONSTRAINT fk_token_move_scene FOREIGN KEY (campaign_id, scene_id) REFERENCES dnd_vtt.scene(campaign_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_token_move_token FOREIGN KEY (token_id) REFERENCES dnd_vtt.scene_token(id) ON DELETE CASCADE,
    CONSTRAINT fk_token_move_combatant FOREIGN KEY (combatant_id) REFERENCES dnd_vtt.combatant(id) ON DELETE SET NULL,
    CONSTRAINT fk_token_move_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_token_move_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
CREATE INDEX ix_token_move_campaign_id_created_by ON dnd_vtt.token_move (campaign_id, created_by, created_at);
CREATE INDEX ix_token_move_token_id ON dnd_vtt.token_move (token_id, created_at);
CREATE INDEX ix_token_move_combatant_id ON dnd_vtt.token_move (combatant_id) WHERE combatant_id IS NOT NULL;

-- A character's starred actions and spells, and when each was last used, for the top of its lists.
CREATE TABLE dnd_vtt.character_action (
    campaign_id uuid NOT NULL,
    character_id uuid NOT NULL,
    -- spell:<catalog id>, action:<code> or bonus_action:<code>
    action_key character varying NOT NULL,
    favorite boolean DEFAULT false NOT NULL,
    used_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_character_action PRIMARY KEY (campaign_id, character_id, action_key),
    CONSTRAINT ck_character_action_key CHECK (char_length(action_key) BETWEEN 1 AND 80),
    CONSTRAINT fk_character_action_character FOREIGN KEY (campaign_id, character_id) REFERENCES dnd.campaign_character(campaign_id, character_id) ON DELETE CASCADE,
    CONSTRAINT fk_character_action_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_character_action_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
