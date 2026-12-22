"""campaign log combat kind.

A fight's summary gets a kind of its own, combat, so the log's Combat filter shows or hides it apart from rests and
the clock (docs/vtt/lld-dnd.md, "Campaign log").

Revision ID: 8b3e6d1f0a24
Revises: 4f1a7c3e9b52
Create Date: 2026-12-22 20:00:00.000000

"""

from collections.abc import Sequence

from alembic import op

# revision identifiers, used by Alembic.
revision: str = "8b3e6d1f0a24"
down_revision: str | None = "4f1a7c3e9b52"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None

KINDS = "'chat', 'rolls', 'spells', 'items', 'rest_time'"


def upgrade() -> None:
    op.drop_constraint(op.f("ck_campaign_log_kind"), "campaign_log", schema="dnd", type_="check")
    op.create_check_constraint(
        op.f("ck_campaign_log_kind"), "campaign_log", f"kind IN ({KINDS}, 'combat')", schema="dnd"
    )


def downgrade() -> None:
    op.execute("UPDATE dnd.campaign_log SET kind = 'rest_time' WHERE kind = 'combat'")
    op.drop_constraint(op.f("ck_campaign_log_kind"), "campaign_log", schema="dnd", type_="check")
    op.create_check_constraint(op.f("ck_campaign_log_kind"), "campaign_log", f"kind IN ({KINDS})", schema="dnd")
