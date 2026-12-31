"""The endpoints for registered files, and what happens when the database is away."""

import asyncio
import contextlib
import logging
import time
from datetime import UTC, datetime
from types import SimpleNamespace

import asyncpg
import pytest
from fastapi import FastAPI
from fastapi.testclient import TestClient

from pharos_server import files
from pharos_server.api import files as endpoints
from pharos_server.api.app import _add_errors
from pharos_server.api.callers import ADMIN, SECURITY
from pharos_server.contracts import DetectPart
from pharos_server.detect.documents import fingerprints, key_for
from pharos_server.ids import new_id
from pharos_server.settings import SettingsError
from pharos_server.signin import NotSignedIn, Person

SECRET = "only for tests " * 3
COMPANY = new_id("ten")
TEXT = " ".join(f"word{number}" for number in range(60))


class SignIn:
    async def person(self, token):
        if token not in ("sam", "ada", "leo"):
            raise NotSignedIn
        roles = {"sam": {SECURITY}, "ada": {ADMIN}, "leo": set()}[token]
        return Person(COMPANY, new_id("usr"), (), frozenset(roles))


class Files:
    def __init__(self):
        self.texts, self.problem = {}, None

    async def register(self, _, file_id, text):
        if self.problem:
            raise self.problem
        self.texts[file_id] = text
        at = datetime(2026, 12, 25, tzinfo=UTC)
        return {"file_id": file_id, "size": 3, "added_at": at, "outdated": False}

    async def all(self, _):
        return []

    async def remove(self, _, file_id):
        return self.texts.pop(file_id, None) is not None


@pytest.fixture
def api():
    app = FastAPI()
    app.state.services = SimpleNamespace(sign_in=SignIn(), files=Files())
    app.include_router(endpoints.router, prefix="/api/v1")
    _add_errors(app)
    with TestClient(app, raise_server_exceptions=False) as client:
        client.files = app.state.services.files
        yield client


def ask(api, method, path="/files", person="sam", content=None):
    headers = {"Authorization": f"Bearer {person}"} if person else {}
    return api.request(method, f"/api/v1{path}", headers=headers, content=content)


def test_register_and_remove(api):
    answer = ask(api, "PUT", "/files/plan-1", content="über alles".encode())
    assert answer.json() == {
        "file_id": "plan-1",
        "size": 3,
        "added_at": "2026-12-25T00:00:00.000Z",
        "outdated": False,
    }
    assert api.files.texts == {"plan-1": "über alles"}
    assert ask(api, "GET").json() == {"files": []}
    assert ask(api, "DELETE", "/files/plan-1").status_code == 204
    assert ask(api, "DELETE", "/files/plan-1").status_code == 404


@pytest.mark.parametrize(
    ("person", "status"), [("leo", 403), ("ada", 403), ("stranger", 401), (None, 401)]
)
def test_only_the_security_group(api, person, status):
    for method, path in (("GET", "/files"), ("PUT", "/files/x"), ("DELETE", "/files/x")):
        assert ask(api, method, path, person, b"x").status_code == status
    # Who asks is checked before what is asked.
    assert ask(api, "DELETE", "/files/{file_id}", person).status_code == status
    assert not api.files.texts


def test_bad_requests(api, caplog):
    caplog.set_level(logging.DEBUG)
    for path in ("/files/Plan", "/files/-x", "/files/a b", "/files/" + "a" * 65, "/files/ä"):
        assert ask(api, "PUT", path, content=b"private").status_code == 422
    assert ask(api, "PUT", "/files/x", content=b"private \xff").status_code == 422
    assert ask(api, "PUT", "/files/x", content=b"a" * (endpoints.MAX_TEXT + 1)).status_code == 413
    assert not api.files.texts
    for problem, status in ((files.FileError("few"), 422), (files.TooManyError("many"), 409)):
        api.files.problem = problem
        answer = ask(api, "PUT", "/files/x", content=b"private")
        assert (answer.status_code, answer.json()["title"]) == (status, str(problem))
    assert "private" not in caplog.text


class Database:
    """A database that answers one thing, slowly or not at all."""

    def __init__(self, answer=None, wait=0.0):
        self.answer, self.wait = answer, wait

    @contextlib.asynccontextmanager
    async def company(self, _):
        await asyncio.sleep(self.wait)
        if isinstance(self.answer, Exception):
            raise self.answer
        yield self

    async def fetchval(self, *_):
        return self.answer is not None

    async def fetch(self, _, tenant_id, _format, _check, parts, asked, _least):
        known = fingerprints(TEXT, key_for(SECRET.encode(), tenant_id))
        shared = [part for part, one in zip(parts, asked, strict=True) if one in known]
        return [
            {"part": part, "file_id": "plan", "shared": shared.count(part), "size": len(known)}
            for part in sorted(set(shared))
        ]


def compare(database, *texts):
    parts = [DetectPart(field="/x", kind="text", text=text) for text in texts]
    return asyncio.run(files.Files(database, SECRET).compare(COMPANY, parts))


def test_only_the_first_part_of_a_field_has_a_place():
    found, complete = compare(Database("yes"), f"before {TEXT}", "short", TEXT)
    assert complete
    first, second = found
    assert first.model_dump() | {"finding_id": ""} == {
        "finding_id": "",
        "detector": "registered_files",
        "detector_version": "0.1.0",
        "category": "confidential_data",
        "severity": "high",
        "confidence": 1.0,
        "location": {"field": "/x", "start": 0, "length": len(TEXT) + 7},
        "note": "The same text as a registered file",
    }
    assert second.location is None
    assert compare(Database("yes"), "something else entirely " * 20) == ([], True)
    assert compare(Database(None), TEXT) == ([], True)  # the company has no files


@pytest.mark.parametrize(
    "database",
    [
        Database(TimeoutError()),
        Database(asyncpg.PostgresConnectionError()),
        Database(asyncpg.InterfaceError("closed")),
        Database(asyncpg.InternalClientError("unknown protocol state")),
        Database(ConnectionRefusedError()),
        Database("yes", wait=5),
    ],
)
def test_a_database_that_is_away_makes_the_answer_incomplete(database):
    start = time.monotonic()
    assert compare(database, TEXT) == ([], False)
    assert time.monotonic() - start < 2


def test_a_huge_text_ends_in_time():
    start = time.monotonic()
    found, complete = compare(Database("yes"), TEXT + " more words here" * 60_000)
    assert not complete
    assert time.monotonic() - start < 2
    assert [one.note for one in found] in ([], ["The same text as a registered file"])


def test_the_secret_must_be_long():
    with pytest.raises(SettingsError, match="32 bytes") as problem:
        files.Files(Database(), "short secret")
    assert "short secret" not in str(problem.value)
