"""Versions of a catalog entry: the same entry printed in several sources and editions.

Rows with the same ``version_key`` are versions of one entry. ``GET /versions/{slug}`` returns the
version a page shows (official first, then newest, unless ``?source=`` / ``?edition=`` pick one)
and every version for the switcher (``versions_route``). go_dnd's ``internal/catalog/versions.go``
keeps the same rules.
"""

import uuid
from typing import Any

from pydantic import BaseModel, ConfigDict, Field
from sqlalchemy import ColumnElement, func, select
from sqlalchemy.orm import aliased

from py_dnd.features.sources.schemas import SourceRef


def version_key_of(slug: str) -> str:
    """The key a new row gets: its slug without hyphens, so bigbys-hand and bigby-s-hand match."""
    return slug.replace("-", "")


def fill_version_key(data: Any) -> Any:
    """A write without a version key gets one from its slug (a ``mode="before"`` model validator)."""
    if isinstance(data, dict) and not data.get("version_key") and isinstance(data.get("slug"), str):
        return {**data, "version_key": version_key_of(data["slug"])}
    return data


def same_entry(model: type[Any], slug: str) -> ColumnElement[bool]:
    """Rows sharing the version key of the live row whose slug matches (hyphens ignored)."""
    match = aliased(model)
    keys = select(match.version_key).where(
        func.replace(match.slug, "-", "") == version_key_of(slug), match.deleted_at.is_(None)
    )
    return model.version_key.in_(keys)  # type: ignore[no-any-return]


class VersionRef(BaseModel):
    """One version in a switcher."""

    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    slug: str
    name: str
    dnd_version_year: int
    is_unearthed_arcana: bool
    is_homebrew: bool
    source: SourceRef


class VersionsResponse[T: BaseModel](BaseModel):
    """The version to show and every version of it, in ``version_order``."""

    entry: T = Field(description="The version ?source= / ?edition= picked, or the default one.")
    versions: list[VersionRef] = Field(description="Official first, then newest edition, then by source name.")


def version_order(row: Any) -> tuple[bool, bool, int, str]:
    """Official before homebrew and Unearthed Arcana, then the newest edition; the source name keeps it stable."""
    return (row.is_homebrew, row.is_unearthed_arcana, -row.dnd_version_year, row.source.name)


def pick_version(versions: list[Any], source: str | None, edition: int | None) -> Any | None:
    """The first version (in ``version_order``) in that source and edition; either may be left out."""
    for version in versions:
        if (source is None or version.source.slug == source) and (
            edition is None or version.dnd_version_year == edition
        ):
            return version
    return None


def _join_words(words: list[str]) -> str:
    return words[0] if len(words) == 1 else f"{', '.join(words[:-1])} and {words[-1]}"


def missing_message(versions: list[Any], source_short: str | None, edition: int | None) -> str:
    """Why no version matched ?source= / ?edition=, and where the entry is instead."""
    name = versions[0].name
    if source_short and edition:
        why = f"{name} has no {edition} version in {source_short}."
    elif source_short:
        why = f"{name} isn't in {source_short}."
    else:
        why = f"{name} has no {edition} version."
    places = [f"{v.source.name_short} ({v.dnd_version_year})" for v in versions]
    return f"{why} It's in {_join_words(places)}."
