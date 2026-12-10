"""``GET /versions/{slug}`` for a catalog entity (``versions`` has the rules)."""

from typing import Any

from fastapi import APIRouter, HTTPException, status
from loguru import logger
from pydantic import BaseModel
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from py_dnd.database.db import AsyncReplicaSessionDependency
from py_dnd.features.auth.service import UserAuthOptional
from py_dnd.features.catalog.versions import (
    VersionRef,
    VersionsResponse,
    missing_message,
    pick_version,
    same_entry,
    version_order,
)
from py_dnd.features.core.unit_of_work import sqlalchemy_uow
from py_dnd.features.sources.models import Source


async def _why_missing(session: AsyncSession, versions: list[Any], source: str | None, edition: int | None) -> str:
    """The 404 message when ?source= / ?edition= matched no version."""
    if source is None:
        return missing_message(versions, None, edition)
    short = await session.scalar(select(Source.name_short).where(Source.slug == source, Source.deleted_at.is_(None)))
    return missing_message(versions, short, edition) if short else f'No source called "{source}".'


def add_versions_route(router: APIRouter, label: str, model: type[Any], schema: type[BaseModel]) -> None:
    """``GET /versions/{slug}``. Add it before ``/{source_slug}/{slug}``, which would match it first."""

    @router.get(
        "/versions/{slug}",
        name=f"read_{label.replace(' ', '_')}_versions",
        response_model=VersionsResponse[schema],  # type: ignore[valid-type]
    )
    async def read_versions(
        slug: str,
        current_user: UserAuthOptional,
        db: AsyncReplicaSessionDependency,
        source: str | None = None,
        edition: int | None = None,
    ) -> Any:
        """The version to show, and every version of it. A ?source= or ?edition= that matches none is a 404."""
        try:
            with logger.contextualize(user=current_user.sub if current_user else None, slug=slug, source=source):
                async with sqlalchemy_uow(db, None) as uow:
                    session = uow.db_session
                    live = select(model).where(model.deleted_at.is_(None), same_entry(model, slug))
                    versions = sorted((await session.scalars(live)).unique(), key=version_order)
                    if not versions:
                        raise HTTPException(status.HTTP_404_NOT_FOUND, f'No {label} called "{slug}".')
                    picked = pick_version(versions, source, edition)
                    if picked is None:
                        why = await _why_missing(session, versions, source, edition)
                        raise HTTPException(status.HTTP_404_NOT_FOUND, why)
                    return VersionsResponse[schema](  # type: ignore[valid-type]
                        entry=schema.model_validate(picked),
                        versions=[VersionRef.model_validate(v) for v in versions],
                    )
        except HTTPException:
            raise
        except Exception as e:
            logger.error("Uncaught error: {}", str(e))
            raise HTTPException(status.HTTP_500_INTERNAL_SERVER_ERROR, "Internal Error") from e
