"""Reports that a stop was wrong, without databases. The live tests have the rest."""

import asyncio
import contextlib
import json
import logging
from datetime import UTC, datetime
from types import SimpleNamespace

import httpx
import pytest
from fastapi import FastAPI
from fastapi.testclient import TestClient
from starlette.exceptions import HTTPException

from pharos_server import accesslog
from pharos_server.api import reports, sessions
from pharos_server.api.app import _add_errors
from pharos_server.api.callers import ADMIN, SECURITY
from pharos_server.api.reports import clean_note, what_stopped
from pharos_server.history import Found, History
from pharos_server.ids import new_id
from pharos_server.signin import NotSignedIn, Person

COMPANY, LEO, SAM = new_id("ten"), new_id("usr"), new_id("usr")
SESSION, ACTION = new_id("ses"), new_id("act")
AT = datetime(2026, 12, 25, 10, tzinfo=UTC)
WRONG = "The request does not have the right form."
KEY = "ghp_" + "a1B2c3D4e5F6" * 3  # made up
WORD = "Tr0ub" + "4dor-39x"  # made up
SHELL = {"kind": "shell", "name": "Bash", "mcp_server": None}


def event(kind, decision=None, *policies, reason="policy", tool=SHELL):
    verdict = {"decision": decision, "reason_code": reason, "policy_ids": list(policies)}
    return {"event_type": kind, "verdict": verdict if decision else None, "tool": tool}


STOPPED = event("action_decided", "deny", "flow.private_data_out")
ALLOWED = event("action_decided", "allow", "base.allow")
RAN = event("action_finished")


# What can be reported


def test_what_stopped_an_action():
    assert what_stopped([STOPPED]) == {
        "policy_ids": ["flow.private_data_out"],
        "reason_code": "policy",
        "tool_kind": "shell",
        "tool_name": "Bash",
        "mcp_server": None,
    }
    # Somebody was asked, and it ran.
    assert what_stopped([STOPPED, RAN])["policy_ids"] == ["flow.private_data_out"]
    # The answer was held back. What allowed the action is not the reason.
    held = event("action_finished", "deny", "result.no_secrets", reason="degraded")
    found = what_stopped([ALLOWED, held])
    assert (found["policy_ids"], found["reason_code"]) == (["result.no_secrets"], "degraded")
    assert what_stopped([STOPPED, held, held])["policy_ids"] == [
        "flow.private_data_out",
        "result.no_secrets",
    ]
    message = what_stopped([event("prompt_submitted", "deny", "prompt.no_secrets", tool=None)])
    assert message["tool_kind"] is message["tool_name"] is None
    strange = {"kind": "mcp_tool", "name": "a\0b", "mcp_server": "\0c"}
    found = what_stopped([event("action_decided", "deny", tool=strange)])
    assert (found["tool_name"], found["mcp_server"]) == ("ab", "c")


@pytest.mark.parametrize(
    ("events", "status"),
    [
        ([], 404),
        ([ALLOWED], 404),  # nothing says that it ran
        ([event("prompt_submitted", "allow", tool=None)], 404),
        ([ALLOWED, RAN], 409),
        ([RAN], 409),
        ([ALLOWED, event("action_finished", "transform")], 409),  # only cleaned
    ],
)
def test_what_was_not_stopped(events, status):
    with pytest.raises(HTTPException) as problem:
        what_stopped(events)
    assert problem.value.status_code == status


# The note


def test_a_note_loses_its_secrets():
    assert clean_note(f"I only used {KEY} here") == "I only used [SECRET] here"
    twice = clean_note(f"password: {WORD} and {KEY}")
    assert "Tr0ub4dor" not in twice and KEY not in twice and twice.count("[SECRET]") == 2
    # A sign that nobody sees must not hide a key.
    assert clean_note(f"{KEY[:10]}\x00{KEY[10:]}") == "[SECRET]"
    assert KEY not in clean_note(f"{KEY[:10]}\u202e{KEY[10:]}")


def test_strange_signs_in_a_note():
    assert clean_note("a\0b\x1b[2J\u202ec\u2066d\x85") == "ab[2Jcd"
    assert clean_note(" one\r\n\ttwo\n") == "one\n\ttwo"
    same = "यह ग़लत था \U0001f468\u200d\U0001f469 你好"
    assert clean_note(same) == same
    for nothing in (None, "", " \n ", "\0"):
        assert clean_note(nothing) is None


def test_a_note_never_gets_too_long():
    note = "\n".join(f"pwd=x{number}Q" for number in range(60))[: reports.MAX_NOTE]
    assert 0 < len(clean_note(note)) <= reports.MAX_NOTE


# The endpoints


class SignIn:
    async def person(self, token):
        people = {"sam": (SAM, {SECURITY}), "ada": (new_id("usr"), {ADMIN}), "leo": (LEO, set())}
        if token not in people:
            raise NotSignedIn
        user_id, roles = people[token]
        return Person(COMPANY, user_id, (), frozenset(roles))


