"""spell effects.

dnd.spell.effects: the ETL's effect atoms for a spell, as feats, conditions and items have (Bless: roll_bonus 1d4 on
attack and saving_throw). Empty for a spell that changes no numbers.

Revision ID: 9c2f4e7a1d35
Revises: 8b3e6d1f0a24
Create Date: 2026-12-24 12:00:00.000000

"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects import postgresql

# revision identifiers, used by Alembic.
revision: str = "9c2f4e7a1d35"
down_revision: str | None = "8b3e6d1f0a24"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.add_column(
        "spell",
        sa.Column("effects", postgresql.JSONB(), server_default=sa.text("'[]'::jsonb"), nullable=False),
        schema="dnd",
    )


def downgrade() -> None:
    op.drop_column("spell", "effects", schema="dnd")
