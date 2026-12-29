"""Shared models."""

import datetime
import uuid

from sqlalchemy import DateTime, ForeignKey, Index, func, text
from sqlalchemy.orm import Mapped, mapped_column

# Audit and soft-delete columns point at dnd.user (auth.users only exists in go_sprint). Users are scrubbed, never
# deleted (DELETE /user), so the foreign keys are RESTRICT, and created_by and updated_by always name someone: the
# system user for what nobody signed in made (seed loads, jobs).
USER_ID_FK = "dnd.user.id"
SYSTEM_USER_ID = uuid.UUID("00000000-0000-0000-0000-000000000001")


class MixinBookeeping:
    """Generic bookeeping methods applied to most tables."""

    created_at: Mapped[datetime.datetime] = mapped_column(
        DateTime(timezone=True), server_default=func.now(), nullable=False
    )
    created_by: Mapped[uuid.UUID] = mapped_column(ForeignKey(USER_ID_FK, ondelete="RESTRICT"), nullable=False)
    updated_at: Mapped[datetime.datetime] = mapped_column(
        DateTime(timezone=True),
        index=True,
        server_default=func.now(),
        onupdate=func.now(),
        nullable=False,
    )
    updated_by: Mapped[uuid.UUID] = mapped_column(ForeignKey(USER_ID_FK, ondelete="RESTRICT"), nullable=False)


class MixinSoftDelete:
    """Soft delete: reads skip rows with ``deleted_at`` set (see RepositoryBase)."""

    deleted_at: Mapped[datetime.datetime | None] = mapped_column(DateTime(timezone=True), nullable=True)
    deleted_by: Mapped[uuid.UUID | None] = mapped_column(ForeignKey(USER_ID_FK, ondelete="RESTRICT"), nullable=True)


def soft_delete_index(table: str) -> Index:
    """Index for finding deleted rows (purge jobs), per the schema standards."""
    return Index(f"ix_dnd_{table}_deleted_at", "deleted_at", postgresql_where=text("deleted_at IS NOT NULL"))