class Events:
    def __init__(self):
        self.events, self.asked = [STOPPED], []

    async def action(self, *asked):
        self.asked.append(asked)
        return self.events

    async def session(self, *_):
        return Found([], 0, None)


class Database:
    """Knows one session of leo, and at most one report. The live tests check the queries."""

    def __init__(self):
        self.report, self.made, self.log, self.owner = None, 0, [], LEO

    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        assert tenant_id == COMPANY
        yield self

    async def execute(self, query, *values):
        if "INSERT INTO access_log" in query:
            self.log.append(dict(zip(accesslog.COLUMNS, values, strict=True)))

    def lines(self):
        """Return the access log, without what is empty."""
        return [{name: value for name, value in one.items() if value} for one in self.log]

    async def fetchval(self, query, *values):
        if "count(*)" in query:
            return self.made
        return 1 if values[1:] == (LEO, SESSION) else None

    async def fetchrow(self, query, *values):
        if "INSERT INTO reports" in query:
            names = ("tenant_id", "user_id", "session_id", "action_id", "note", "policy_ids")
            names += ("reason_code", "report_id", "tool_kind", "tool_name", "mcp_server")
            self.report = dict(zip(names, values, strict=True))
            self.report |= {"at": AT, "result": None, "closed_at": None, "name": "Leo Test"}
        elif self.report and "WITH report" in query:
            if values[1] != self.report["report_id"]:
                return None
            self.report |= {"result": values[2], "closed_at": AT}
        elif self.report:
            self.report |= {"note": values[4], "result": None, "closed_at": None}
        return self.report

    async def fetch(self, query, *_):
        if "FROM sessions" in query:
            names = "session_id parent_session_id user_id name device_ids agent started_at"
            row = dict.fromkeys(f"{names} last_event_at ended_at stopped labels".split())
            times = {"started_at": AT, "last_event_at": AT}
            return [row | times | {"session_id": SESSION, "user_id": self.owner}]
        if "policy_words" in query:
            return []
        if "unnest" in query:
            return [{"policy_id": "flow.private_data_out", "open": 1}]
        return [self.report] * 2 if self.report else []


@pytest.fixture
def api():
    app = FastAPI()
    outside = SimpleNamespace(sign_in=SignIn(), database=Database(), history=Events())
    app.state.services = outside
    app.include_router(reports.router, prefix="/api/v1")
    app.include_router(sessions.router, prefix="/api/v1")
    _add_errors(app)
    with TestClient(app, raise_server_exceptions=False) as client:
        client.outside = outside
        yield client


def ask(api, method, path="/reports", person="leo", content=None, **more):
    headers = {"Authorization": f"Bearer {person}"} if person else {}
    return api.request(method, f"/api/v1{path}", headers=headers, content=content, **more)


def send(api, person="leo", **changes):
    wanted = {"session_id": SESSION, "action_id": ACTION, **changes}
    return ask(api, "POST", person=person, content=json.dumps(wanted))


def test_a_report_and_the_same_one_again(api):
    made = send(api, note=f"the key was {KEY}")
    assert made.status_code == 201
    first = made.json()
    assert set(first) == {"report_id", "status", "result", "at"}
    assert (first["status"], first["result"]) == ("open", None)
    assert first["at"] == "2026-12-25T10:00:00.000Z"
    assert api.outside.database.report["note"] == "the key was [SECRET]"
    assert api.outside.history.asked == [(COMPANY, SESSION, LEO, ACTION)]

    path = f"/reports/{first['report_id']}"
    closed = ask(api, "PATCH", path, "sam", b'{"result": "stop_was_right"}')
    assert closed.status_code == 200
    assert closed.json() == {
        "report_id": first["report_id"],
        "at": "2026-12-25T10:00:00.000Z",
        "user": {"id": LEO, "name": "Leo Test"},
        "session_id": SESSION,
        "action_id": ACTION,
        "policy_ids": ["flow.private_data_out"],
        "reason_code": "policy",
        "tool": SHELL,
        "note": "the key was [SECRET]",
        "status": "closed",
        "result": "stop_was_right",
        "closed_at": "2026-12-25T10:00:00.000Z",
    }
    assert api.outside.database.lines() == [
        {
            "tenant_id": COMPANY,
            "user_id": SAM,
            "action": "close_report",
            "owner_id": LEO,
            "session_id": SESSION,
            "report_id": first["report_id"],
        }
    ]

    api.outside.database.made = reports.MOST  # the same one again is no new report
    again = send(api)
    assert (again.status_code, again.json()) == (200, first)
    assert api.outside.database.report["note"] is None


def test_the_limit(api):
    api.outside.database.made = reports.MOST - 1
    assert send(api).status_code == 201
    api.outside.database.report, api.outside.database.made = None, reports.MOST
    assert send(api).status_code == 429
    assert api.outside.database.report is None


