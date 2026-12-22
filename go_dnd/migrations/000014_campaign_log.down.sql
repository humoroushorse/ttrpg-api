DROP TABLE IF EXISTS dnd.campaign_log;
ALTER TABLE dnd.campaign_member DROP CONSTRAINT IF EXISTS ck_campaign_member_roll_share;
ALTER TABLE dnd.campaign_member DROP COLUMN IF EXISTS roll_share;
