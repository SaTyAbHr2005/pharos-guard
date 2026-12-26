"""The endpoints for incidents, without databases. The live tests have the real queries."""

import asyncio
import json
import logging
from datetime import timedelta
from types import SimpleNamespace

import httpx
import pytest
from fastapi import FastAPI
from fastapi.testclient import TestClient
from incident_tables import COMPANY, DEVICE, MIA, PRIYA, SAM, START, SignIn, Tables

from pharos_server import admin, evidence
from pharos_server.api import incidents as endpoints
from pharos_server.api.app import _add_errors
from pharos_server.history import History, HistoryError
from pharos_server.ids import new_id
from pharos_server.settings import Settings
from pharos_server.story import incident_step

WRONG = {"title": "The request does not have the right form.", "status": 422}
KEY = "ghp_" + "a1B2c3D4e5F6" * 3  # made up
SESSION, EVENT, ACTION = new_id("ses"), new_id("evt"), new_id("act")
FIELDS = {
    "incident_id", "title", "severity", "status", "result", "person", "owner", "rules",
    "sessions", "events", "first_at", "last_at", "created_at", "updated_at",
}  # fmt: skip
STEP = {
    "event_id": EVENT, "event_type": "action_decided", "session_id": SESSION, "at": "x",
    "agent": "codex", "action_id": ACTION, "tool": None, "effects": [], "decision": "deny",
    "reason_code": "policy", "policy_ids": [], "outcome": "not_run", "end": None,
}  # fmt: skip


class Events:
    async def steps(self, tenant_id, user_id, session_ids, event_ids):
        self.asked = (tenant_id, user_id, session_ids, event_ids)
        return [STEP]


@pytest.fixture
def api(monkeypatch):
    tables = Tables()
    monkeypatch.setattr(evidence, "listed", tables.listed, raising=False)
    app = FastAPI()
    app.state.services = SimpleNamespace(
        database=tables, sign_in=SignIn(), history=Events(),
        decision_clients=frozenset({"pharos-dashboard"}),
    )  # fmt: skip
    app.include_router(endpoints.router, prefix="/api/v1")
    _add_errors(app)
    client = TestClient(app, raise_server_exceptions=False)
    client.tables, client.history = tables, app.state.services.history
    return client


def ask(api, method, path="/incidents", person="sam", content=None, **more):
    if isinstance(content, dict):
        content = json.dumps(content)
    headers = {"Authorization": f"Bearer {person}"} if person else {}
    return api.request(method, f"/api/v1{path}", headers=headers, content=content, **more)


def put(api, user=PRIYA, severity="medium", minute=0, **more):
    incident_id = new_id("inc")
    api.tables.incidents[incident_id] = {
        "incident_id": incident_id, "user_id": user, "device_id": None if user else DEVICE,
        "rules": ["leak.packed@1", "leak.repeated_tries@1"], "severity": severity,
        "session_ids": [SESSION], "event_ids": [EVENT], "first_at": START, "last_at": START,
        "status": "new", "result": None, "owner_id": None, "closed_at": None,
        "created_at": START + timedelta(minutes=minute), "updated_at": START, **more,
    }  # fmt: skip
    return incident_id


def test_the_list(api):
    medium, old = put(api), put(api, severity="high")
    new = put(api, severity="high", minute=5, owner_id=SAM, status="working")
    closed = put(api, severity="critical", status="closed", result="attack")
    found = ask(api, "GET").json()
    assert set(found) == {"incidents", "open", "next_cursor"} and found["open"] == 3
    assert [one["incident_id"] for one in found["incidents"]] == [new, old, medium]
    first = found["incidents"][0]
    assert set(first) == FIELDS and (first["sessions"], first["events"]) == (1, 1)
    assert first["title"] == "Private data was packed and then something was sent outside"
    assert first["person"] == {"id": PRIYA, "name": "Priya"}
    assert first["owner"] == {"id": SAM, "name": "Sam"} and first["created_at"].endswith("Z")
    ids = lambda query: [  # noqa: E731
        one["incident_id"] for one in ask(api, "GET", f"/incidents?{query}").json()["incidents"]
    ]
    assert ids("status=closed") == [closed] and ids("status=all") == [new, old, medium, closed]
    assert ids("mine=true") == [new]
    seen, cursor = [], None
    while cursor or not seen:
        more = {"cursor": cursor} if cursor else {}
        page = ask(api, "GET", params={"status": "all", "limit": 1, **more}).json()
        seen += [one["incident_id"] for one in page["incidents"]]
        cursor = page["next_cursor"]
    assert seen == [new, old, medium, closed]