def test_only_the_own_stops(api):
    unknown = send(api, action_id=new_id("act"), session_id=new_id("ses"))
    assert unknown.status_code == 404 and not api.outside.history.asked
    other = send(api, person="sam")  # the role gives no right to it
    api.outside.history.events = []
    missing = send(api)
    assert unknown.json() == other.json() == missing.json()
    api.outside.history.events = [ALLOWED, RAN]
    assert send(api).status_code == 409
    assert api.outside.database.report is None


def test_the_list(api):
    send(api)
    found = ask(api, "GET", person="sam").json()
    assert set(found) == {"reports", "policies", "next_cursor"}
    assert found["policies"] == [{"policy_id": "flow.private_data_out", "open": 1}]
    assert found["next_cursor"] is None
    # Two reports of one person
    line = {"tenant_id": COMPANY, "user_id": SAM, "action": "list_reports"}
    assert api.outside.database.lines() == [line | {"people": [LEO]}]
    api.outside.database.report["user_id"] = SAM
    assert ask(api, "GET", person="sam").json()["reports"]
    assert len(api.outside.database.log) == 1  # only the own ones
    api.outside.database.report = None
    assert ask(api, "GET", person="sam").json()["reports"] == []
    assert api.outside.database.lines()[1:] == [line]
    send(api)
    cursor = ask(api, "GET", "/reports?limit=1", "sam").json()["next_cursor"]
    assert ask(api, "GET", "/reports", "sam", params={"cursor": cursor}).status_code == 200
    for wrong in ("status=x", "limit=0", "limit=201", "cursor=x", "cursor=%00"):
        assert ask(api, "GET", f"/reports?{wrong}", "sam").status_code == 422, wrong


@pytest.mark.parametrize(
    ("person", "status"), [("leo", 403), ("ada", 403), ("stranger", 401), (None, 401)]
)
def test_only_the_security_group(api, person, status):
    # Who asks is checked before what is asked.
    for method, path in (("GET", "/reports?limit=0"), ("PATCH", "/reports/{report_id}")):
        assert ask(api, method, path, person, b"x").status_code == status
    if status == 401:
        assert send(api, person).status_code == 401


def test_bad_requests(api, caplog):
    caplog.set_level(logging.DEBUG)
    start = f'{{"session_id": "{SESSION}", "action_id": "{ACTION}", "note": '
    for content, status in (
        (b"", 422),
        (b"[]", 422),
        (b"private", 422),
        (f'{start}"private \\ud800"}}', 422),
        (f"{start}7}}", 422),
        (f'{start}"{"p" * 501}"}}', 422),
        (f'{start}"private", "note": "x"}}', 422),
        (f'{{"session_id": "private\\u0000", "action_id": "{ACTION}"}}', 422),
        (b"x" * (17 << 10), 413),
    ):
        answer = ask(api, "POST", content=content)
        assert answer.status_code == status, content[:40]
        assert status != 422 or answer.json() == {"title": WRONG, "status": 422}
    assert api.outside.database.report is None
    assert ask(api, "PATCH", "/reports/x", "sam", b'{"result": "other"}').status_code == 422
    path = f"/reports/{new_id('rep')}"
    for content in (b"{}", b'{"result": null}', b'{"result": "private"}'):
        assert ask(api, "PATCH", path, "sam", content).status_code == 422
    assert ask(api, "PATCH", path, "sam", b'{"result": "other"}').status_code == 404
    assert send(api, note="\U0001f600" * 500).status_code == 201  # characters, not bytes
    assert "private" not in caplog.text and "\U0001f600" not in caplog.text


def test_a_session_shows_the_own_reports_only(api):
    made = send(api).json()
    path = f"/sessions/{SESSION}"
    assert ask(api, "GET", path).json()["reports"] == {ACTION: made}
    headers = {"Authorization": "Bearer sam", "Pharos-Reason": "Looking into it"}
    assert api.get(f"/api/v1{path}", headers=headers).json()["reports"] == {}


def test_the_question_to_the_history():
    seen = []

    def answer(request):
        seen.append(request)
        row = {"event_type": "action_decided", "verdict": '{"decision":"deny"}', "tool": "null"}
        return httpx.Response(200, text=json.dumps(row) + "\n")

    async def run():
        history = History("http://history.test", "reader", "only for tests")
        await history.close()
        history._client = httpx.AsyncClient(
            transport=httpx.MockTransport(answer), base_url="http://history.test"
        )
        try:
            return await history.action(COMPANY, SESSION, LEO, ACTION)
        finally:
            await history.close()

    assert asyncio.run(run()) == [
        {"event_type": "action_decided", "verdict": {"decision": "deny"}, "tool": None}
    ]
    given = seen[0].url.params
    assert given["pharos_tenant_id"] == given["param_tenant_id"] == COMPANY
    assert (given["param_user_id"], given["param_action_id"]) == (LEO, ACTION)
