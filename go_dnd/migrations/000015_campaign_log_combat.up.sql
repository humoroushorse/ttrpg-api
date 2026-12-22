-- Mirror of py_dnd's Alembic 8b3e6d1f0a24, for sqlc and Go test databases only: a fight's summary gets a kind of its
-- own (docs/vtt/lld-dnd.md, "Campaign log").
ALTER TABLE dnd.campaign_log DROP CONSTRAINT ck_campaign_log_kind;
ALTER TABLE dnd.campaign_log ADD CONSTRAINT ck_campaign_log_kind CHECK (kind IN ('chat', 'rolls', 'spells', 'items', 'rest_time', 'combat'));
