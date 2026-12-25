-- Mirror of py_dnd's Alembic revision c7d2f9a4b1e8, down: state and active spells go back to the character's
-- campaign; a character with none loses them.
DROP INDEX dnd.ix_dnd_active_spell_character_id;
ALTER TABLE dnd.active_spell DROP CONSTRAINT fk_active_spell_character_id_character;
ALTER TABLE dnd.active_spell DROP CONSTRAINT fk_active_spell_campaign_id_campaign;
DELETE FROM dnd.active_spell s
WHERE NOT EXISTS (SELECT 1 FROM dnd.campaign_character cc
                  WHERE cc.campaign_id = s.campaign_id AND cc.character_id = s.character_id);
ALTER TABLE dnd.active_spell ALTER COLUMN campaign_id SET NOT NULL;
ALTER TABLE dnd.active_spell
    ADD CONSTRAINT fk_active_spell_campaign_id_campaign_character FOREIGN KEY (campaign_id, character_id)
        REFERENCES dnd.campaign_character(campaign_id, character_id) ON DELETE CASCADE;

ALTER INDEX dnd.ix_dnd_character_state_updated_at RENAME TO ix_dnd_campaign_character_state_updated_at;
ALTER INDEX dnd.ix_dnd_character_state_effects RENAME TO ix_dnd_campaign_character_state_effects;
ALTER TABLE dnd.character_state
    RENAME CONSTRAINT fk_character_state_updated_by_user TO fk_campaign_character_state_updated_by_user;
ALTER TABLE dnd.character_state
    RENAME CONSTRAINT fk_character_state_created_by_user TO fk_campaign_character_state_created_by_user;
ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_character_state_uses TO ck_campaign_character_state_uses;
ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_character_state_slots TO ck_campaign_character_state_slots;
ALTER TABLE dnd.character_state
    RENAME CONSTRAINT ck_character_state_death_saves TO ck_campaign_character_state_death_saves;
ALTER TABLE dnd.character_state
    RENAME CONSTRAINT ck_character_state_exhaustion TO ck_campaign_character_state_exhaustion;
ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_character_state_effects TO ck_campaign_character_state_effects;
ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_character_state_hp TO ck_campaign_character_state_hp;
ALTER TABLE dnd.character_state DROP CONSTRAINT fk_character_state_character_id_character;
ALTER TABLE dnd.character_state DROP CONSTRAINT pk_character_state;
ALTER TABLE dnd.character_state ADD COLUMN campaign_id uuid;
UPDATE dnd.character_state s SET campaign_id = cc.campaign_id
FROM dnd.campaign_character cc WHERE cc.character_id = s.character_id;
DELETE FROM dnd.character_state WHERE campaign_id IS NULL;
ALTER TABLE dnd.character_state ALTER COLUMN campaign_id SET NOT NULL;
ALTER TABLE dnd.character_state ADD CONSTRAINT pk_campaign_character_state PRIMARY KEY (campaign_id, character_id);
ALTER TABLE dnd.character_state
    ADD CONSTRAINT fk_campaign_character_state_campaign_id_campaign_character FOREIGN KEY (campaign_id, character_id)
        REFERENCES dnd.campaign_character(campaign_id, character_id) ON DELETE CASCADE;
ALTER TABLE dnd.character_state RENAME TO campaign_character_state;

ALTER TABLE dnd.campaign_character DROP CONSTRAINT uq_campaign_character_character_id;
CREATE INDEX ix_dnd_campaign_character_character_id ON dnd.campaign_character (character_id);
