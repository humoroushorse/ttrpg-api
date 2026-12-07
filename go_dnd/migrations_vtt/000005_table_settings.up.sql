-- The table's own settings, one document per campaign: how characters get onto a scene (arrival: the DM
-- places them, they're placed automatically, or players place their own) and whether players place
-- summons. Everyone at the table is sent them, so the UI offers only what's allowed; the API checks them
-- on every command. The API validates the keys (internal/tabletop/settings.go).
--
-- A constant default, so adding the column doesn't rewrite the table. The check is added NOT VALID and
-- validated after: every row has the default, and a plain ADD CONSTRAINT would scan the table while
-- holding the lock that blocks every table write.
ALTER TABLE dnd_vtt.campaign_state ADD COLUMN settings jsonb DEFAULT '{}'::jsonb NOT NULL;
ALTER TABLE dnd_vtt.campaign_state
    ADD CONSTRAINT ck_campaign_state_settings CHECK (jsonb_typeof(settings) = 'object') NOT VALID;
ALTER TABLE dnd_vtt.campaign_state VALIDATE CONSTRAINT ck_campaign_state_settings;
