"""What the integration tests share: the API's prefix, uploads, and SQL straight to the test database."""

import asyncio
import os
from pathlib import Path

import httpx
from fastapi.testclient import TestClient
from sqlalchemy import text
from sqlalchemy.ext.asyncio import create_async_engine
from sqlalchemy.pool import NullPool

API = "/api/v1"
# the testing container (make postgres-up-testing) unless POSTGRES_TEST_URI says otherwise
TEST_URI = os.environ.get("POSTGRES_TEST_URI", "postgresql+asyncpg://postgres:admin@localhost:5433/ttrpg-pg")
TEST_DATA = Path(__file__).resolve().parents[1] / "test_data"


def run_sql(*statements: str) -> None:
    """Run statements in one transaction on the test database (set up and clean up; never the dev database)."""

    async def run() -> None:
        engine = create_async_engine(TEST_URI, poolclass=NullPool)
        try:
            async with engine.begin() as connection:
                for statement in statements:
                    await connection.execute(text(statement))
        finally:
            await engine.dispose()

    asyncio.run(run())


def upload(client: TestClient, route: str, path: Path, content_type: str = "application/json") -> httpx.Response:
    """POST a file to a bulk route (/sources/bulk, ...)."""
    with path.open("rb") as file:
        return client.post(f"{API}/{route}/bulk", files={"file": (path.name, file, content_type)})
