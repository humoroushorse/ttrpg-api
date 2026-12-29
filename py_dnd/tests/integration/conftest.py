"""Integration tests: the app in-process (TestClient) against the test database, as in make test-integration.

The test database is POSTGRES_TEST_URI (default: the testing container, port 5433). It becomes the app's master and
replica before py_dnd is imported, so these tests never reach the dev database; they empty the tables they use.
Signed in as a test user with no dnd.user row, as scripts/load_seeds.py loads, so audit columns stay null.
"""

import json
import os
from collections.abc import Iterator
from typing import Any

import pytest

from tests.integration.helpers import TEST_DATA, TEST_URI, run_sql

os.environ["POSTGRES_MASTER_URI"] = TEST_URI
os.environ["POSTGRES_REPLICA_URI"] = TEST_URI

from fastapi.testclient import TestClient  # noqa: E402

from py_dnd.core.config import get_settings  # noqa: E402
from py_dnd.features.auth.schemas import AuthUserToken  # noqa: E402
from py_dnd.features.auth.service import get_auth  # noqa: E402
from py_dnd.features.user.service import get_current_user_id  # noqa: E402
from py_dnd.shared.models import SYSTEM_USER_ID  # noqa: E402

if get_settings().POSTGRES_MASTER_URI != TEST_URI or get_settings().POSTGRES_REPLICA_URI != TEST_URI:
    pytest.exit(
        "py_dnd's settings were read before the integration tests set the test database: run them on their own "
        "(make test-integration, or pytest tests/integration)",
        returncode=4,
    )

from py_dnd.main import app  # noqa: E402

TEST_USER = AuthUserToken.model_construct(sub="integration-tests", preferred_username="integration-tests")


@pytest.fixture(scope="session")
def client() -> Iterator[TestClient]:
    """The app, signed in. One for the whole session: its lifespan closes the database engines when it ends."""
    run_sql("TRUNCATE dnd.source CASCADE")
    app.dependency_overrides[get_auth] = lambda: TEST_USER
    app.dependency_overrides[get_current_user_id] = lambda: SYSTEM_USER_ID
    with TestClient(app) as test_client:
        yield test_client
    app.dependency_overrides.clear()


@pytest.fixture
def signed_out(client: TestClient) -> Iterator[TestClient]:
    """The same app with nobody signed in, for one test."""
    saved = dict(app.dependency_overrides)
    app.dependency_overrides.clear()
    yield client
    app.dependency_overrides.update(saved)


@pytest.fixture(scope="session")
def seeds() -> dict[str, list[dict[str, Any]]]:
    """The seed data in tests/test_data/seeds, by table: what the tests pick from and bulk load."""
    return {"source": json.loads((TEST_DATA / "seeds" / "sources.json").read_text())}
