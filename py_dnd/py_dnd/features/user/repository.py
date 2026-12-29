"""User repository."""

from __future__ import annotations

import uuid

import loguru
from sqlalchemy import func, update
from sqlalchemy.ext.asyncio import AsyncSession

from py_dnd.features.core.repository import RepositoryBase
from py_dnd.features.user.models import User
from py_dnd.features.user.schemas import UserCreate, UserSchema, UserUpdate


class UserRepository(RepositoryBase[User, UserSchema, UserSchema, UserCreate, UserUpdate]):
    """User Session Repository.

    Args:
        RepositoryBase (_type_): _description_
    """

    def __init__(self, session: AsyncSession, logger: loguru.Logger | None = None):
        super().__init__(session=session, model=User, schema=UserSchema, schema_base=UserSchema)
        self.logger.trace("{} created!", self.__class__.__name__)

    async def scrub(self, user_id: uuid.UUID) -> None:
        """A deleted user: who they were goes (username, Keycloak id, picture), the row stays for what names them."""
        await self.session.execute(
            update(User)
            .where(User.id == user_id, User.deleted_at.is_(None))
            .values(
                username=None,
                keycloak_id=None,
                profile_picture_url=None,
                deleted_at=func.now(),
                deleted_by=user_id,
                updated_by=user_id,
            )
        )
