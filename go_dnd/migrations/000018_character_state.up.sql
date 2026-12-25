-- Mirror of py_dnd's Alembic revision c7d2f9a4b1e8 (character state).
-- Play state is the character's, in a campaign or not (DECISIONS.md, "The sheet stands alone"): hit points, effects,
-- exhaustion, death saves, concentration, slots and uses stay with it when it joins or leaves a campaign. An active
-- spell keeps the campaign it was cast in (null without one); the table's part of it is the campaign's.

-- one campaign at a time, now checked by the database (fails here if a character is in two)
DROP INDEX dnd.ix_dnd_campaign_character_character_id;
ALTER TABLE dnd.campaign_character ADD CONSTRAINT uq_campaign_character_character_id UNIQUE (character_id);

ALTER TABLE dnd.campaign_character_state RENAME TO character_state;
ALTER TABLE dnd.character_state DROP CONSTRAINT fk_campaign_character_state_campaign_id_campaign_character;
ALTER TABLE dnd.character_state DROP CONSTRAINT pk_campaign_character_state;
ALTER TABLE dnd.character_state DROP COLUMN campaign_id;
ALTER TABLE dnd.character_state ADD CONSTRAINT pk_character_state PRIMARY KEY (character_id);
ALTER TABLE dnd.character_state
    ADD CONSTRAINT fk_character_state_character_id_character FOREIGN KEY (character_id)
        REFERENCES dnd."character"(id) ON DELETE CASCADE;
ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_campaign_character_state_hp TO ck_character_state_hp;
ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_campaign_character_state_effects TO ck_character_state_effects;
ALTER TABLE dnd.character_state
    RENAME CONSTRAINT ck_campaign_character_state_exhaustion TO ck_character_state_exhaustion;
ALTER TABLE dnd.character_state
    RENAME CONSTRAINT ck_campaign_character_state_death_saves TO ck_character_state_death_saves;
ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_campaign_character_state_slots TO ck_character_state_slots;
ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_campaign_character_state_uses TO ck_character_state_uses;
ALTER TABLE dnd.character_state
    RENAME CONSTRAINT fk_campaign_character_state_created_by_user TO fk_character_state_created_by_user;
ALTER TABLE dnd.character_state
    RENAME CONSTRAINT fk_campaign_character_state_updated_by_user TO fk_character_state_updated_by_user;
ALTER INDEX dnd.ix_dnd_campaign_character_state_effects RENAME TO ix_dnd_character_state_effects;
ALTER INDEX dnd.ix_dnd_campaign_character_state_updated_at RENAME TO ix_dnd_character_state_updated_at;

ALTER TABLE dnd.active_spell DROP CONSTRAINT fk_active_spell_campaign_id_campaign_character;
ALTER TABLE dnd.active_spell ALTER COLUMN campaign_id DROP NOT NULL;
ALTER TABLE dnd.active_spell
    ADD CONSTRAINT fk_active_spell_campaign_id_campaign FOREIGN KEY (campaign_id)
        REFERENCES dnd.campaign(id) ON DELETE SET NULL;
ALTER TABLE dnd.active_spell
    ADD CONSTRAINT fk_active_spell_character_id_character FOREIGN KEY (character_id)
        REFERENCES dnd."character"(id) ON DELETE CASCADE;
CREATE INDEX ix_dnd_active_spell_character_id ON dnd.active_spell (character_id);