def test_only_the_number(api):
    put(api)
    assert ask(api, "GET", "/incidents?limit=0").json() == {"open": 1}
    assert api.tables.log == []
    ask(api, "GET")
    assert [(*one[:2], one[-1]) for one in api.tables.log] == [("Sam", "list_incidents", [PRIYA])]
    api.tables.log.clear()
    put(api, user=SAM, severity="critical")
    found = ask(api, "GET", "/incidents?limit=1").json()["incidents"]
    assert found[0]["person"]["id"] == SAM and api.tables.log == []  # only the own data
    ask(api, "GET", "/incidents?status=closed")
    assert [(*one[:2], one[-1]) for one in api.tables.log] == [("Sam", "list_incidents", [])]


@pytest.mark.parametrize("query", ["status=x", "limit=-1", "limit=201", "cursor=x", "mine=maybe"])
def test_wrong_filters(api, query):
    assert ask(api, "GET", f"/incidents?{query}").status_code == 422


def test_wrong_cursors(api):
    from pharos_server.api.sessions import write_cursor

    name = new_id("inc")
    for parts in ((9, START.isoformat(), name), (1, "2026-12-25T10:00:00", name), (1, "x", name)):
        cursor = write_cursor(*parts)
        assert ask(api, "GET", params={"cursor": cursor}).status_code == 422


def test_one_incident(api):
    made = put(api)
    ask(api, "POST", f"/incidents/{made}/notes", content={"text": "Looking"})
    api.tables.log.clear()
    found = ask(api, "GET", f"/incidents/{made}").json()
    assert set(found) == FIELDS | {"steps", "history", "evidence", "stops"}
    assert set(found["rules"][0]) == {"id", "version", "title", "why", "severity"}
    assert (found["rules"][0]["id"], found["rules"][0]["version"]) == ("leak.packed", 1)
    (step,) = found["steps"]
    assert (step["kind"], step["result"]) == ("action", "stopped") and "preview" not in step
    line = {"by": {"id": SAM, "name": "Sam"}, "kind": "note", "text": "Looking"}
    assert found["history"] == [line | {"at": "2026-12-25T10:00:00.000Z", "from": None, "to": None}]
    assert found["evidence"] == [{"evidence_id": "evd_1"}] and found["stops"] == []
    assert api.history.asked == (COMPANY, PRIYA, [SESSION], [EVENT])
    assert api.tables.log == [("Sam", "open_incident", made, None, None, PRIYA, None, [])]
    assert ask(api, "GET", f"/incidents/{new_id('inc')}").status_code == 404
    assert ask(api, "GET", "/incidents/x").status_code == 422


def test_an_incident_of_a_device_is_about_its_person(api):
    made = put(api, user=None, session_ids=[], rules=["gap.connector_removed@7", "gone.rule@2"])
    found = ask(api, "GET", f"/incidents/{made}").json()
    assert found["person"]["name"] == "Priya" and found["sessions"] == 0
    assert found["title"] == "An agent on a device is less protected than before"
    assert found["rules"][0]["version"] == 7  # its words are the newest ones
    assert found["rules"][1] == {
        "id": "gone.rule", "version": 2, "title": "gone.rule", "why": None, "severity": None
    }  # fmt: skip
    api.tables.devices[DEVICE] = SAM
    assert ask(api, "PATCH", f"/incidents/{made}", content={"status": "working"}).status_code == 403


def change(api, made, person="sam", **what):
    return ask(api, "PATCH", f"/incidents/{made}", person, what)


def lines(api):
    return [(kind, by, text, old, new) for _, kind, by, text, old, new, _ in api.tables.history]


