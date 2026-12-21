"""item recharge pending.

An inventory item the campaign's clock went past the recharge time of, while its players roll their own dice: the
recharge waits for their roll (docs/vtt/lld-dnd.md, "Items at the table").

Revision ID: 2e9b6c4d8f17
Revises: 7c41e2b9d0a5
Create Date: 2026-12-16 20:00:00.000000
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

# revision identifiers, used by Alembic.
revision: str = "2e9b6c4d8f17"
down_revision: str | None = "7c41e2b9d0a5"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.add_column(
        "character_item",
        sa.Column("recharge_pending", sa.Boolean(), server_default="false", nullable=False),
        schema="dnd",
    )


def downgrade() -> None:
    op.drop_column("character_item", "recharge_pending", schema="dnd")
