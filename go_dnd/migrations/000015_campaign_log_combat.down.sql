UPDATE dnd.campaign_log SET kind = 'rest_time' WHERE kind = 'combat';
ALTER TABLE dnd.campaign_log DROP CONSTRAINT ck_campaign_log_kind;
ALTER TABLE dnd.campaign_log ADD CONSTRAINT ck_campaign_log_kind CHECK (kind IN ('chat', 'rolls', 'spells', 'items', 'rest_time'));