def test_working_on_it(api):
    made = put(api)
    found = change(api, made, status="working", owner_id=SAM).json()
    assert set(found) == FIELDS and found["owner"]["name"] == "Sam"
    assert lines(api) == [
        ("owner", SAM, None, None, SAM), ("status", SAM, None, "new", "working")
    ]  # fmt: skip
    assert [one[:3] for one in api.tables.log] == [("Sam", "change_incident", made)]
    # The same again changes nothing, but the answer shows the incident.
    assert change(api, made, status="working", owner_id=SAM).status_code == 200
    assert len(api.tables.history) == 2
    assert [one[1] for one in api.tables.log] == ["change_incident", "open_incident"]
    found = change(api, made, "mia", status="closed", result="false_alarm").json()
    assert (found["status"], found["result"], found["owner"]["name"]) == (
        "closed", "false_alarm", "Sam",
    )  # fmt: skip
    assert change(api, made, status="new").json()["result"] is None
    assert change(api, made, owner_id=None).json()["owner"] is None
    assert lines(api)[2:] == [
        ("status", MIA, "false_alarm", "working", "closed"),
        ("status", SAM, None, "closed", "new"),
        ("owner", SAM, None, SAM, None),
    ]
    assert api.tables.news == []  # only the worker writes these


@pytest.mark.parametrize(
    "what",
    [
        {}, {"status": "closed"}, {"result": "attack"}, {"status": "new", "result": "attack"},
        {"status": "done"}, {"status": "closed", "result": "private"}, {"owner_id": "private"},
        {"status": None}, {"owner_id": 7}, {"owner_id": None, "result": "other"},
    ],
)  # fmt: skip
def test_wrong_changes(api, what):
    made = put(api)
    assert change(api, made, **what).json() == WRONG
    assert api.tables.history == api.tables.log == []


def test_who_can_be_the_owner(api):
    made, about_mia = put(api), put(api, user=MIA)
    assert change(api, made, owner_id=new_id("usr")).status_code == 422
    assert change(api, about_mia, owner_id=PRIYA).status_code == 422
    assert change(api, about_mia, owner_id=MIA).status_code == 403
    # Nothing of a request is done when a part of it is refused.
    assert api.tables.incidents[made]["owner_id"] is None and api.tables.history == []


def test_nobody_changes_an_incident_about_themself(api):
    made = put(api, user=SAM)
    for path, method, what in (
        ("", "PATCH", {"status": "closed", "result": "false_alarm"}),
        ("", "PATCH", {"owner_id": SAM}),
        ("", "PATCH", {"owner_id": MIA}),
        ("/notes", "POST", {"text": "It was nothing"}),
    ):
        answer = ask(api, method, f"/incidents/{made}{path}", content=what)
        assert answer.status_code == 403, what
    assert api.tables.history == [] and api.tables.incidents[made]["status"] == "new"
    assert ask(api, "GET", f"/incidents/{made}").status_code == 200  # reading is fine
    assert change(api, made, "mia", status="working").status_code == 200


def test_who_may_ask(api):
    made = put(api)
    paths = (("GET", ""), ("GET", f"/{made}"), ("PATCH", f"/{made}"), ("POST", f"/{made}/notes"))
    for method, path in paths:
        for person, status in (("priya", 403), ("ada", 403), ("stranger", 401), (None, 401)):
            answer = ask(api, method, f"/incidents{path}", person, b"x")
            assert answer.status_code == status, (method, path, person)
        # The sign-in of the edge can only read (D-064).
        edge = ask(api, method, f"/incidents{path}", "sam at the edge", b"x")
        assert edge.status_code == (200 if method == "GET" else 403)


def test_notes(api, caplog):
    caplog.set_level(logging.DEBUG)
    made = put(api)
    text = f"The key was {KEY}\u202e"
    answer = ask(api, "POST", f"/incidents/{made}/notes", content={"text": text})
    assert answer.status_code == 201
    assert [one["text"] for one in answer.json()["history"]] == ["The key was [SECRET]"]
    assert KEY not in str(api.tables.history) + caplog.text
    long = "long " * 400
    assert len(long) == 2000
    answer = ask(api, "POST", f"/incidents/{made}/notes", content={"text": long})
    assert answer.json()["history"][-1]["text"] == long.strip()
    for wrong in ({}, {"text": ""}, {"text": "  \n"}, {"text": "x" * 2001}, {"text": 1}):
        assert ask(api, "POST", f"/incidents/{made}/notes", content=wrong).json() == WRONG
    gone = f"/incidents/{new_id('inc')}/notes"
    assert ask(api, "POST", gone, content={"text": "x"}).status_code == 404


def test_the_history_store_is_away(api, monkeypatch):
    async def away(*_):
        raise HistoryError("no")

    made = put(api)
    monkeypatch.setattr(api.history, "steps", away, raising=False)
    assert ask(api, "GET", f"/incidents/{made}").status_code == 503


# The steps


