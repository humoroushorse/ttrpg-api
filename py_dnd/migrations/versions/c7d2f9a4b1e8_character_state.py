"""character state.

Play state is the character's, in a campaign or not (DECISIONS.md, "The sheet stands alone"):
dnd.campaign_character_state becomes dnd.character_state, keyed by the character. Hit points, effects, exhaustion,
death saves, concentration, slots and uses stay with it when it joins or leaves a campaign. dnd.active_spell keeps
the campaign it was cast in (null without one). One campaign per character, now checked by the database.

Revision ID: c7d2f9a4b1e8
Revises: b5e1a9c3d7f2
Create Date: 2026-12-27 12:00:00.000000

"""

from collections.abc import Sequence

from alembic import op

# revision identifiers, used by Alembic.
revision: str = "c7d2f9a4b1e8"
down_revision: str | None = "b5e1a9c3d7f2"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None

# go_dnd's mirror is migrations/000018_character_state; the statements are the same.


def upgrade() -> None:
    op.execute("DROP INDEX dnd.ix_dnd_campaign_character_character_id")
    op.execute(
        "ALTER TABLE dnd.campaign_character ADD CONSTRAINT uq_campaign_character_character_id UNIQUE (character_id)"
    )
    op.execute("ALTER TABLE dnd.campaign_character_state RENAME TO character_state")
    op.execute(
        "ALTER TABLE dnd.character_state DROP CONSTRAINT fk_campaign_character_state_campaign_id_campaign_character"
    )
    op.execute("ALTER TABLE dnd.character_state DROP CONSTRAINT pk_campaign_character_state")
    op.execute("ALTER TABLE dnd.character_state DROP COLUMN campaign_id")
    op.execute("ALTER TABLE dnd.character_state ADD CONSTRAINT pk_character_state PRIMARY KEY (character_id)")
    op.execute(
        "ALTER TABLE dnd.character_state ADD CONSTRAINT fk_character_state_character_id_character FOREIGN"
        ' KEY (character_id) REFERENCES dnd."character"(id) ON DELETE CASCADE'
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_campaign_character_state_hp TO ck_character_state_hp"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_campaign_character_state_effects TO "
        "ck_character_state_effects"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_campaign_character_state_exhaustion TO "
        "ck_character_state_exhaustion"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_campaign_character_state_death_saves TO "
        "ck_character_state_death_saves"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_campaign_character_state_slots TO "
        "ck_character_state_slots"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_campaign_character_state_uses TO ck_character_state_uses"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT fk_campaign_character_state_created_by_user TO"
        " fk_character_state_created_by_user"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT fk_campaign_character_state_updated_by_user TO"
        " fk_character_state_updated_by_user"
    )
    op.execute("ALTER INDEX dnd.ix_dnd_campaign_character_state_effects RENAME TO ix_dnd_character_state_effects")
    op.execute(
        "ALTER INDEX dnd.ix_dnd_campaign_character_state_updated_at RENAME TO ix_dnd_character_state_updated_at"
    )
    op.execute("ALTER TABLE dnd.active_spell DROP CONSTRAINT fk_active_spell_campaign_id_campaign_character")
    op.execute("ALTER TABLE dnd.active_spell ALTER COLUMN campaign_id DROP NOT NULL")
    op.execute(
        "ALTER TABLE dnd.active_spell ADD CONSTRAINT fk_active_spell_campaign_id_campaign FOREIGN KEY "
        "(campaign_id) REFERENCES dnd.campaign(id) ON DELETE SET NULL"
    )
    op.execute(
        "ALTER TABLE dnd.active_spell ADD CONSTRAINT fk_active_spell_character_id_character FOREIGN KEY "
        '(character_id) REFERENCES dnd."character"(id) ON DELETE CASCADE'
    )
    op.execute("CREATE INDEX ix_dnd_active_spell_character_id ON dnd.active_spell (character_id)")


def downgrade() -> None:
    op.execute("DROP INDEX dnd.ix_dnd_active_spell_character_id")
    op.execute("ALTER TABLE dnd.active_spell DROP CONSTRAINT fk_active_spell_character_id_character")
    op.execute("ALTER TABLE dnd.active_spell DROP CONSTRAINT fk_active_spell_campaign_id_campaign")
    op.execute(
        "DELETE FROM dnd.active_spell s WHERE NOT EXISTS (SELECT 1 FROM dnd.campaign_character cc WHERE "
        "cc.campaign_id = s.campaign_id AND cc.character_id = s.character_id)"
    )
    op.execute("ALTER TABLE dnd.active_spell ALTER COLUMN campaign_id SET NOT NULL")
    op.execute(
        "ALTER TABLE dnd.active_spell ADD CONSTRAINT fk_active_spell_campaign_id_campaign_character "
        "FOREIGN KEY (campaign_id, character_id) REFERENCES dnd.campaign_character(campaign_id, "
        "character_id) ON DELETE CASCADE"
    )
    op.execute(
        "ALTER INDEX dnd.ix_dnd_character_state_updated_at RENAME TO ix_dnd_campaign_character_state_updated_at"
    )
    op.execute("ALTER INDEX dnd.ix_dnd_character_state_effects RENAME TO ix_dnd_campaign_character_state_effects")
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT fk_character_state_updated_by_user TO "
        "fk_campaign_character_state_updated_by_user"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT fk_character_state_created_by_user TO "
        "fk_campaign_character_state_created_by_user"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_character_state_uses TO ck_campaign_character_state_uses"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_character_state_slots TO "
        "ck_campaign_character_state_slots"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_character_state_death_saves TO "
        "ck_campaign_character_state_death_saves"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_character_state_exhaustion TO "
        "ck_campaign_character_state_exhaustion"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_character_state_effects TO "
        "ck_campaign_character_state_effects"
    )
    op.execute(
        "ALTER TABLE dnd.character_state RENAME CONSTRAINT ck_character_state_hp TO ck_campaign_character_state_hp"
    )
    op.execute("ALTER TABLE dnd.character_state DROP CONSTRAINT fk_character_state_character_id_character")
    op.execute("ALTER TABLE dnd.character_state DROP CONSTRAINT pk_character_state")
    op.execute("ALTER TABLE dnd.character_state ADD COLUMN campaign_id uuid")
    op.execute(
        "UPDATE dnd.character_state s SET campaign_id = cc.campaign_id FROM dnd.campaign_character cc "
        "WHERE cc.character_id = s.character_id"
    )
    op.execute("DELETE FROM dnd.character_state WHERE campaign_id IS NULL")
    op.execute("ALTER TABLE dnd.character_state ALTER COLUMN campaign_id SET NOT NULL")
    op.execute(
        "ALTER TABLE dnd.character_state ADD CONSTRAINT pk_campaign_character_state PRIMARY KEY "
        "(campaign_id, character_id)"
    )
    op.execute(
        "ALTER TABLE dnd.character_state ADD CONSTRAINT "
        "fk_campaign_character_state_campaign_id_campaign_character FOREIGN KEY (campaign_id, "
        "character_id) REFERENCES dnd.campaign_character(campaign_id, character_id) ON DELETE CASCADE"
    )
    op.execute("ALTER TABLE dnd.character_state RENAME TO campaign_character_state")
    op.execute("ALTER TABLE dnd.campaign_character DROP CONSTRAINT uq_campaign_character_character_id")
    op.execute("CREATE INDEX ix_dnd_campaign_character_character_id ON dnd.campaign_character (character_id)")
