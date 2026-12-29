"""concentration on active_spell.

A caster's concentration is its one active_spell row with concentration (a partial unique index), so
character_state.concentrating_on goes. Before the index: a caster with two concentration rows keeps the newer, and
a concentration with no row (started by an effect, not a cast) gets one, cast with no slot at level 0. go_dnd's
dnd_vtt migration 000032 gives a campaign's new rows their part on the table.

Revision ID: c5e8b3a1d7f2
Revises: a9c4e7b2d5f8
Create Date: 2026-12-27 12:00:00.000000
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

# revision identifiers, used by Alembic.
revision: str = "c5e8b3a1d7f2"
down_revision: str | None = "a9c4e7b2d5f8"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None

# go_dnd's mirror is migrations/000023_concentration_on_active_spell; the statements are the same.


def upgrade() -> None:
    op.execute(
        """
        DELETE FROM dnd.active_spell s
        USING dnd.active_spell newer
        WHERE s.concentration AND newer.concentration AND newer.character_id = s.character_id
            AND (newer.created_at, newer.id) > (s.created_at, s.id)
        """
    )
    op.execute(
        """
        INSERT INTO dnd.active_spell (campaign_id, character_id, spell_name, level, slot, concentration)
        SELECT cc.campaign_id, cs.character_id, left(cs.concentrating_on, 200), 0, 'none', true
        FROM dnd.character_state cs
        LEFT JOIN dnd.campaign_character cc ON cc.character_id = cs.character_id
        WHERE cs.concentrating_on IS NOT NULL AND cs.concentrating_on <> ''
            AND NOT EXISTS (
                SELECT 1 FROM dnd.active_spell a WHERE a.character_id = cs.character_id AND a.concentration
            )
        """
    )
    op.create_index(
        "uq_dnd_active_spell_concentration",
        "active_spell",
        ["character_id"],
        unique=True,
        schema="dnd",
        postgresql_where=sa.text("concentration"),
    )
    op.drop_column("character_state", "concentrating_on", schema="dnd")


def downgrade() -> None:
    op.add_column("character_state", sa.Column("concentrating_on", sa.String(), nullable=True), schema="dnd")
    op.execute(
        """
        UPDATE dnd.character_state cs SET concentrating_on = a.spell_name
        FROM dnd.active_spell a
        WHERE a.character_id = cs.character_id AND a.concentration
        """
    )
    op.drop_index("uq_dnd_active_spell_concentration", table_name="active_spell", schema="dnd")