@pytest.mark.parametrize(
    ("change", "kind", "result"),
    [
        ({}, "action", "stopped"),
        ({"outcome": None}, "action", "asked"),
        ({"outcome": None, "end": "succeeded"}, "action", "confirmed"),
        ({"outcome": None, "end": "failed"}, "action", "failed"),
        ({"decision": "allow", "outcome": None}, "action", "unknown"),
        ({"decision": "allow", "outcome": None, "end": "succeeded"}, "action", "ran"),
        ({"event_type": "action_finished", "decision": None, "outcome": "failed"}, "action",
         "failed"),
        ({"event_type": "prompt_submitted"}, "prompt", None),
        ({"event_type": "connector_changed", "decision": None}, "connector_changed", None),
    ],
)  # fmt: skip
def test_the_result_of_a_step(change, kind, result):
    step = incident_step(STEP | change)
    assert (step["kind"], step["result"]) == (kind, result)
    assert not {"preview", "end", "outcome", "event_type"} & set(step)


def test_the_questions_to_the_history():
    seen = []
    row = {
        "event_id": EVENT, "event_type": "action_decided", "session_id": SESSION, "moment": "x",
        "agent": "codex", "action": ACTION, "tool": '{"name":"Bash"}', "effects": ['{"a":1}'],
        "decision": "allow", "reason_code": "policy", "policy_ids": ["a.b"], "outcome": "",
    }  # fmt: skip

    def answer(request):
        seen.append(request)
        found = row if len(seen) == 1 else row | {"outcome": "succeeded"}
        return httpx.Response(200, text=json.dumps(found) + "\n")

    async def run(sessions, events):
        history = History("http://history.test", "reader", "only for tests")
        await history.close()
        history._client = httpx.AsyncClient(
            transport=httpx.MockTransport(answer), base_url="http://history.test"
        )
        try:
            return await history.steps(COMPANY, PRIYA, sessions, events)
        finally:
            await history.close()

    (step,) = asyncio.run(run([SESSION], [EVENT]))
    assert (step["tool"], step["effects"], step["outcome"]) == ({"name": "Bash"}, [{"a": 1}], None)
    assert step["end"] == "succeeded"
    first, second = (one.url.params for one in seen)
    assert first["pharos_tenant_id"] == first["param_tenant_id"] == COMPANY
    assert first["param_event_ids"] == f"['{EVENT}']" and first["param_user_id"] == PRIYA
    assert second["param_action_ids"] == f"['{ACTION}']"
    assert not any(b"preview" in one.content for one in seen)
    asyncio.run(run([], [EVENT]))  # of a device
    assert seen[2].url.params["param_session_ids"] == "['']"
    with pytest.raises(HistoryError):
        asyncio.run(run([SESSION], ["x'] OR 1"]))


# The command


def test_the_command_for_evidence(monkeypatch, capsys):
    asked = []

    class Owner:
        async def fetchval(self, query, *values):
            asked.append(values)
            return values[0] if values[0] == COMPANY else None

        async def close(self):
            pass

    async def owner(_):
        return Owner()

    monkeypatch.setattr(admin, "_owner", owner)
    monkeypatch.setattr(admin, "read_settings", Settings)
    assert admin.main(["evidence", COMPANY, "24"]) == 0
    assert admin.main(["evidence", COMPANY, "0"]) == 0
    assert asked == [(COMPANY, 24), (COMPANY, 0)]
    assert admin.main(["evidence", "ten_x", "24"]) == 1
    for wrong in ("73", "-1", "x"):
        with pytest.raises(SystemExit):
            admin.main(["evidence", COMPANY, wrong])
    assert len(asked) == 3 and "evidence: off" in capsys.readouterr().out


def test_nobody_closes_what_they_have_not_seen(api):
    made = put(api)
    seen = ask(api, "GET", f"/incidents/{made}").json()["updated_at"]
    api.tables.incidents[made]["updated_at"] = START + timedelta(seconds=1)
    closed = {"status": "closed", "result": "mistake"}
    answer = ask(api, "PATCH", f"/incidents/{made}", content=closed | {"updated_at": seen})
    assert answer.status_code == 409 and api.tables.incidents[made]["status"] == "new"
    new = ask(api, "GET", f"/incidents/{made}").json()["updated_at"]
    answer = ask(api, "PATCH", f"/incidents/{made}", content=closed | {"updated_at": new})
    assert answer.status_code == 200 and answer.json()["status"] == "closed"
