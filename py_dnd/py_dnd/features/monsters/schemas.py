"""Monster schemas (see ``features/catalog/schemas.py`` for the pattern)."""

from typing import Any

from pydantic import Field, model_validator

from py_dnd.features.catalog.schemas import CatalogCreateRow, CatalogFields, CatalogRow

# The ETL's flat fields that go into stat_block. go_dnd's monster entity keeps the same list.
STAT_BLOCK_KEYS = (
    "swarm_size",
    "speed_walk",
    "speed_fly",
    "speed_swim",
    "speed_climb",
    "speed_burrow",
    "can_hover",
    "speed_notes",
    "ability_scores",
    "saving_throws",
    "skills",
    "senses",
    "languages",
    "challenge_rating_lair",
    "challenge_rating_coven",
    "proficiency_bonus_text",
    "xp_lair",
    "initiative_proficiency",
    "gear",
    "traits",
    "actions",
    "bonus_actions",
    "reactions",
    "legendary_actions",
    "legendary_action_intro",
    "legendary_action_uses",
    "legendary_action_uses_lair",
    "spellcasting",
    "damage_vulnerabilities",
    "damage_resistances",
    "damage_immunities",
    "condition_immunities",
    "environments",
    "summoned_by_spell",
    "source_page",
)


class MonsterFields(CatalogFields):
    """Every field a client writes."""

    size: list[str] = Field(default_factory=list, title="Size", description='"Small or Medium" lists both')
    creature_type: str = Field(title="Creature Type")
    creature_subtypes: list[str] = Field(default_factory=list, title="Creature Subtypes")
    alignment: str | None = Field(default=None, title="Alignment")
    armor_class: int | None = Field(default=None, title="Armor Class", description="null when it's a formula")
    armor_class_text: str | None = Field(default=None, title="Armor Class Text")
    hit_points: int | None = Field(default=None, title="Hit Points", description="the average")
    hit_points_text: str | None = Field(default=None, title="Hit Points Text")
    hit_dice: str | None = Field(default=None, title="Hit Dice", description='"3d6"')
    challenge_rating: str | None = Field(default=None, title="Challenge Rating", description='"1/4"')
    xp: int | None = Field(default=None, title="XP")
    proficiency_bonus: int | None = Field(default=None, title="Proficiency Bonus")
    initiative_bonus: int | None = Field(default=None, title="Initiative Bonus")
    initiative_score: int | None = Field(default=None, title="Initiative Score", description="10 + the bonus")
    passive_perception: int | None = Field(default=None, title="Passive Perception")
    token_url: str | None = Field(default=None, title="Token URL")
    is_summon: bool = Field(default=False, title="Is Summon", description="a spell's own stat block")
    is_srd: bool = Field(default=False, title="Is SRD", description="the only monsters the table places")
    stat_block: dict[str, Any] = Field(default_factory=dict, title="Stat Block", description="the rest of it")


class MonsterSchema(MonsterFields, CatalogRow):
    """A monster as the API returns it."""


class MonsterCreate(MonsterFields, CatalogCreateRow):
    """A new monster row (POST and the bulk upload)."""

    @model_validator(mode="before")
    @classmethod
    def _gather_stat_block(cls, data: Any) -> Any:
        """The ETL's rows are flat; a row that brings its own stat_block keeps it."""
        if not isinstance(data, dict) or "stat_block" in data:
            return data
        return {**data, "stat_block": {key: data[key] for key in STAT_BLOCK_KEYS if key in data}}
