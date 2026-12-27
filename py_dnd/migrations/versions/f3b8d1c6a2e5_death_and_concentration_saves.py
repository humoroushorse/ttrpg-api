"""death and concentration saves.

A character's play state gets stable (three death save successes: it stays at 0 hit points and rolls no more, the
counts back to 0) and concentration_save_dc (damage while concentrating: the Constitution save waiting to be rolled,
the higher of two; null for none).

Revision ID: f3b8d1c6a2e5
Revises: e2a7c5d9f1b4
Create Date: 2026-12-25 18:00:00.000000

"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

# revision identifiers, used by Alembic.
revision: str = "f3b8d1c6a2e5"
down_revision: str | None = "e2a7c5d9f1b4"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None

# go_dnd's mirror is migrations/000021_death_and_concentration_saves; the statements are the same.


def upgrade() -> None:
    op.add_column(
        "character_state",
        sa.Column("stable", sa.Boolean(), server_default=sa.text("false"), nullable=False),
        schema="dnd",
    )
    op.add_column(
        "character_state",
        sa.Column("concentration_save_dc", sa.SmallInteger(), nullable=True),
        schema="dnd",
    )


def downgrade() -> None:
    op.drop_column("character_state", "concentration_save_dc", schema="dnd")
    op.drop_column("character_state", "stable", schema="dnd")
