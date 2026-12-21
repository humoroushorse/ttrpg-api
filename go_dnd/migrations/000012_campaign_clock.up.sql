-- Mirror of py_dnd's Alembic 7c41e2b9d0a5 (campaign clock), for sqlc and Go test databases only: the campaign's
-- time in its world (docs/vtt/lld-dnd.md, "Clock"). No row: day 1, morning.
CREATE TABLE dnd.campaign_clock (
    campaign_id uuid NOT NULL,
    day integer DEFAULT 1 NOT NULL,
    -- minutes after midnight, in quarter hours; without an exact time, the start of the part of the day it's in
    minute smallint DEFAULT '420'::smallint NOT NULL,
    exact boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT ck_campaign_clock_day CHECK (day BETWEEN 1 AND 100000),
    CONSTRAINT ck_campaign_clock_minute CHECK (minute BETWEEN 0 AND 1439 AND minute % 15 = 0),
    CONSTRAINT fk_campaign_clock_campaign_id_campaign FOREIGN KEY (campaign_id) REFERENCES dnd.campaign(id) ON DELETE CASCADE,
    CONSTRAINT fk_campaign_clock_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_campaign_clock_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT pk_campaign_clock PRIMARY KEY (campaign_id)
);
CREATE INDEX ix_dnd_campaign_clock_updated_at ON dnd.campaign_clock (updated_at);
