"""monster.

The monster catalog: stat blocks the table places as tokens (SRD ones only, is_srd).

Revision ID: 7d2f4c9a1e83
Revises: 1bd38fdceea4
Create Date: 2026-12-05 12:00:00.000000
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects import postgresql

# revision identifiers, used by Alembic.
revision: str = "7d2f4c9a1e83"
down_revision: str | None = "1bd38fdceea4"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    """Database migration: upgrade."""
    op.create_table(
        "monster",
        sa.Column("size", postgresql.ARRAY(sa.Text()), server_default=sa.text("'{}'"), nullable=False),
        sa.Column("creature_type", sa.String(), nullable=False),
        sa.Column("creature_subtypes", postgresql.ARRAY(sa.Text()), server_default=sa.text("'{}'"), nullable=False),
        sa.Column("alignment", sa.String(), nullable=True),
        sa.Column("armor_class", sa.Integer(), nullable=True),
        sa.Column("armor_class_text", sa.String(), nullable=True),
        sa.Column("hit_points", sa.Integer(), nullable=True),
        sa.Column("hit_points_text", sa.String(), nullable=True),
        sa.Column("hit_dice", sa.String(), nullable=True),
        sa.Column("challenge_rating", sa.String(), nullable=True),
        sa.Column("xp", sa.Integer(), nullable=True),
        sa.Column("proficiency_bonus", sa.Integer(), nullable=True),
        sa.Column("initiative_bonus", sa.Integer(), nullable=True),
        sa.Column("initiative_score", sa.Integer(), nullable=True),
        sa.Column("passive_perception", sa.Integer(), nullable=True),
        sa.Column("token_url", sa.String(), nullable=True),
        sa.Column("is_summon", sa.Boolean(), server_default="false", nullable=False),
        sa.Column("is_srd", sa.Boolean(), server_default="false", nullable=False),
        sa.Column("stat_block", postgresql.JSONB(astext_type=sa.Text()), server_default=sa.text("'{}'::jsonb"), nullable=False),
        sa.Column("id", sa.Uuid(), server_default=sa.text("uuidv7()"), nullable=False),
        sa.Column("source_id", sa.Uuid(), nullable=False),
        sa.Column("slug", sa.String(), nullable=False),
        sa.Column("name", sa.String(), nullable=False),
        sa.Column("dnd_version", sa.String(), nullable=False),
        sa.Column("dnd_version_year", sa.Integer(), nullable=False),
        sa.Column("is_unearthed_arcana", sa.Boolean(), server_default="false", nullable=False),
        sa.Column("is_homebrew", sa.Boolean(), server_default="false", nullable=False),
        sa.Column("marks", postgresql.ARRAY(sa.Text()), server_default=sa.text("'{}'"), nullable=False),
        sa.Column("description", sa.String(), nullable=False),
        sa.Column("created_at", sa.DateTime(timezone=True), server_default=sa.text("now()"), nullable=False),
        sa.Column("created_by", sa.Uuid(), nullable=True),
        sa.Column("updated_at", sa.DateTime(timezone=True), server_default=sa.text("now()"), nullable=False),
        sa.Column("updated_by", sa.Uuid(), nullable=True),
        sa.Column("deleted_at", sa.DateTime(timezone=True), nullable=True),
        sa.Column("deleted_by", sa.Uuid(), nullable=True),
        sa.ForeignKeyConstraint(["created_by"], ["dnd.user.id"], name=op.f("fk_monster_created_by_user"), ondelete="SET NULL"),
        sa.ForeignKeyConstraint(["deleted_by"], ["dnd.user.id"], name=op.f("fk_monster_deleted_by_user"), ondelete="SET NULL"),
        sa.ForeignKeyConstraint(["source_id"], ["dnd.source.id"], name=op.f("fk_monster_source_id_source")),
        sa.ForeignKeyConstraint(["updated_by"], ["dnd.user.id"], name=op.f("fk_monster_updated_by_user"), ondelete="SET NULL"),
        sa.PrimaryKeyConstraint("id", name=op.f("pk_monster")),
        sa.UniqueConstraint("source_id", "slug", name="uq_monster_source_id_slug"),
        schema="dnd",
    )
    op.create_index(
        "ix_dnd_monster_deleted_at",
        "monster",
        ["deleted_at"],
        unique=False,
        schema="dnd",
        postgresql_where=sa.text("deleted_at IS NOT NULL"),
    )
    op.create_index(op.f("ix_dnd_monster_updated_at"), "monster", ["updated_at"], unique=False, schema="dnd")


def downgrade() -> None:
    """Database migration: downgrade."""
    op.drop_index(op.f("ix_dnd_monster_updated_at"), table_name="monster", schema="dnd")
    op.drop_index("ix_dnd_monster_deleted_at", table_name="monster", schema="dnd", postgresql_where=sa.text("deleted_at IS NOT NULL"))
    op.drop_table("monster", schema="dnd")
