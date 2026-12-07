"""Monster routes (see ``features/catalog/router.py`` for the list)."""

from sqlalchemy import Boolean, ColumnElement, cast, func, literal
from sqlalchemy.dialects.postgresql import ARRAY
from sqlalchemy.types import Text

from py_dnd.features.catalog.router import CatalogSpec, catalog_router
from py_dnd.features.monsters.models import Monster
from py_dnd.features.monsters.schemas import MonsterCreate, MonsterFields, MonsterSchema
from py_dnd.shared.grid import ColumnKind, GridColumn

# a summoned spirit's type may be compound ("Celestial, Fey or Fiend"); filtering on Celestial finds it too
_CREATURE_TYPES = func.regexp_split_to_array(Monster.creature_type, literal(r",\s*|\s+or\s+"))


def _creature_type_in(values: list[object]) -> ColumnElement[bool]:
    return _CREATURE_TYPES.op("&&", return_type=Boolean)(cast([str(v) for v in values], ARRAY(Text)))


MONSTERS_SPEC = CatalogSpec(
    label="monster",
    model=Monster,
    fields=MonsterFields,
    schema=MonsterSchema,
    create=MonsterCreate,
    grid_columns={
        "creature_type": GridColumn(Monster.creature_type, ColumnKind.SET, set_condition=_creature_type_in),
        "challenge_rating": GridColumn(Monster.challenge_rating, ColumnKind.SET),
        "xp": GridColumn(Monster.xp, ColumnKind.NUMBER),
        "armor_class": GridColumn(Monster.armor_class, ColumnKind.NUMBER),
        "hit_points": GridColumn(Monster.hit_points, ColumnKind.NUMBER),
        "is_summon": GridColumn(Monster.is_summon, ColumnKind.BOOLEAN),
        "is_srd": GridColumn(Monster.is_srd, ColumnKind.BOOLEAN),
    },
)

router = catalog_router(MONSTERS_SPEC)
