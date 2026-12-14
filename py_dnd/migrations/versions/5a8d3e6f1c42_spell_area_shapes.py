"""spell area shapes.

dnd.spell.area_shapes: every shape of the spell's areas (vtt.modes[*].areas.options[*].shape), as written,
for the VTT's Spells tab and the catalog's filter. One CASE per shape, as a generated column can't take a
subquery or a set-returning function; a shape added to the vtt schema needs the column made again.

Revision ID: 5a8d3e6f1c42
Revises: c4e9a1f2b7d6
Create Date: 2026-12-10 18:00:00.000000

"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects import postgresql

# revision identifiers, used by Alembic.
revision: str = "5a8d3e6f1c42"
down_revision: str | None = "c4e9a1f2b7d6"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None

# frozen here: py_dnd.features.spells.models builds the same from AREA_SHAPES
AREA_SHAPES_SQL = """array_remove(ARRAY[
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "sphere")' THEN 'sphere' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "emanation")' THEN 'emanation' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "cube")' THEN 'cube' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "cone")' THEN 'cone' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "line")' THEN 'line' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "cylinder")' THEN 'cylinder' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "wall")' THEN 'wall' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "hemisphere")' THEN 'hemisphere' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "square")' THEN 'square' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "circle")' THEN 'circle' END
], NULL)"""


def upgrade() -> None:
    op.add_column(
        "spell",
        sa.Column(
            "area_shapes", postgresql.ARRAY(sa.Text()), sa.Computed(AREA_SHAPES_SQL, persisted=True), nullable=True
        ),
        schema="dnd",
    )


def downgrade() -> None:
    op.drop_column("spell", "area_shapes", schema="dnd")
