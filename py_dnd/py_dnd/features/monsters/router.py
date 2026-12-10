"""Monster routes (see ``features/catalog/router.py`` for the list)."""

from sqlalchemy import Boolean, ColumnElement, Numeric, case, cast, func, literal, select
from sqlalchemy.dialects.postgresql import ARRAY, array
from sqlalchemy.types import Text

from py_dnd.features.catalog.router import CatalogSpec, catalog_router
from py_dnd.features.monsters.models import Monster
from py_dnd.features.monsters.schemas import MonsterCreate, MonsterFields, MonsterSchema
from py_dnd.shared.grid import ColumnKind, GridColumn

# a summoned spirit's type may be compound ("Celestial, Fey or Fiend"); filtering on Celestial finds it too
_CREATURE_TYPES = func.regexp_split_to_array(Monster.creature_type, literal(r",\s*|\s+or\s+"))


def _creature_type_in(values: list[object]) -> ColumnElement[bool]:
    return _CREATURE_TYPES.op("&&", return_type=Boolean)(cast([str(v) for v in values], ARRAY(Text)))


# a challenge rating as a number for sorting: 1/8, 1/4 and 1/2 as fractions; anything else (none) last
_CR = Monster.challenge_rating
_CR_NUMBER = case(
    (_CR.regexp_match("^[0-9]+$"), cast(_CR, Numeric)),
    (
        _CR.regexp_match("^[0-9]+/[0-9]+$"),
        cast(func.split_part(_CR, "/", 1), Numeric) / func.nullif(cast(func.split_part(_CR, "/", 2), Numeric), 0),
    ),
)

# sizes in order, for sorting; go_dnd's internal/entities/monsters.go keeps the same list (sizeOrder)
MONSTER_SIZES = ("Tiny", "Small", "Medium", "Large", "Huge", "Gargantuan")
_SIZE_NAMES = func.unnest(Monster.size).table_valued("size_name")
# "Small or Medium" lists both: it sorts by its smallest
_SMALLEST_SIZE = (
    select(func.min(func.array_position(array(MONSTER_SIZES, type_=Text), _SIZE_NAMES.c.size_name)))
    .select_from(_SIZE_NAMES)
    .scalar_subquery()
)


def _size_in(values: list[object]) -> ColumnElement[bool]:
    """Filtering on Small finds "Small or Medium" too."""
    return Monster.size.op("&&", return_type=Boolean)(cast([str(v) for v in values], ARRAY(Text)))


MONSTERS_SPEC = CatalogSpec(
    label="monster",
    model=Monster,
    fields=MonsterFields,
    schema=MonsterSchema,
    create=MonsterCreate,
    grid_columns={
        "creature_type": GridColumn(Monster.creature_type, ColumnKind.SET, set_condition=_creature_type_in),
        "challenge_rating": GridColumn(Monster.challenge_rating, ColumnKind.SET, sort_expression=_CR_NUMBER),
        "size": GridColumn(Monster.size, ColumnKind.SET, set_condition=_size_in, sort_expression=_SMALLEST_SIZE),
        "xp": GridColumn(Monster.xp, ColumnKind.NUMBER),
        "armor_class": GridColumn(Monster.armor_class, ColumnKind.NUMBER),
        "hit_points": GridColumn(Monster.hit_points, ColumnKind.NUMBER),
        "is_summon": GridColumn(Monster.is_summon, ColumnKind.BOOLEAN),
        "is_srd": GridColumn(Monster.is_srd, ColumnKind.BOOLEAN),
    },
)

router = catalog_router(MONSTERS_SPEC)
