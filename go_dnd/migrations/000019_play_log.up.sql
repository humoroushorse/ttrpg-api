-- Mirror of py_dnd's Alembic revision d4e8a1b6c9f3 (play log).
-- The campaign's log is the play log: a character with no campaign keeps its own (campaign_id null, character_id
-- set; its owner and editors see it). A campaign's entries are as before.
ALTER TABLE dnd.campaign_log RENAME TO play_log;
ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_campaign_log_audience TO ck_play_log_audience;
ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_campaign_log_body TO ck_play_log_body;
ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_campaign_log_kind TO ck_play_log_kind;
ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_campaign_log_payload TO ck_play_log_payload;
ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_campaign_log_recipients TO ck_play_log_recipients;
ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_campaign_log_speaker TO ck_play_log_speaker;
ALTER TABLE dnd.play_log RENAME CONSTRAINT fk_campaign_log_campaign_id_campaign TO fk_play_log_campaign_id_campaign;
ALTER TABLE dnd.play_log RENAME CONSTRAINT fk_campaign_log_character_id_character TO fk_play_log_character_id_character;
ALTER TABLE dnd.play_log RENAME CONSTRAINT fk_campaign_log_created_by_user TO fk_play_log_created_by_user;
ALTER TABLE dnd.play_log RENAME CONSTRAINT fk_campaign_log_updated_by_user TO fk_play_log_updated_by_user;
ALTER TABLE dnd.play_log RENAME CONSTRAINT pk_campaign_log TO pk_play_log;
ALTER TABLE dnd.play_log RENAME CONSTRAINT uq_campaign_log_op_id TO uq_play_log_op_id;
ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_audience_not_null TO play_log_audience_not_null;
ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_body_not_null TO play_log_body_not_null;
ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_created_at_not_null TO play_log_created_at_not_null;
ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_id_not_null TO play_log_id_not_null;
ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_kind_not_null TO play_log_kind_not_null;
ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_payload_not_null TO play_log_payload_not_null;
ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_recipients_not_null TO play_log_recipients_not_null;
ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_speaker_not_null TO play_log_speaker_not_null;
ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_updated_at_not_null TO play_log_updated_at_not_null;
ALTER INDEX dnd.ix_dnd_campaign_log_campaign_id_id RENAME TO ix_dnd_play_log_campaign_id_id;
ALTER INDEX dnd.ix_dnd_campaign_log_created_at RENAME TO ix_dnd_play_log_created_at;
ALTER INDEX dnd.ix_dnd_campaign_log_created_by_created_at RENAME TO ix_dnd_play_log_created_by_created_at;
ALTER INDEX dnd.ix_dnd_campaign_log_encounter_id RENAME TO ix_dnd_play_log_encounter_id;
ALTER INDEX dnd.ix_dnd_campaign_log_private_created_at RENAME TO ix_dnd_play_log_private_created_at;
ALTER INDEX dnd.ix_dnd_campaign_log_updated_at RENAME TO ix_dnd_play_log_updated_at;
ALTER TABLE dnd.play_log ALTER COLUMN campaign_id DROP NOT NULL;
ALTER TABLE dnd.play_log ADD CONSTRAINT ck_play_log_campaign_or_character CHECK (campaign_id IS NOT NULL OR character_id IS NOT NULL);
CREATE INDEX ix_dnd_play_log_character_id_id ON dnd.play_log (character_id, id) WHERE campaign_id IS NULL;
