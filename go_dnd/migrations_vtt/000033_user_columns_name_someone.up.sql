-- The table's created_by and updated_by name someone, and its foreign keys to dnd.user for who made, changed, deleted
-- or saved something are RESTRICT, as Alembic e7a1c4f9b2d6 does for dnd (docs/audit-2026-12.md, part 8). Run after
-- that revision: it makes the system user.
UPDATE dnd_vtt.active_spell_table
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.active_spell_table
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.campaign_state
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.campaign_state
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.character_action
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.character_action
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.combatant
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.combatant
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.combatant_known
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.combatant_known
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.encounter
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.encounter
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.event
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL;
ALTER TABLE dnd_vtt.event ALTER COLUMN created_by SET NOT NULL;
UPDATE dnd_vtt.item_undo
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.item_undo
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.member_state
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.member_state
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.saved_marker
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.saved_marker
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.scene
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.scene
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.scene_area
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.scene_area
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.scene_link
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.scene_link
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.scene_measure
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.scene_measure
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.scene_start_token
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.scene_start_token
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.scene_token
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.scene_token
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd_vtt.token_move
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd_vtt.token_move
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
DO $$
DECLARE
    fk record;
BEGIN
    FOR fk IN
        SELECT con.conname, cls.relname, pg_get_constraintdef(con.oid) AS def
        FROM pg_constraint con
        JOIN pg_class cls ON cls.oid = con.conrelid
        JOIN pg_namespace n ON n.oid = cls.relnamespace
        WHERE con.contype = 'f' AND con.confrelid = 'dnd."user"'::regclass AND n.nspname = 'dnd_vtt'
            AND con.confdeltype = 'n' AND con.conparentid = 0
            AND (SELECT a.attname FROM pg_attribute a WHERE a.attrelid = con.conrelid AND a.attnum = con.conkey[1])
                IN ('created_by', 'updated_by', 'deleted_by', 'given_by', 'revoked_by', 'start_saved_by')
        ORDER BY cls.relname, con.conname
    LOOP
        EXECUTE format('ALTER TABLE %I.%I DROP CONSTRAINT %I', 'dnd_vtt', fk.relname, fk.conname);
        EXECUTE format('ALTER TABLE %I.%I ADD CONSTRAINT %I %s', 'dnd_vtt', fk.relname, fk.conname,
                       replace(fk.def, 'ON DELETE SET NULL', 'ON DELETE RESTRICT'));
    END LOOP;
END $$;
