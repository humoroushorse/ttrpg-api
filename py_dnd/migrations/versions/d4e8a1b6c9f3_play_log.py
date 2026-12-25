"""play log.

dnd.campaign_log becomes dnd.play_log: a character with no campaign keeps its own log (campaign_id null, character_id
set; its owner and editors see it), for rolls made from its sheet. A campaign's entries are as before.

Revision ID: d4e8a1b6c9f3
Revises: c7d2f9a4b1e8
Create Date: 2026-12-27 15:00:00.000000

"""

from collections.abc import Sequence

from alembic import op

# revision identifiers, used by Alembic.
revision: str = "d4e8a1b6c9f3"
down_revision: str | None = "c7d2f9a4b1e8"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None

# go_dnd's mirror is migrations/000019_play_log; the statements are the same.


def upgrade() -> None:
    op.execute("ALTER TABLE dnd.campaign_log RENAME TO play_log")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_campaign_log_audience TO ck_play_log_audience")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_campaign_log_body TO ck_play_log_body")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_campaign_log_kind TO ck_play_log_kind")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_campaign_log_payload TO ck_play_log_payload")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_campaign_log_recipients TO ck_play_log_recipients")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_campaign_log_speaker TO ck_play_log_speaker")
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT fk_campaign_log_campaign_id_campaign TO "
        "fk_play_log_campaign_id_campaign"
    )
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT fk_campaign_log_character_id_character TO "
        "fk_play_log_character_id_character"
    )
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT fk_campaign_log_created_by_user TO fk_play_log_created_by_user"
    )
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT fk_campaign_log_updated_by_user TO fk_play_log_updated_by_user"
    )
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT pk_campaign_log TO pk_play_log")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT uq_campaign_log_op_id TO uq_play_log_op_id")
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_audience_not_null TO play_log_audience_not_null"
    )
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_body_not_null TO play_log_body_not_null")
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_created_at_not_null TO play_log_created_at_not_null"
    )
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_id_not_null TO play_log_id_not_null")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_kind_not_null TO play_log_kind_not_null")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_payload_not_null TO play_log_payload_not_null")
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_recipients_not_null TO play_log_recipients_not_null"
    )
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_speaker_not_null TO play_log_speaker_not_null")
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT campaign_log_updated_at_not_null TO play_log_updated_at_not_null"
    )
    op.execute("ALTER INDEX dnd.ix_dnd_campaign_log_campaign_id_id RENAME TO ix_dnd_play_log_campaign_id_id")
    op.execute("ALTER INDEX dnd.ix_dnd_campaign_log_created_at RENAME TO ix_dnd_play_log_created_at")
    op.execute(
        "ALTER INDEX dnd.ix_dnd_campaign_log_created_by_created_at RENAME TO ix_dnd_play_log_created_by_created_at"
    )
    op.execute("ALTER INDEX dnd.ix_dnd_campaign_log_encounter_id RENAME TO ix_dnd_play_log_encounter_id")
    op.execute("ALTER INDEX dnd.ix_dnd_campaign_log_private_created_at RENAME TO ix_dnd_play_log_private_created_at")
    op.execute("ALTER INDEX dnd.ix_dnd_campaign_log_updated_at RENAME TO ix_dnd_play_log_updated_at")
    op.execute("ALTER TABLE dnd.play_log ALTER COLUMN campaign_id DROP NOT NULL")
    op.execute(
        "ALTER TABLE dnd.play_log ADD CONSTRAINT ck_play_log_campaign_or_character CHECK (campaign_id IS "
        "NOT NULL OR character_id IS NOT NULL)"
    )
    op.execute(
        "CREATE INDEX ix_dnd_play_log_character_id_id ON dnd.play_log (character_id, id) WHERE campaign_id IS NULL"
    )


def downgrade() -> None:
    op.execute("DROP INDEX dnd.ix_dnd_play_log_character_id_id")
    op.execute("ALTER TABLE dnd.play_log DROP CONSTRAINT ck_play_log_campaign_or_character")
    op.execute("DELETE FROM dnd.play_log WHERE campaign_id IS NULL")
    op.execute("ALTER TABLE dnd.play_log ALTER COLUMN campaign_id SET NOT NULL")
    op.execute("ALTER INDEX dnd.ix_dnd_play_log_updated_at RENAME TO ix_dnd_campaign_log_updated_at")
    op.execute("ALTER INDEX dnd.ix_dnd_play_log_private_created_at RENAME TO ix_dnd_campaign_log_private_created_at")
    op.execute("ALTER INDEX dnd.ix_dnd_play_log_encounter_id RENAME TO ix_dnd_campaign_log_encounter_id")
    op.execute(
        "ALTER INDEX dnd.ix_dnd_play_log_created_by_created_at RENAME TO ix_dnd_campaign_log_created_by_created_at"
    )
    op.execute("ALTER INDEX dnd.ix_dnd_play_log_created_at RENAME TO ix_dnd_campaign_log_created_at")
    op.execute("ALTER INDEX dnd.ix_dnd_play_log_campaign_id_id RENAME TO ix_dnd_campaign_log_campaign_id_id")
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT play_log_updated_at_not_null TO campaign_log_updated_at_not_null"
    )
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT play_log_speaker_not_null TO campaign_log_speaker_not_null")
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT play_log_recipients_not_null TO campaign_log_recipients_not_null"
    )
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT play_log_payload_not_null TO campaign_log_payload_not_null")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT play_log_kind_not_null TO campaign_log_kind_not_null")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT play_log_id_not_null TO campaign_log_id_not_null")
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT play_log_created_at_not_null TO campaign_log_created_at_not_null"
    )
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT play_log_body_not_null TO campaign_log_body_not_null")
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT play_log_audience_not_null TO campaign_log_audience_not_null"
    )
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT uq_play_log_op_id TO uq_campaign_log_op_id")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT pk_play_log TO pk_campaign_log")
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT fk_play_log_updated_by_user TO fk_campaign_log_updated_by_user"
    )
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT fk_play_log_created_by_user TO fk_campaign_log_created_by_user"
    )
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT fk_play_log_character_id_character TO "
        "fk_campaign_log_character_id_character"
    )
    op.execute(
        "ALTER TABLE dnd.play_log RENAME CONSTRAINT fk_play_log_campaign_id_campaign TO "
        "fk_campaign_log_campaign_id_campaign"
    )
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_play_log_speaker TO ck_campaign_log_speaker")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_play_log_recipients TO ck_campaign_log_recipients")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_play_log_payload TO ck_campaign_log_payload")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_play_log_kind TO ck_campaign_log_kind")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_play_log_body TO ck_campaign_log_body")
    op.execute("ALTER TABLE dnd.play_log RENAME CONSTRAINT ck_play_log_audience TO ck_campaign_log_audience")
    op.execute("ALTER TABLE dnd.play_log RENAME TO campaign_log")
