"""The dnd schema's definitions, checked without a database (make alembic-check compares them with one)."""

from pathlib import Path

from alembic.config import Config
from alembic.script import ScriptDirectory

import py_dnd.database.all_models  # noqa: F401  (every table on the metadata)
from py_dnd.database.base_class import DndSchemaBase

ROOT = Path(__file__).resolve().parents[2]


def test_migrations_have_one_head() -> None:
    """Two revisions off the same parent leave alembic upgrade head two heads to choose from."""
    config = Config(str(ROOT / "alembic.ini"))
    config.set_main_option("script_location", str(ROOT / "migrations"))
    assert len(ScriptDirectory.from_config(config).get_heads()) == 1


def test_every_constraint_and_index_is_named() -> None:
    """go_dnd's mirror migrations name each the same; an unnamed one would get whatever name Postgres picks."""
    unnamed = [
        f"{table.name}: {item!r}"
        for table in DndSchemaBase.metadata.tables.values()
        for item in [*table.constraints, *table.indexes]
        if not item.name
    ]
    assert unnamed == []


def test_campaign_log() -> None:
    """The log's rules and the indexes its pages and trims use."""
    table = DndSchemaBase.metadata.tables["dnd.campaign_log"]
    checks = {c.name for c in table.constraints if str(c.name).startswith("ck_")}
    assert checks == {
        "ck_campaign_log_kind",
        "ck_campaign_log_audience",
        "ck_campaign_log_recipients",
        "ck_campaign_log_speaker",
        "ck_campaign_log_body",
        "ck_campaign_log_payload",
    }
    assert {i.name for i in table.indexes} >= {
        "ix_dnd_campaign_log_campaign_id_id",
        "ix_dnd_campaign_log_encounter_id",
        "ix_dnd_campaign_log_private_created_at",
    }
