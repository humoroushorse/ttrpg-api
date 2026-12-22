"""campaign log.

The campaign's log (docs/vtt/lld-dnd.md, "Campaign log"): chat, whispers and what happens in play, each entry to its
audience. Entries made in a fight carry its encounter and go when it ends; private ones and old ones are trimmed by
go_dnd's daily job. campaign_member.roll_share is who each member's rolls go to.

Revision ID: 4f1a7c3e9b52
Revises: 2e9b6c4d8f17
Create Date: 2026-12-17 20:00:00.000000

"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects import postgresql

# revision identifiers, used by Alembic.
revision: str = "4f1a7c3e9b52"
down_revision: str | None = "2e9b6c4d8f17"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None

PRIVATE = "audience IN ('self', 'self_dms', 'users')"


def upgrade() -> None:
    op.add_column(
        "campaign_member",
        sa.Column("roll_share", sa.String(), server_default="everyone", nullable=False),
        schema="dnd",
    )
    op.create_check_constraint(
        op.f("ck_campaign_member_roll_share"),
        "campaign_member",
        "roll_share IN ('everyone', 'dms', 'self')",
        schema="dnd",
    )
    op.create_table(
        "campaign_log",
        sa.Column("id", sa.Uuid(), server_default=sa.text("uuidv7()"), nullable=False),
        sa.Column("campaign_id", sa.Uuid(), nullable=False),
        sa.Column("kind", sa.String(), nullable=False),
        sa.Column("encounter_id", sa.Uuid(), nullable=True),
        sa.Column("audience", sa.String(), server_default="all", nullable=False),
        sa.Column("recipients", postgresql.ARRAY(sa.Uuid()), server_default=sa.text("'{}'::uuid[]"), nullable=False),
        sa.Column("character_id", sa.Uuid(), nullable=True),
        sa.Column("speaker", sa.String(), nullable=False),
        sa.Column("body", sa.String(), server_default="", nullable=False),
        sa.Column("payload", postgresql.JSONB(), server_default=sa.text("'{}'::jsonb"), nullable=False),
        sa.Column("edited_at", sa.DateTime(timezone=True), nullable=True),
        sa.Column("op_id", sa.Uuid(), nullable=True),
        sa.Column("created_at", sa.DateTime(timezone=True), server_default=sa.text("now()"), nullable=False),
        sa.Column("created_by", sa.Uuid(), nullable=True),
        sa.Column("updated_at", sa.DateTime(timezone=True), server_default=sa.text("now()"), nullable=False),
        sa.Column("updated_by", sa.Uuid(), nullable=True),
        sa.CheckConstraint(
            "kind IN ('chat', 'rolls', 'spells', 'items', 'rest_time')", name=op.f("ck_campaign_log_kind")
        ),
        sa.CheckConstraint(
            "audience IN ('all', 'dms', 'self', 'self_dms', 'users')", name=op.f("ck_campaign_log_audience")
        ),
        sa.CheckConstraint(
            "(audience = 'users') = (cardinality(recipients) > 0)", name=op.f("ck_campaign_log_recipients")
        ),
        sa.CheckConstraint("char_length(speaker) BETWEEN 1 AND 200", name=op.f("ck_campaign_log_speaker")),
        sa.CheckConstraint("char_length(body) <= 2000", name=op.f("ck_campaign_log_body")),
        sa.CheckConstraint("jsonb_typeof(payload) = 'object'", name=op.f("ck_campaign_log_payload")),
        sa.ForeignKeyConstraint(
            ["campaign_id"], ["dnd.campaign.id"], name=op.f("fk_campaign_log_campaign_id_campaign"), ondelete="CASCADE"
        ),
        sa.ForeignKeyConstraint(
            ["character_id"],
            ["dnd.character.id"],
            name=op.f("fk_campaign_log_character_id_character"),
            ondelete="SET NULL",
        ),
        sa.ForeignKeyConstraint(
            ["created_by"], ["dnd.user.id"], name=op.f("fk_campaign_log_created_by_user"), ondelete="SET NULL"
        ),
        sa.ForeignKeyConstraint(
            ["updated_by"], ["dnd.user.id"], name=op.f("fk_campaign_log_updated_by_user"), ondelete="SET NULL"
        ),
        sa.PrimaryKeyConstraint("id", name=op.f("pk_campaign_log")),
        sa.UniqueConstraint("op_id", name=op.f("uq_campaign_log_op_id")),
        schema="dnd",
    )
    op.create_index(
        "ix_dnd_campaign_log_campaign_id_id", "campaign_log", ["campaign_id", "id"], unique=False, schema="dnd"
    )
    op.create_index(
        "ix_dnd_campaign_log_encounter_id",
        "campaign_log",
        ["encounter_id"],
        unique=False,
        schema="dnd",
        postgresql_where=sa.text("encounter_id IS NOT NULL"),
    )
    op.create_index("ix_dnd_campaign_log_created_at", "campaign_log", ["created_at"], unique=False, schema="dnd")
    op.create_index(
        "ix_dnd_campaign_log_private_created_at",
        "campaign_log",
        ["created_at"],
        unique=False,
        schema="dnd",
        postgresql_where=sa.text(PRIVATE),
    )
    op.create_index(
        "ix_dnd_campaign_log_created_by_created_at",
        "campaign_log",
        ["created_by", "created_at"],
        unique=False,
        schema="dnd",
    )
    op.create_index(op.f("ix_dnd_campaign_log_updated_at"), "campaign_log", ["updated_at"], unique=False, schema="dnd")


def downgrade() -> None:
    op.drop_index(op.f("ix_dnd_campaign_log_updated_at"), table_name="campaign_log", schema="dnd")
    op.drop_index("ix_dnd_campaign_log_created_by_created_at", table_name="campaign_log", schema="dnd")
    op.drop_index("ix_dnd_campaign_log_private_created_at", table_name="campaign_log", schema="dnd")
    op.drop_index("ix_dnd_campaign_log_created_at", table_name="campaign_log", schema="dnd")
    op.drop_index("ix_dnd_campaign_log_encounter_id", table_name="campaign_log", schema="dnd")
    op.drop_index("ix_dnd_campaign_log_campaign_id_id", table_name="campaign_log", schema="dnd")
    op.drop_table("campaign_log", schema="dnd")
    op.drop_constraint(op.f("ck_campaign_member_roll_share"), "campaign_member", schema="dnd", type_="check")
    op.drop_column("campaign_member", "roll_share", schema="dnd")
