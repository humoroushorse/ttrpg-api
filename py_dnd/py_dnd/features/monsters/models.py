"""SQLAlchemy Table: monster (stat block) definition."""

from typing import Any

from sqlalchemy import text
from sqlalchemy.orm import Mapped, mapped_column

from py_dnd.database.base_class import DndSchemaBase
from py_dnd.features.catalog.models import MixinCatalogEntry, catalog_table_args
from py_dnd.shared.models import MixinBookeeping, MixinSoftDelete


class Monster(MixinCatalogEntry, MixinBookeeping, MixinSoftDelete, DndSchemaBase):
    """A stat block. Columns hold what's filtered, sorted or copied onto a token; ``stat_block`` the rest."""

    __tablename__ = "monster"
    __table_args__ = catalog_table_args("monster")

    # "Small or Medium" stat blocks list both
    size: Mapped[list[str]] = mapped_column(server_default=text("'{}'"), nullable=False)
    creature_type: Mapped[str] = mapped_column(nullable=False)
    creature_subtypes: Mapped[list[str]] = mapped_column(server_default=text("'{}'"), nullable=False)
    alignment: Mapped[str | None] = mapped_column(nullable=True)
    # null when it's a formula ("13 + the spell's level"), which armor_class_text then holds
    armor_class: Mapped[int | None] = mapped_column(nullable=True)
    armor_class_text: Mapped[str | None] = mapped_column(nullable=True)
    hit_points: Mapped[int | None] = mapped_column(nullable=True)
    hit_points_text: Mapped[str | None] = mapped_column(nullable=True)
    hit_dice: Mapped[str | None] = mapped_column(nullable=True)
    challenge_rating: Mapped[str | None] = mapped_column(nullable=True)
    # sorts by challenge rating
    xp: Mapped[int | None] = mapped_column(nullable=True)
    proficiency_bonus: Mapped[int | None] = mapped_column(nullable=True)
    initiative_bonus: Mapped[int | None] = mapped_column(nullable=True)
    initiative_score: Mapped[int | None] = mapped_column(nullable=True)
    passive_perception: Mapped[int | None] = mapped_column(nullable=True)
    token_url: Mapped[str | None] = mapped_column(nullable=True)
    # a spell's own stat block (Construct Spirit), not a bestiary entry
    is_summon: Mapped[bool] = mapped_column(server_default="false", nullable=False)
    # in the SRD (CC-BY-4.0): the only monsters the table places, as the rest aren't ours to publish
    is_srd: Mapped[bool] = mapped_column(server_default="false", nullable=False)
    # STAT_BLOCK_KEYS in schemas.py
    stat_block: Mapped[dict[str, Any]] = mapped_column(server_default=text("'{}'::jsonb"), nullable=False)
