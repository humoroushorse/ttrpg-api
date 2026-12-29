-- the system user and a nullable keycloak_id stay: rows still point at it, and scrubbed users have none
DO $$
DECLARE
    fk record;
BEGIN
    FOR fk IN
        SELECT con.conname, cls.relname, pg_get_constraintdef(con.oid) AS def
        FROM pg_constraint con
        JOIN pg_class cls ON cls.oid = con.conrelid
        JOIN pg_namespace n ON n.oid = cls.relnamespace
        WHERE con.contype = 'f' AND con.confrelid = 'dnd."user"'::regclass AND n.nspname = 'dnd'
            AND con.confdeltype = 'r' AND con.conparentid = 0
            AND (SELECT a.attname FROM pg_attribute a WHERE a.attrelid = con.conrelid AND a.attnum = con.conkey[1])
                IN ('created_by', 'updated_by', 'deleted_by', 'given_by', 'revoked_by', 'start_saved_by')
        ORDER BY cls.relname, con.conname
    LOOP
        EXECUTE format('ALTER TABLE %I.%I DROP CONSTRAINT %I', 'dnd', fk.relname, fk.conname);
        EXECUTE format('ALTER TABLE %I.%I ADD CONSTRAINT %I %s', 'dnd', fk.relname, fk.conname,
                       replace(fk.def, 'ON DELETE RESTRICT', 'ON DELETE SET NULL'));
    END LOOP;
END $$;
ALTER TABLE dnd.active_spell
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.background
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.campaign
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.campaign_change ALTER COLUMN created_by DROP NOT NULL;
ALTER TABLE dnd.campaign_character
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.campaign_clock
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.campaign_invite
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.campaign_item
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.campaign_member
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.character
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.character_always_on
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.character_change ALTER COLUMN created_by DROP NOT NULL;
ALTER TABLE dnd.character_choice
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.character_editor
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.character_item
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.character_level
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.character_modifier
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.character_prepared_spell
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.character_state
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.character_transfer
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.condition
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.dnd_class
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.feat
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.glossary_entry
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.item
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.monster
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.play_log
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.source
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.species
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.spell
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.spell_class
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd.subclass
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
ALTER TABLE dnd."user"
    ALTER COLUMN created_by DROP NOT NULL,
    ALTER COLUMN updated_by DROP NOT NULL;
