"""character play.

A character's own play settings, used when it has no campaign (in one, the campaign's settings.play decide):
{"dice": "app" | "players"}, who rolls its dice, shown on the sheet as "The app rolls" / "I roll real dice". The same
shape as a campaign's settings.play; empty means the defaults (the app rolls).

Revision ID: e2a7c5d9f1b4
Revises: d4e8a1b6c9f3
Create Date: 2026-12-25 12:00:00.000000

"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects import postgresql

# revision identifiers, used by Alembic.
revision: str = "e2a7c5d9f1b4"
down_revision: str | None = "d4e8a1b6c9f3"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None

# go_dnd's mirror is migrations/000020_character_play; the statements are the same.


def upgrade() -> None:
    op.add_column(
        "character",
        sa.Column("play", postgresql.JSONB(), server_default=sa.text("'{}'::jsonb"), nullable=False),
        schema="dnd",
    )


def downgrade() -> None:
    op.drop_column("character", "play", schema="dnd")
