"""group inventory and play state.

The party's stash (campaign_item, campaign.currency) and the campaign's change log (campaign_change); an item's
charges used, and the DMs' pinned, quest and holder_hidden flags on character_item; and the game in progress, which
go_dnd kept in its own schema until now: campaign_character_state (was dnd_vtt.character_state) and active_spell
(was dnd_vtt.active_spell, less what's the table's). go_dnd's vtt migration 000026 copies their rows here and drops
the old tables, so run this first (docs/vtt/lld-dnd.md, "Group inventory").

Revision ID: d858510cb834
Revises: 5a8d3e6f1c42
Create Date: 2026-12-13 20:00:00.000000
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects import postgresql

# revision identifiers, used by Alembic.
revision: str = "d858510cb834"
down_revision: str | None = "5a8d3e6f1c42"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None

EMPTY_OBJECT = sa.text("'{}'::jsonb")


def _audit() -> list[sa.Column]:
    return [
        sa.Column("created_at", sa.DateTime(timezone=True), server_default=sa.text("now()"), nullable=False),
        sa.Column("created_by", sa.Uuid(), nullable=True),
        sa.Column("updated_at", sa.DateTime(timezone=True), server_default=sa.text("now()"), nullable=False),
        sa.Column("updated_by", sa.Uuid(), nullable=True),
    ]


def _audit_keys(table: str) -> list[sa.ForeignKeyConstraint]:
    return [
        sa.ForeignKeyConstraint(
            ["created_by"], ["dnd.user.id"], name=op.f(f"fk_{table}_created_by_user"), ondelete="SET NULL"
        ),
        sa.ForeignKeyConstraint(
            ["updated_by"], ["dnd.user.id"], name=op.f(f"fk_{table}_updated_by_user"), ondelete="SET NULL"
        ),
    ]


def upgrade() -> None:
    op.add_column(
        "campaign",
        sa.Column("currency", postgresql.JSONB(), server_default=EMPTY_OBJECT, nullable=False),
        schema="dnd",
    )

    op.add_column(
        "character_item",
        sa.Column("charges_used", sa.SmallInteger(), server_default="0", nullable=False),
        schema="dnd",
    )
    op.add_column(
        "character_item", sa.Column("pinned", sa.Boolean(), server_default="false", nullable=False), schema="dnd"
    )
    op.add_column(
        "character_item", sa.Column("quest", sa.Boolean(), server_default="false", nullable=False), schema="dnd"
    )
    op.add_column(
        "character_item",
        sa.Column("holder_hidden", sa.Boolean(), server_default="false", nullable=False),
        schema="dnd",
    )
    op.create_check_constraint(
        op.f("ck_character_item_charges_used"), "character_item", "charges_used BETWEEN 0 AND 100", schema="dnd"
    )

    op.create_table(
        "campaign_item",
        sa.Column("id", sa.Uuid(), server_default=sa.text("uuidv7()"), nullable=False),
        sa.Column("campaign_id", sa.Uuid(), nullable=False),
        sa.Column("item_id", sa.Uuid(), nullable=True),
        sa.Column("custom_name", sa.String(), nullable=True),
        sa.Column("custom_description", sa.String(), nullable=True),
        sa.Column("quantity", sa.Integer(), server_default="1", nullable=False),
        sa.Column("note", sa.String(), nullable=True),
        sa.Column("charges_used", sa.SmallInteger(), server_default="0", nullable=False),
        sa.Column("quest", sa.Boolean(), server_default="false", nullable=False),
        sa.Column("holder_hidden", sa.Boolean(), server_default="false", nullable=False),
        *_audit(),
        sa.CheckConstraint(
            "item_id IS NOT NULL OR custom_name IS NOT NULL", name=op.f("ck_campaign_item_item_or_custom")
        ),
        sa.CheckConstraint("quantity >= 1", name=op.f("ck_campaign_item_quantity")),
        sa.CheckConstraint("charges_used BETWEEN 0 AND 100", name=op.f("ck_campaign_item_charges_used")),
        sa.ForeignKeyConstraint(
            ["campaign_id"],
            ["dnd.campaign.id"],
            name=op.f("fk_campaign_item_campaign_id_campaign"),
            ondelete="CASCADE",
        ),
        sa.ForeignKeyConstraint(["item_id"], ["dnd.item.id"], name=op.f("fk_campaign_item_item_id_item")),
        *_audit_keys("campaign_item"),
        sa.PrimaryKeyConstraint("id", name=op.f("pk_campaign_item")),
        schema="dnd",
    )
    op.create_index("ix_dnd_campaign_item_campaign_id", "campaign_item", ["campaign_id"], unique=False, schema="dnd")
    op.create_index(
        op.f("ix_dnd_campaign_item_updated_at"), "campaign_item", ["updated_at"], unique=False, schema="dnd"
    )

    op.create_table(
        "campaign_change",
        sa.Column("id", sa.Uuid(), server_default=sa.text("uuidv7()"), nullable=False),
        sa.Column("campaign_id", sa.Uuid(), nullable=False),
        sa.Column("created_at", sa.DateTime(timezone=True), server_default=sa.text("now()"), nullable=False),
        sa.Column("created_by", sa.Uuid(), nullable=True),
        sa.Column("action", sa.String(), nullable=False),
        sa.Column("entity", sa.String(), nullable=True),
        sa.Column("entity_id", sa.Uuid(), nullable=True),
        sa.Column("before", postgresql.JSONB(), nullable=True),
        sa.Column("after", postgresql.JSONB(), nullable=True),
        sa.Column("note", sa.String(), nullable=True),
        sa.Column("op_id", sa.Uuid(), nullable=True),
        sa.ForeignKeyConstraint(
            ["campaign_id"],
            ["dnd.campaign.id"],
            name=op.f("fk_campaign_change_campaign_id_campaign"),
            ondelete="CASCADE",
        ),
        sa.ForeignKeyConstraint(
            ["created_by"], ["dnd.user.id"], name=op.f("fk_campaign_change_created_by_user"), ondelete="SET NULL"
        ),
        sa.PrimaryKeyConstraint("id", name=op.f("pk_campaign_change")),
        sa.UniqueConstraint("op_id", name=op.f("uq_campaign_change_op_id")),
        schema="dnd",
    )
    op.create_index(
        "ix_dnd_campaign_change_campaign_id_created_at",
        "campaign_change",
        ["campaign_id", "created_at"],
        unique=False,
        schema="dnd",
    )

    op.create_table(
        "campaign_character_state",
        sa.Column("campaign_id", sa.Uuid(), nullable=False),
        sa.Column("character_id", sa.Uuid(), nullable=False),
        sa.Column("hp_current", sa.Integer(), nullable=True),
        sa.Column("hp_max", sa.Integer(), nullable=True),
        sa.Column("hp_temp", sa.Integer(), server_default="0", nullable=False),
        sa.Column("armor_class", sa.Integer(), nullable=True),
        sa.Column("effects", postgresql.JSONB(), server_default=sa.text("'[]'::jsonb"), nullable=False),
        sa.Column("exhaustion", sa.SmallInteger(), server_default="0", nullable=False),
        sa.Column("death_successes", sa.SmallInteger(), server_default="0", nullable=False),
        sa.Column("death_failures", sa.SmallInteger(), server_default="0", nullable=False),
        sa.Column("concentrating_on", sa.String(), nullable=True),
        sa.Column(
            "slots_used",
            postgresql.ARRAY(sa.SmallInteger()),
            server_default=sa.text("'{}'::smallint[]"),
            nullable=False,
        ),
        sa.Column("pact_slots_used", sa.SmallInteger(), server_default="0", nullable=False),
        sa.Column("uses_used", postgresql.JSONB(), server_default=EMPTY_OBJECT, nullable=False),
        *_audit(),
        sa.CheckConstraint(
            "hp_current >= 0 AND hp_max >= 1 AND hp_temp >= 0 AND armor_class >= 0",
            name=op.f("ck_campaign_character_state_hp"),
        ),
        sa.CheckConstraint("jsonb_typeof(effects) = 'array'", name=op.f("ck_campaign_character_state_effects")),
        sa.CheckConstraint("exhaustion BETWEEN 0 AND 6", name=op.f("ck_campaign_character_state_exhaustion")),
        sa.CheckConstraint(
            "death_successes BETWEEN 0 AND 3 AND death_failures BETWEEN 0 AND 3",
            name=op.f("ck_campaign_character_state_death_saves"),
        ),
        sa.CheckConstraint(
            "cardinality(slots_used) <= 9 AND pact_slots_used >= 0", name=op.f("ck_campaign_character_state_slots")
        ),
        sa.CheckConstraint("jsonb_typeof(uses_used) = 'object'", name=op.f("ck_campaign_character_state_uses")),
        sa.ForeignKeyConstraint(
            ["campaign_id", "character_id"],
            ["dnd.campaign_character.campaign_id", "dnd.campaign_character.character_id"],
            name="fk_campaign_character_state_campaign_id_campaign_character",
            ondelete="CASCADE",
        ),
        *_audit_keys("campaign_character_state"),
        sa.PrimaryKeyConstraint("campaign_id", "character_id", name=op.f("pk_campaign_character_state")),
        schema="dnd",
    )
    op.create_index(
        "ix_dnd_campaign_character_state_effects",
        "campaign_character_state",
        ["effects"],
        unique=False,
        schema="dnd",
        postgresql_using="gin",
        postgresql_ops={"effects": "jsonb_path_ops"},
        postgresql_where=sa.text("effects <> '[]'::jsonb"),
    )
    op.create_index(
        op.f("ix_dnd_campaign_character_state_updated_at"),
        "campaign_character_state",
        ["updated_at"],
        unique=False,
        schema="dnd",
    )

    op.create_table(
        "active_spell",
        sa.Column("id", sa.Uuid(), server_default=sa.text("uuidv7()"), nullable=False),
        sa.Column("campaign_id", sa.Uuid(), nullable=False),
        sa.Column("character_id", sa.Uuid(), nullable=False),
        sa.Column("spell_id", sa.Uuid(), nullable=True),
        sa.Column("spell_name", sa.String(), nullable=False),
        sa.Column("level", sa.SmallInteger(), nullable=False),
        sa.Column("slot", sa.String(), nullable=False),
        sa.Column("concentration", sa.Boolean(), server_default="false", nullable=False),
        sa.Column("duration", postgresql.JSONB(), nullable=True),
        sa.Column("rounds_left", sa.Integer(), nullable=True),
        *_audit(),
        sa.CheckConstraint("level BETWEEN 0 AND 9", name=op.f("ck_active_spell_level")),
        sa.CheckConstraint("slot IN ('slot', 'pact', 'none')", name=op.f("ck_active_spell_slot")),
        sa.CheckConstraint("char_length(spell_name) BETWEEN 1 AND 200", name=op.f("ck_active_spell_spell_name")),
        sa.ForeignKeyConstraint(
            ["campaign_id", "character_id"],
            ["dnd.campaign_character.campaign_id", "dnd.campaign_character.character_id"],
            name="fk_active_spell_campaign_id_campaign_character",
            ondelete="CASCADE",
        ),
        sa.ForeignKeyConstraint(
            ["spell_id"], ["dnd.spell.id"], name=op.f("fk_active_spell_spell_id_spell"), ondelete="SET NULL"
        ),
        *_audit_keys("active_spell"),
        sa.PrimaryKeyConstraint("id", name=op.f("pk_active_spell")),
        sa.UniqueConstraint("campaign_id", "id", name="uq_active_spell_campaign_id_id"),
        schema="dnd",
    )
    op.create_index(
        "ix_dnd_active_spell_campaign_id_character_id",
        "active_spell",
        ["campaign_id", "character_id"],
        unique=False,
        schema="dnd",
    )
    op.create_index(op.f("ix_dnd_active_spell_updated_at"), "active_spell", ["updated_at"], unique=False, schema="dnd")


def downgrade() -> None:
    # go_dnd's vtt migration 000026 must be rolled back first: it moves the rows back and repoints the table's areas
    op.drop_table("active_spell", schema="dnd")
    op.drop_table("campaign_character_state", schema="dnd")
    op.drop_table("campaign_change", schema="dnd")
    op.drop_table("campaign_item", schema="dnd")
    op.drop_constraint(op.f("ck_character_item_charges_used"), "character_item", schema="dnd", type_="check")
    for column in ("holder_hidden", "quest", "pinned", "charges_used"):
        op.drop_column("character_item", column, schema="dnd")
    op.drop_column("campaign", "currency", schema="dnd")
