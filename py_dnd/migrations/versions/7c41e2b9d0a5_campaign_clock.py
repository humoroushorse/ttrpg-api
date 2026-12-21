"""campaign clock.

The campaign's time in its world (docs/vtt/lld-dnd.md, "Clock"): the day and the time of day, shared by every table
of the campaign. The parts of the day live in campaign.settings.play.

Revision ID: 7c41e2b9d0a5
Revises: d858510cb834
Create Date: 2026-12-15 20:00:00.000000
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

# revision identifiers, used by Alembic.
revision: str = "7c41e2b9d0a5"
down_revision: str | None = "d858510cb834"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.create_table(
        "campaign_clock",
        sa.Column("campaign_id", sa.Uuid(), nullable=False),
        sa.Column("day", sa.Integer(), server_default="1", nullable=False),
        sa.Column("minute", sa.SmallInteger(), server_default="420", nullable=False),
        sa.Column("exact", sa.Boolean(), server_default="false", nullable=False),
        sa.Column("created_at", sa.DateTime(timezone=True), server_default=sa.text("now()"), nullable=False),
        sa.Column("created_by", sa.Uuid(), nullable=True),
        sa.Column("updated_at", sa.DateTime(timezone=True), server_default=sa.text("now()"), nullable=False),
        sa.Column("updated_by", sa.Uuid(), nullable=True),
        sa.CheckConstraint("day BETWEEN 1 AND 100000", name=op.f("ck_campaign_clock_day")),
        sa.CheckConstraint("minute BETWEEN 0 AND 1439 AND minute % 15 = 0", name=op.f("ck_campaign_clock_minute")),
        sa.ForeignKeyConstraint(
            ["campaign_id"],
            ["dnd.campaign.id"],
            name=op.f("fk_campaign_clock_campaign_id_campaign"),
            ondelete="CASCADE",
        ),
        sa.ForeignKeyConstraint(
            ["created_by"], ["dnd.user.id"], name=op.f("fk_campaign_clock_created_by_user"), ondelete="SET NULL"
        ),
        sa.ForeignKeyConstraint(
            ["updated_by"], ["dnd.user.id"], name=op.f("fk_campaign_clock_updated_by_user"), ondelete="SET NULL"
        ),
        sa.PrimaryKeyConstraint("campaign_id", name=op.f("pk_campaign_clock")),
        schema="dnd",
    )
    op.create_index(
        op.f("ix_dnd_campaign_clock_updated_at"), "campaign_clock", ["updated_at"], unique=False, schema="dnd"
    )


def downgrade() -> None:
    op.drop_index(op.f("ix_dnd_campaign_clock_updated_at"), table_name="campaign_clock", schema="dnd")
    op.drop_table("campaign_clock", schema="dnd")
