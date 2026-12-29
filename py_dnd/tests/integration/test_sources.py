"""/sources: one source made, read, changed and deleted; and the seed file bulk loaded, twice to show it's idempotent.

The source made is a random seed row under a new slug and names, so it never collides with the bulk load. The tests
run in order and share it.
"""

import json
import random
import uuid
from pathlib import Path
from typing import Any

import pytest
from fastapi import status
from fastapi.testclient import TestClient

from py_dnd.shared.models import SYSTEM_USER_ID
from tests.integration.helpers import API, TEST_DATA, run_sql, upload

SOURCES = f"{API}/sources"
SEED_FILE = TEST_DATA / "seeds" / "sources.json"


@pytest.fixture(scope="module")
def made(seeds: dict[str, list[dict[str, Any]]]) -> dict[str, Any]:
    """A random seed source as a new one (created by test_post), and what the tests learn about it."""
    row = random.choice(seeds["source"])
    source = {
        "slug": f"test_{row['source_id']}",
        "name": f"{row['name']} (test)",
        "name_short": f"{row['name_short']}-T",
        "publish_year": row.get("publish_year"),
        "dnd_version": row["dnd_version"],
        "dnd_version_year": row["dnd_version_year"],
        "marks": row.get("marks") or [],
    }
    return {"source": source}


@pytest.fixture(scope="module", autouse=True)
def clean_up(client: TestClient) -> Any:
    """Every source this module made goes when it ends (hard: soft-deleted ones keep their slugs)."""
    yield
    run_sql("TRUNCATE dnd.source CASCADE")


def test_post(client: TestClient, made: dict[str, Any]) -> None:
    response = client.post(SOURCES, json=made["source"])
    assert response.status_code == status.HTTP_200_OK, response.text
    body = response.json()
    assert {k: body[k] for k in made["source"]} == made["source"]
    # the tests sign in as the system user, as seed loads do
    assert body["created_at"] and body["created_by"] == str(SYSTEM_USER_ID)
    made["id"] = body["id"]


def test_post_taken_slug(client: TestClient, made: dict[str, Any]) -> None:
    response = client.post(SOURCES, json={**made["source"], "name": "Another", "name_short": "ANO"})
    assert status.HTTP_400_BAD_REQUEST <= response.status_code < status.HTTP_500_INTERNAL_SERVER_ERROR, response.text


def test_post_signed_out(signed_out: TestClient, made: dict[str, Any]) -> None:
    response = signed_out.post(SOURCES, json={**made["source"], "slug": "test_signed_out"})
    assert response.status_code == status.HTTP_401_UNAUTHORIZED


def test_read(client: TestClient, made: dict[str, Any]) -> None:
    by_id = client.get(f"{SOURCES}/{made['id']}")
    by_slug = client.get(f"{SOURCES}/slug/{made['source']['slug']}")
    assert (by_id.status_code, by_slug.status_code) == (status.HTTP_200_OK, status.HTTP_200_OK)
    assert by_id.json()["id"] == by_slug.json()["id"] == made["id"]


def test_read_some_fields(client: TestClient, made: dict[str, Any]) -> None:
    response = client.get(f"{SOURCES}/{made['id']}?fields=name")
    assert response.status_code == status.HTTP_200_OK
    assert set(response.json()) == {"id", "name"}


def test_query(client: TestClient, made: dict[str, Any]) -> None:
    response = client.get(f"{SOURCES}/query", params={"name": made["source"]["name"]})
    assert response.status_code == status.HTTP_200_OK
    body = response.json()
    assert body["total_entities_count"] >= 1
    assert made["id"] in [e["id"] for e in body["entities"]]


def test_patch(client: TestClient, made: dict[str, Any]) -> None:
    response = client.patch(f"{SOURCES}/{made['id']}", json={"name_short": "TT", "publish_year": None})
    assert response.status_code == status.HTTP_200_OK, response.text
    body = response.json()
    assert (body["name_short"], body["publish_year"], body["name"]) == ("TT", None, made["source"]["name"])


def test_put(client: TestClient, made: dict[str, Any]) -> None:
    replaced = {**made["source"], "name_short": "PUT", "marks": ["third_party"]}
    response = client.put(f"{SOURCES}/{made['id']}", json=replaced)
    assert response.status_code == status.HTTP_200_OK, response.text
    assert (response.json()["name_short"], response.json()["marks"]) == ("PUT", ["third_party"])


@pytest.mark.parametrize("method", ["GET", "PATCH", "PUT", "DELETE"])
def test_not_found(client: TestClient, made: dict[str, Any], method: str) -> None:
    body = {"PATCH": {"name_short": "X"}, "PUT": made["source"]}.get(method)
    response = client.request(method, f"{SOURCES}/{uuid.uuid4()}", json=body)
    assert response.status_code == status.HTTP_404_NOT_FOUND


def test_delete(client: TestClient, made: dict[str, Any]) -> None:
    response = client.delete(f"{SOURCES}/{made['id']}")
    assert (response.status_code, response.json()) == (status.HTTP_200_OK, made["id"])
    assert client.get(f"{SOURCES}/{made['id']}").status_code == status.HTTP_404_NOT_FOUND
    assert client.delete(f"{SOURCES}/{made['id']}").status_code == status.HTTP_404_NOT_FOUND


def test_bulk_creates_then_leaves_unchanged(client: TestClient, seeds: dict[str, list[dict[str, Any]]]) -> None:
    first, second = upload(client, "sources", SEED_FILE), upload(client, "sources", SEED_FILE)
    assert (first.status_code, second.status_code) == (status.HTTP_200_OK, status.HTTP_200_OK)
    count = len(seeds["source"])
    totals = first.json()["totals"]
    assert (totals["created"], totals["updated"], totals["unchanged"], totals["errored"]) == (count, 0, 0, 0)
    assert (second.json()["totals"]["unchanged"], second.json()["totals"]["created"]) == (count, 0)


def test_bulk_updates_what_changed(client: TestClient, seeds: dict[str, list[dict[str, Any]]], tmp_path: Path) -> None:
    row = random.choice(seeds["source"])
    path = tmp_path / "changed_source.json"
    path.write_text(json.dumps([{**row, "name_short": f"{row['name_short']}2"}]))
    response = upload(client, "sources", path)
    assert response.status_code == status.HTTP_200_OK
    assert response.json()["totals"]["updated"] == 1
    assert response.json()["updated"][0].endswith(": name_short")


def test_bulk_bad_file_type(client: TestClient) -> None:
    response = upload(client, "sources", SEED_FILE, content_type="foo/bar")
    assert response.status_code == status.HTTP_400_BAD_REQUEST
    assert "foo/bar" in response.json()["detail"]


@pytest.mark.parametrize(
    ("name", "want_status"),
    [("empty_object_in_list.json", status.HTTP_200_OK), ("not_a_list.json", status.HTTP_400_BAD_REQUEST)],
)
def test_bulk_bad_rows(client: TestClient, name: str, want_status: int) -> None:
    before = client.get(f"{SOURCES}/query").json()["total_entities_count"]
    response = upload(client, "sources", TEST_DATA / "invalid" / name)
    assert response.status_code == want_status
    if want_status == status.HTTP_200_OK:
        assert response.json()["totals"]["errored"] > 0
    assert client.get(f"{SOURCES}/query").json()["total_entities_count"] == before
