-- Mirror of py_dnd's Alembic 4f1a7c3e9b52 (campaign log), for sqlc and Go test databases only: the campaign's log of
-- chat and play (docs/vtt/lld-dnd.md, "Campaign log"), and who each member's rolls go to.
ALTER TABLE dnd.campaign_member ADD COLUMN roll_share character varying DEFAULT 'everyone' NOT NULL;
ALTER TABLE dnd.campaign_member ADD CONSTRAINT ck_campaign_member_roll_share CHECK (roll_share IN ('everyone', 'dms', 'self'));

CREATE TABLE dnd.campaign_log (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    -- the log's filters: chat, rolls, spells (and abilities), items, rest_time (rests and the clock)
    kind character varying NOT NULL,
    -- set on an entry made in a fight (a dnd_vtt row, so no foreign key): it goes when the fight ends
    encounter_id uuid,
    -- all, dms, self (whoever made it), self_dms, users (a whisper: whoever made it and the recipients)
    audience character varying DEFAULT 'all' NOT NULL,
    recipients uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    character_id uuid,
    -- the name it shows under, as it was when written
    speaker character varying NOT NULL,
    body character varying DEFAULT '' NOT NULL,
    -- what a kind shows besides the text (a roll's dice and total, a spell's level)
    payload jsonb DEFAULT '{}'::jsonb NOT NULL,
    edited_at timestamp with time zone,
    op_id uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT ck_campaign_log_kind CHECK (kind IN ('chat', 'rolls', 'spells', 'items', 'rest_time')),
    CONSTRAINT ck_campaign_log_audience CHECK (audience IN ('all', 'dms', 'self', 'self_dms', 'users')),
    CONSTRAINT ck_campaign_log_recipients CHECK ((audience = 'users') = (cardinality(recipients) > 0)),
    CONSTRAINT ck_campaign_log_speaker CHECK (char_length(speaker) BETWEEN 1 AND 200),
    CONSTRAINT ck_campaign_log_body CHECK (char_length(body) <= 2000),
    CONSTRAINT ck_campaign_log_payload CHECK (jsonb_typeof(payload) = 'object'),
    CONSTRAINT fk_campaign_log_campaign_id_campaign FOREIGN KEY (campaign_id) REFERENCES dnd.campaign(id) ON DELETE CASCADE,
    CONSTRAINT fk_campaign_log_character_id_character FOREIGN KEY (character_id) REFERENCES dnd."character"(id) ON DELETE SET NULL,
    CONSTRAINT fk_campaign_log_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_campaign_log_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT pk_campaign_log PRIMARY KEY (id),
    CONSTRAINT uq_campaign_log_op_id UNIQUE (op_id)
);
-- a page of the log, newest first (ids are uuidv7, so in time order)
CREATE INDEX ix_dnd_campaign_log_campaign_id_id ON dnd.campaign_log (campaign_id, id);
CREATE INDEX ix_dnd_campaign_log_encounter_id ON dnd.campaign_log (encounter_id) WHERE encounter_id IS NOT NULL;
-- the daily trims: old entries, and private ones sooner
CREATE INDEX ix_dnd_campaign_log_created_at ON dnd.campaign_log (created_at);
CREATE INDEX ix_dnd_campaign_log_private_created_at ON dnd.campaign_log (created_at) WHERE audience IN ('self', 'self_dms', 'users');
-- how much someone wrote in the last seconds (the rate limit)
CREATE INDEX ix_dnd_campaign_log_created_by_created_at ON dnd.campaign_log (created_by, created_at);
CREATE INDEX ix_dnd_campaign_log_updated_at ON dnd.campaign_log (updated_at);
