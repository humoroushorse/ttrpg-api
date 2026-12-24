"""character always on.

dnd.character_always_on: the at-will spells switched on for a character (Guidance, True Strike, Shillelagh), on every
roll and attack they fit until switched off. The character's own, in or out of a campaign.

Revision ID: b5e1a9c3d7f2
Revises: 9c2f4e7a1d35
Create Date: 2026-12-26 12:00:00.000000

"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

# revision identifiers, used by Alembic.
revision: str = "b5e1a9c3d7f2"
down_revision: str | None = "9c2f4e7a1d35"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.create_table(
        "character_always_on",
        sa.Column("character_id", sa.Uuid(), nullable=False),
        sa.Column("spell_id", sa.Uuid(), nullable=False),
        sa.Column("created_at", sa.DateTime(timezone=True), server_default=sa.text("now()"), nullable=False),
        sa.Column("created_by", sa.Uuid(), nullable=True),
        sa.Column("updated_at", sa.DateTime(timezone=True), server_default=sa.text("now()"), nullable=False),
        sa.Column("updated_by", sa.Uuid(), nullable=True),
        sa.ForeignKeyConstraint(
            ["character_id"],
            ["dnd.character.id"],
            name=op.f("fk_character_always_on_character_id_character"),
            ondelete="CASCADE",
        ),
        sa.ForeignKeyConstraint(
            ["created_by"], ["dnd.user.id"], name=op.f("fk_character_always_on_created_by_user"), ondelete="SET NULL"
        ),
        sa.ForeignKeyConstraint(["spell_id"], ["dnd.spell.id"], name=op.f("fk_character_always_on_spell_id_spell")),
        sa.ForeignKeyConstraint(
            ["updated_by"], ["dnd.user.id"], name=op.f("fk_character_always_on_updated_by_user"), ondelete="SET NULL"
        ),
        sa.PrimaryKeyConstraint("character_id", "spell_id", name=op.f("pk_character_always_on")),
        schema="dnd",
    )
    op.create_index(
        op.f("ix_dnd_character_always_on_updated_at"), "character_always_on", ["updated_at"], unique=False, schema="dnd"
    )


def downgrade() -> None:
    op.drop_index(op.f("ix_dnd_character_always_on_updated_at"), table_name="character_always_on", schema="dnd")
    op.drop_table("character_always_on", schema="dnd")
