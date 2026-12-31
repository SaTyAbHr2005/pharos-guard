"""The data map without ClickHouse. The live tests have the real queries."""

from datetime import UTC, datetime, timedelta
from types import SimpleNamespace

import asyncpg
import pytest
from fastapi import FastAPI
from fastapi.testclient import TestClient

from pharos_server.api import datamap as endpoints
from pharos_server.api.app import _add_errors
from pharos_server.api.callers import ADMIN, PRIVACY, SECURITY
from pharos_server.history import HistoryRefused
from pharos_server.ids import new_id
from pharos_server.signin import NotSignedIn, Person

COMPANY = new_id("ten")
PEOPLE = {
    name: Person(COMPANY, new_id("usr"), (), frozenset(roles), "pharos-dashboard")
    for name, roles in {
        "priya": (),
        "sam": (SECURITY,),
        "ada": (ADMIN,),
        "mira": (PRIVACY,),
        "eve": ("pharos-other",),
    }.items()
}
AGENT = {
    "agent": "codex", "sessions": "3", "confidential": 2, "personal_data": "0", "secret": 0,
    "untrusted_content": 3,
}  # fmt: skip
PLACE = {
    "agent": "codex", "place": "files.example.net", "sent": 1, "stopped": "2", "bits": 9,
    "last_at": "2026-12-26 09:15:30.268", "total": "205",
}  # fmt: skip


class SignIn:
    async def person(self, token):
        if token not in PEOPLE:
            raise NotSignedIn
        return PEOPLE[token]


class History:
    def __init__(self):
        self.asked, self.agents, self.places, self.problem = [], [AGENT], [PLACE], None

    async def find(self, tenant_id, query, **values):
        if self.problem:
            raise self.problem
        self.asked.append((tenant_id, query, values))
        return self.places if "send_external" in query else self.agents


@pytest.fixture
def api():
    app = FastAPI()
    app.state.services = SimpleNamespace(sign_in=SignIn(), history=History())
    app.include_router(endpoints.router, prefix="/api/v1")
    _add_errors(app)
    client = TestClient(app, raise_server_exceptions=False)
    client.history = app.state.services.history
    return client


def ask(api, person="priya", **query):
    headers = {"Authorization": f"Bearer {person}"} if person else {}
    return api.get("/api/v1/data-map", headers=headers, params=query)


def test_the_answer(api):
    api.history.places = [PLACE, {**PLACE, "place": "", "bits": "0"}]
    found = ask(api).json()
    start = datetime.fromisoformat(found.pop("from"))
    assert abs(datetime.now(UTC) - timedelta(days=30) - start) < timedelta(minutes=1)
    assert found == {
        "scope": "own",
        "agents": [
            {
                "agent": "codex",
                "sessions": 3,
                "labels": [
                    {"label": "confidential", "sessions": 2},
                    {"label": "untrusted_content", "sessions": 3},
                ],
            }
        ],
        "places": [
            {
                "agent": "codex",
                "place": "files.example.net",
                "labels": ["confidential", "untrusted_content"],
                "sent": 1,
                "stopped": 2,
                "last_at": "2026-12-26T09:15:30.268Z",
            },
            {
                "agent": "codex",
                "place": None,
                "labels": [],
                "sent": 1,
                "stopped": 2,
                "last_at": "2026-12-26T09:15:30.268Z",
            },
        ],
        "more_places": 203,
    }


def test_nothing_happened(api):
    api.history.agents = api.history.places = []
    found = ask(api).json()
    assert (found["agents"], found["places"], found["more_places"]) == ([], [], 0)


@pytest.mark.parametrize("name", PEOPLE)
def test_who_sees_the_whole_company(api, name):
    own = name in ("priya", "eve")
    assert ask(api, name).json()["scope"] == ("own" if own else "company")
    assert len(api.history.asked) == 2
    for tenant_id, _, values in api.history.asked:
        assert tenant_id == COMPANY
        user_id = PEOPLE[name].user_id if own else ""
        assert (values["everybody"], values["user_id"]) == (int(not own), user_id)


def test_the_time_is_the_one_of_the_server(api):
    ask(api, days=90)
    start = (datetime.now(UTC) - timedelta(days=90)).timestamp() * 1000
    for _, query, values in api.history.asked:
        assert abs(values["start"] - start) < 60_000
        assert "occurred_at" not in query and "received_at >= " in query
        assert "FINAL" in query and "tenant_id = {tenant_id:String}" in query


def test_what_is_refused(api):
    for wrong in (0, 91, -1, "x", ""):
        assert ask(api, days=wrong).status_code == 422, wrong
    assert ask(api, person=None).status_code == ask(api, person="nobody").status_code == 401
    assert not api.history.asked
    api.history.problem = HistoryRefused("ClickHouse: status 500, code 159")
    answer = ask(api)
    assert answer.status_code == 503 and "ClickHouse" not in answer.text


def test_a_database_that_ends_in_an_answer_is_away(api):
    api.history.problem = asyncpg.InternalClientError("unknown protocol state")
    answer = ask(api)
    assert answer.status_code == 503 and "protocol" not in answer.text
