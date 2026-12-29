"""user columns name someone.

User columns name someone (docs/audit-2026-12.md, part 8): a system user for seed loads and jobs, created_by and
updated_by NOT NULL on every dnd table (a user row made itself; everything else nobody signed in made is the system
user's), and the foreign keys to dnd.user for who made, changed, deleted, gave or revoked something go from SET NULL
to RESTRICT, as users are scrubbed, never deleted (keycloak_id is cleared then, so it may be null). dnd_vtt's 000033
does the same for the table's own tables.

Revision ID: e7a1c4f9b2d6
Revises: c5e8b3a1d7f2
Create Date: 2026-12-27 18:00:00.000000
"""

from collections.abc import Sequence

from alembic import op

# revision identifiers, used by Alembic.
revision: str = "e7a1c4f9b2d6"
down_revision: str | None = "c5e8b3a1d7f2"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None

# go_dnd's mirror is migrations/000024_user_columns_name_someone; the statements are the same.
UP = r"""
ALTER TABLE dnd."user" ALTER COLUMN keycloak_id DROP NOT NULL;
INSERT INTO dnd."user" (id, keycloak_id, username, created_by, updated_by)
VALUES ('00000000-0000-0000-0000-000000000001', NULL, 'System',
        '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')
ON CONFLICT (id) DO NOTHING;
-- a user row is its own creator
UPDATE dnd."user" SET created_by = COALESCE(created_by, id), updated_by = COALESCE(updated_by, id)
WHERE created_by IS NULL OR updated_by IS NULL;
-- what nobody signed in made is the system user's
UPDATE dnd.active_spell
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.active_spell
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.background
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.background
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.campaign
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.campaign
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.campaign_change
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL;
ALTER TABLE dnd.campaign_change ALTER COLUMN created_by SET NOT NULL;
UPDATE dnd.campaign_character
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.campaign_character
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.campaign_clock
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.campaign_clock
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.campaign_invite
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.campaign_invite
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.campaign_item
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.campaign_item
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.campaign_member
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.campaign_member
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.character
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.character
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.character_always_on
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.character_always_on
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.character_change
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL;
ALTER TABLE dnd.character_change ALTER COLUMN created_by SET NOT NULL;
UPDATE dnd.character_choice
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.character_choice
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.character_editor
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.character_editor
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.character_item
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.character_item
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.character_level
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.character_level
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.character_modifier
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.character_modifier
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.character_prepared_spell
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.character_prepared_spell
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.character_state
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.character_state
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.character_transfer
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.character_transfer
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.condition
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.condition
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.dnd_class
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.dnd_class
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.feat
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.feat
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.glossary_entry
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.glossary_entry
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.item
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.item
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.monster
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.monster
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.play_log
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.play_log
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.source
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.source
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.species
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.species
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.spell
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.spell
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.spell_class
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.spell_class
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd.subclass
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd.subclass
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
UPDATE dnd."user"
SET created_by = COALESCE(created_by, '00000000-0000-0000-0000-000000000001'),
    updated_by = COALESCE(updated_by, '00000000-0000-0000-0000-000000000001')
WHERE created_by IS NULL OR updated_by IS NULL;
ALTER TABLE dnd."user"
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN updated_by SET NOT NULL;
-- users are scrubbed, never deleted: what points at one stops a delete instead of losing who it was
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
            AND con.confdeltype = 'n' AND con.conparentid = 0
            AND (SELECT a.attname FROM pg_attribute a WHERE a.attrelid = con.conrelid AND a.attnum = con.conkey[1])
                IN ('created_by', 'updated_by', 'deleted_by', 'given_by', 'revoked_by', 'start_saved_by')
        ORDER BY cls.relname, con.conname
    LOOP
        EXECUTE format('ALTER TABLE %I.%I DROP CONSTRAINT %I', 'dnd', fk.relname, fk.conname);
        EXECUTE format('ALTER TABLE %I.%I ADD CONSTRAINT %I %s', 'dnd', fk.relname, fk.conname,
                       replace(fk.def, 'ON DELETE SET NULL', 'ON DELETE RESTRICT'));
    END LOOP;
END $$;
"""

# the system user and a nullable keycloak_id stay: rows still point at it, and scrubbed users have none
DOWN = r"""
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
"""


def statements(script: str) -> list[str]:
    """The script's statements, one per execute, as asyncpg runs one at a time.

    Each ends with a ";" at the end of a line, but for those inside a DO block, which ends with "END $$;".
    """
    out: list[str] = []
    current: list[str] = []
    in_block = False
    for line in script.strip().splitlines():
        current.append(line)
        if line.startswith("DO $$"):
            in_block = True
        if (in_block and line == "END $$;") or (not in_block and line.endswith(";")):
            out.append("\n".join(current))
            current, in_block = [], False
    return out


def upgrade() -> None:
    for statement in statements(UP):
        op.execute(statement)


def downgrade() -> None:
    for statement in statements(DOWN):
        op.execute(statement)
