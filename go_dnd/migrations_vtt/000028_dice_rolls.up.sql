-- The dice panel (docs/vtt/lld-dnd.md, "Dice"), and who a measure is shown to.
-- Who an event is for, besides everyone and the DMs: only whoever made it (self), or them and the DMs (self_dms).
ALTER TABLE dnd_vtt.event DROP CONSTRAINT ck_event_audience;
ALTER TABLE dnd_vtt.event ADD CONSTRAINT ck_event_audience CHECK (audience IN ('all', 'dms', 'self', 'self_dms'));
-- A shown measure goes to everyone on its scene, or to its owner and the DMs. Not shown at all stays in the browser.
ALTER TABLE dnd_vtt.scene_measure
    ADD COLUMN audience character varying DEFAULT 'all' NOT NULL,
    ADD CONSTRAINT ck_scene_measure_audience CHECK (audience IN ('all', 'self_dms'));
-- A roll in the dice panel, outside the game's own rolls (initiative, recharges). A table keeps its last 50; older
-- ones are deleted as new ones come.
CREATE TABLE dnd_vtt.dice_roll (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    user_id uuid NOT NULL,
    -- as typed, tidied: "1d8 + 3d10 + 4"
    expression character varying NOT NULL,
    -- a single d20's: normal, advantage or disadvantage
    mode character varying DEFAULT 'normal' NOT NULL,
    -- each term with its dice: [{sign, count, sides, rolls}] or [{sign, value}]
    terms jsonb NOT NULL,
    total integer NOT NULL,
    audience character varying NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_dice_roll PRIMARY KEY (id),
    CONSTRAINT ck_dice_roll_expression CHECK (char_length(expression) BETWEEN 1 AND 200),
    CONSTRAINT ck_dice_roll_mode CHECK (mode IN ('normal', 'advantage', 'disadvantage')),
    CONSTRAINT ck_dice_roll_terms CHECK (jsonb_typeof(terms) = 'array'),
    CONSTRAINT ck_dice_roll_audience CHECK (audience IN ('all', 'self_dms', 'self')),
    CONSTRAINT fk_dice_roll_campaign FOREIGN KEY (campaign_id) REFERENCES dnd.campaign(id) ON DELETE CASCADE,
    CONSTRAINT fk_dice_roll_user FOREIGN KEY (user_id) REFERENCES dnd."user"(id) ON DELETE CASCADE,
    CONSTRAINT fk_dice_roll_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_dice_roll_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
-- a table's newest rolls, for its state and for trimming
CREATE INDEX ix_dnd_vtt_dice_roll_campaign_id_created_at ON dnd_vtt.dice_roll USING btree (campaign_id, created_at DESC, id DESC);
