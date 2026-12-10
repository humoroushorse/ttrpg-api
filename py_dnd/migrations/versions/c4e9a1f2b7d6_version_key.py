"""version key.

Rows with the same version_key are versions of one entry (the 2014 and 2024 Fireball). It starts as
the slug without hyphens; the ETL can set it to tie a renamed reprint to its original. The catalog
entry view gains it so the content rules compare keys instead of slugs.

Revision ID: c4e9a1f2b7d6
Revises: 7d2f4c9a1e83
Create Date: 2026-12-07 12:00:00.000000

"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

# revision identifiers, used by Alembic.
revision: str = "c4e9a1f2b7d6"
down_revision: str | None = "7d2f4c9a1e83"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None

TABLES = (
    "spell",
    "monster",
    "dnd_class",
    "subclass",
    "species",
    "background",
    "feat",
    "item",
    "condition",
    "glossary_entry",
)

# category -> table, in the view's order
VIEW_TABLES = (
    ("class", "dnd_class"),
    ("subclass", "subclass"),
    ("species", "species"),
    ("background", "background"),
    ("feat", "feat"),
    ("spell", "spell"),
    ("item", "item"),
)


def _view_sql(create: str, columns: str) -> str:
    selects = "\nUNION ALL\n".join(
        f"SELECT '{category}'::text AS category, {columns} FROM dnd.{table}" for category, table in VIEW_TABLES
    )
    return f"{create} dnd.catalog_entry AS\n{selects};"


VIEW_COLUMNS = "id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id"


def upgrade() -> None:
    """Database migration: upgrade."""
    for table in TABLES:
        op.add_column(table, sa.Column("version_key", sa.String(), nullable=True), schema="dnd")
        op.execute(f"UPDATE dnd.{table} SET version_key = replace(slug, '-', '')")
        op.alter_column(table, "version_key", nullable=False, schema="dnd")
        op.create_index(op.f(f"ix_dnd_{table}_version_key"), table, ["version_key"], unique=False, schema="dnd")
    # a view can gain columns at the end in place
    op.execute(_view_sql("CREATE OR REPLACE VIEW", f"{VIEW_COLUMNS}, version_key"))


def downgrade() -> None:
    """Database migration: downgrade."""
    # a view can't lose a column in place
    op.execute("DROP VIEW dnd.catalog_entry")
    op.execute(_view_sql("CREATE VIEW", VIEW_COLUMNS))
    for table in TABLES:
        op.drop_index(op.f(f"ix_dnd_{table}_version_key"), table_name=table, schema="dnd")
        op.drop_column(table, "version_key", schema="dnd")
