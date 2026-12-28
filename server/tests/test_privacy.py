"""My activity, exports, requests to delete data and the access log, without databases. The
live tests have the real queries."""

import ast
import asyncio
import base64
import contextlib
import json
import logging
import re
from datetime import UTC, datetime, timedelta
from pathlib import Path
from types import SimpleNamespace

import httpx
import privacy_routes
import pytest
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from fastapi import FastAPI
from fastapi.testclient import TestClient

import pharos_server
from pharos_server import accesslog, privacy
from pharos_server.api import app as whole_app
from pharos_server.api import export, overview
from pharos_server.api import privacy as endpoints
from pharos_server.api.app import _add_errors
from pharos_server.api.callers import ADMIN, PRIVACY, SECURITY, read_reason
from pharos_server.api.sessions import write_cursor
from pharos_server.database import Database
from pharos_server.history import History, HistoryError, PersonPlace
from pharos_server.ids import new_id
from pharos_server.signin import NotSignedIn, Person
from pharos_server.story import exported

COMPANY, OTHER_COMPANY = new_id("ten"), new_id("ten")
NOW = datetime(2026, 12, 26, 10, tzinfo=UTC)
DAY = timedelta(days=1)
WRONG = {"title": "The request does not have the right form.", "status": 422}
KEY = "ghp_" + "a1B2c3D4e5F6" * 3  # made up
REASON = "The person asked for it"
PEOPLE = {
    name: Person(company, new_id("usr"), (), frozenset(roles), client)
    for name, roles, client, company in (
        ("priya", (), "pharos-dashboard", COMPANY),
        ("sam", (SECURITY,), "pharos-dashboard", COMPANY),
        ("ada", (ADMIN,), "pharos-dashboard", COMPANY),
        ("mira", (PRIVACY,), "pharos-dashboard", COMPANY),
        ("omar", (PRIVACY,), "pharos-dashboard", COMPANY),
        ("noel", (PRIVACY,), "pharos-dashboard", OTHER_COMPANY),
    )
}
PRIYA, SAM, ADA, MIRA, OMAR = (
    PEOPLE[name].user_id for name in ("priya", "sam", "ada", "mira", "omar")
)
NAMES = {one.user_id: name.title() for name, one in PEOPLE.items()}


class SignIn:
    async def person(self, token):
        name, _, where = token.partition(" at the ")
        if name not in PEOPLE:
            raise NotSignedIn
        one = PEOPLE[name]
        client = "pharos-edge" if where else one.client
        return Person(one.tenant_id, one.user_id, one.groups, one.roles, client)


class Row(dict):
    """A row where a test does not care about the other columns."""

    def __missing__(self, _):
        return None


class Tables:
    """Knows only the queries of these modules."""

    def __init__(self):
        self.log, self.erasures, self.stops, self.incidents = [], [], [], []
        self.exports, self.busy, self.turns, self.failing = 0, False, [], None
        self.tenant_id = None
        self.about_mira = []  # incidents

    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        self.tenant_id = tenant_id
        yield self

    async def take_turn(self, name, _):
        if self.busy:
            return None
        self.turns.append(name)
        return name

    async def end_turn(self, turn, _):
        self.turns.remove(turn)

    def line(self, action, by=SAM, days=8.0, owner=PRIYA, people=(), **more):
        names = dict.fromkeys(accesslog.IDS)
        self.log.append(
            {
                "at": NOW - days * DAY, "access_id": len(self.log) + 1, "user_id": by,
                "action": action, "owner_id": owner, "people": list(people), "reason": None,
                **names, **more,
            }
        )  # fmt: skip

    def written(self):
        """Return what the code wrote, without what is empty."""
        return [
            {name: value for name, value in one.items() if value}
            for one in self.log
            if "tenant_id" in one
        ]

    def _erasure(self, row):
        names = (
            ("user_id", "name"),
            ("asked_by", "asked_by_name"),
            ("decided_by", "decided_by_name"),
        )
        return row | {name: NAMES.get(row[one]) for one, name in names}

    def _of_company(self):
        return [one for one in self.erasures if one["tenant_id"] == self.tenant_id]

    def _open_incidents(self, user_id):
        return [one["created_at"] for one in self.incidents if one["user_id"] == user_id]

    async def execute(self, query, *values):
        if query == accesslog._INSERT:
            line = dict(zip(accesslog.COLUMNS, values, strict=True))
            self.log.append(line | {"at": NOW, "access_id": len(self.log) + 1})
        elif "INSERT INTO erasures" in query:
            names = ("tenant_id", "erasure_id", "user_id", "asked_by", "note")
            empty = dict.fromkeys(("answer", "decided_by", "decided_at", "done_at"))
            row = dict(zip(names, values, strict=True)) | empty
            self.erasures.append(row | {"asked_at": NOW, "status": "waiting", "person_left": False})
        elif "UPDATE erasures SET status = $3" in query:
            (row,) = [one for one in self._of_company() if one["erasure_id"] == values[1]]
            names = ("status", "decided_by", "answer", "person_left")
            row |= dict(zip(names, values[2:], strict=True)) | {"decided_at": NOW}
        else:
            assert "pg_advisory_xact_lock" in query, query

    async def fetchval(self, query, *values):
        if "count(*) FROM access_log" in query:
            return self.exports
        if "count(*) FROM erasures" in query:
            return sum(one["status"] == "waiting" for one in self._of_company())
        if "FROM users" in query:
            known = {one.user_id for one in PEOPLE.values() if one.tenant_id == values[0]}
            return values[1] in known or None
        if "EXISTS" in query:
            return bool(self._open_incidents(values[1]) or values[1] in self.stops)
        for one in self._of_company():
            if "status = 'withdrawn'" in query:
                if (one["user_id"], one["status"]) == (values[1], "waiting"):
                    one["status"] = "withdrawn"
                    return one["erasure_id"]
            elif "status = 'approved'" in query:
                if (one["user_id"], one["status"]) == (values[1], "approved"):
                    return 1
            else:
                assert "FOR UPDATE" in query, query
                if (one["erasure_id"], one["status"]) == (values[1], "waiting"):
                    return 1
        return None

    async def fetchrow(self, query, *values):
        if "FROM users AS person JOIN tenants" in query:
            name = NAMES[values[1]]
            mail = f"{name.lower()}@example.com"
            return Row(name=name, email=mail, groups=["finance"], company="Acme")
        if "FROM chat_accounts" in query:
            return None
        if "AS oldest_sessions" in query:
            return Row(
                sessions=2, oldest_sessions=NOW, reports=0, approvals=1, oldest_approvals=NOW
            )
        rows = [one for one in self._of_company() if one["user_id"] == values[1]]
        if "FILTER" in query:
            return {
                "open": sum(one["status"] in ("waiting", "approved") for one in rows),
                "own": sum(one["asked_by"] == one["user_id"] for one in rows),
            }
        if "LIMIT 1" in query:
            return self._erasure(rows[-1]) if rows else None
        rows = [one for one in self._of_company() if one["erasure_id"] == values[1]]
        return self._erasure(rows[0]) if rows else None

    async def fetch(self, query, *values):
        if self.failing and self.failing in query:
            raise OSError("private")
        if query == privacy._LOOKS:
            _, user_id, actions, until, limit, skip = values
            end = min([NOW - 7 * DAY, *(one - DAY / 1e9 for one in self._open_incidents(user_id))])
            found = [
                one for one in self.log
                if user_id in (one["owner_id"], *one["people"]) and one["user_id"] != user_id
                and one["action"] in actions and one["at"] <= end
                and (until is None or one["at"] <= until)
            ]  # fmt: skip
            found.sort(key=lambda one: (one["at"], one["access_id"]), reverse=True)
            return found[skip:][:limit]
        if "FROM access_log AS line" in query:
            limit, me = values[8 if len(values) == 10 else 4], values[-1]
            skip = values[3] if len(values) == 10 else 0
            by, about, action = (
                (values[4], values[1], values[5]) if len(values) == 10 else (None, values[1], None)
            )
            place = lambda one: (one["at"], one["access_id"])  # noqa: E731
            found = [
                one for one in self.log
                if by in (None, one["user_id"]) and action in (None, one["action"])
                and (about is None or about in (one["owner_id"], *one["people"]))
                and (values[2] is None or (one["at"] <= values[2] if len(values) == 10
                    else place(one) < values[2:4]))
                and (len(values) == 10 or one["user_id"] != about)
                and (one["user_id"] == me or (one["owner_id"] != me and one["people"] != [me]
                    and one.get("incident_id") not in self.about_mira))
            ]  # fmt: skip
            return sorted(found, key=place, reverse=True)[skip:][:limit]
        if "FROM vendor_people" in query:
            return [{"vendor": "claude_enterprise", "account": "user_1"}]
        if any(f"FROM {one}" in query for one in ("approval_decisions", "stops", "policy_changes")):
            return []
        if "SELECT user_id, name FROM users" in query:
            return [{"user_id": one, "name": NAMES[one]} for one in values[1] if one in NAMES]
        if "FROM users AS person" in query:
            return [
                {"user_id": one, "name": name, "email": f"{name}@example.com", "last_seen_at": NOW}
                for one, name in NAMES.items() if values[1].lower() in name.lower()
            ]  # fmt: skip
        if "FROM erasures" in query and len(values) == 2:  # for an export
            return [self._erasure(o) for o in self._of_company() if o["user_id"] == values[1]]
        if "FROM erasures" in query:
            rows = [one for one in self._of_company() if one["status"] in values[1]]
            place = lambda one: (one["asked_at"], one["erasure_id"])  # noqa: E731
            rows = [one for one in rows if values[2] is None or place(one) < values[2:4]]
            return [self._erasure(one) for one in sorted(rows, key=place, reverse=True)][
                : values[4]
            ]
        if query == export._INCIDENTS:
            return [
                Row(incident_id=new_id("inc"), rules=["leak.packed@1"], severity="high",
                    status="new", session_ids=[], event_ids=[], first_at=NOW, last_at=NOW,
                    created_at=NOW, updated_at=NOW)
                for _ in self._open_incidents(values[1])
            ]  # fmt: skip
        known = (
            "FROM devices",
            "FROM retention",
            "FROM sessions",
            "FROM reports",
            "FROM approvals",
        )
        assert any(one in query for one in known), query
        return []


EVENT = {
    "event_id": new_id("evt"), "event_type": "action_decided", "session": {"id": new_id("ses")},
    "occurred_at": "2026-12-25T10:00:00.000Z", "received_at": "2026-12-25T10:00:01.000Z",
    "actor": {"device_id": new_id("dev"), "user_id": PRIYA}, "agent": {"product": "codex"},
    "action_id": new_id("act"), "tool": None, "effects": [], "labels_added": [],
    "content": {"preview": "git status", "evidence_id": new_id("evd"), "fingerprint": "secret"},
    "verdict": {"decision": "allow", "reason_code": "policy", "policy_ids": ["base.allow"],
        "silent_policy_ids": ["watched.quietly"], "approval_id": None, "degraded": False},
    "outcome": None,
}  # fmt: skip


class Events:
    """Gives two parts of events, or fails."""

    def __init__(self):
        self.problem, self.wait, self.problem_at = None, 0, None

    async def person_numbers(self, tenant_id, user_id):
        await asyncio.sleep(self.wait)
        if self.problem:
            raise self.problem
        some = {"count": 3, "oldest_at": "2026-12-01T00:00:00.000Z"}
        return {"events": some, "previews": some | {"count": 1}}

    async def person_events(self, tenant_id, user_id, after=None, most=500):
        if self.problem_at == (after is not None):
            raise HistoryError("away")
        return [EVENT], None if after else PersonPlace("ses", "dev", 1, "evt")


@pytest.fixture
def api(monkeypatch):
    async def data_map(history, tenant_id, user_id, days):
        if history.problem:
            raise history.problem
        return {"from": "x", "agents": [], "places": [], "more_places": 0, "asked": [user_id, days]}

    monkeypatch.setattr(endpoints, "data_map", data_map)
    app = FastAPI()
    app.state.services = SimpleNamespace(
        database=Tables(), sign_in=SignIn(), history=Events(),
        decision_clients=frozenset({"pharos-dashboard"}),
    )  # fmt: skip
    app.include_router(endpoints.router, prefix="/api/v1")
    app.include_router(overview.router, prefix="/api/v1")
    _add_errors(app)
    client = TestClient(app, raise_server_exceptions=False)
    client.tables, client.history = app.state.services.database, app.state.services.history
    return client


def ask(api, method, path, person="mira", content=None, reason=None, **more):
    if isinstance(content, dict):
        content = json.dumps(content)
    headers = {"Authorization": f"Bearer {person}"} if person else {}
    if reason:
        headers["Pharos-Reason"] = reason
    return api.request(method, f"/api/v1{path}", headers=headers, content=content, **more)


# Who may do what

OWN = [("GET", "/me/activity"), ("GET", "/me/looks")]
OWN_AT_DASHBOARD = [("POST", "/me/export"), ("POST", "/me/erasure"), ("DELETE", "/me/erasure")]
OFFICER = [
    ("GET", "/erasures"), ("POST", "/erasures"), ("GET", "/people?q=pri"), ("GET", "/access-log"),
    ("POST", f"/erasures/{new_id('ers')}/decision"), ("POST", f"/people/{PRIYA}/export"),
]  # fmt: skip


def test_everything_needs_a_sign_in(api):
    for method, path in [*OWN, *OWN_AT_DASHBOARD, *OFFICER, ("GET", "/retention")]:
        for person in (None, "stranger"):
            assert ask(api, method, path, person, b"x").status_code == 401, path
    assert api.tables.log == [] and api.tables.erasures == []


def test_only_the_privacy_officer(api):
    for method, path in OFFICER:
        for person in ("priya", "sam", "ada"):
            answer = ask(api, method, path, person, b"x", REASON)
            assert answer.status_code == 403, (path, person)
    for person, status in (("priya", 403), ("sam", 403), ("ada", 200), ("mira", 200)):
        assert ask(api, "GET", "/retention", person).status_code == status
    assert api.tables.log == []


def test_a_token_that_was_not_made_for_the_dashboard(api):
    for method, path in [*OWN_AT_DASHBOARD, *OFFICER]:
        answer = ask(api, method, path, "mira at the edge", b"{}", REASON)
        assert answer.status_code == 403, path
    for method, path in OWN:
        assert ask(api, method, path, "priya at the edge").status_code == 200
    assert api.tables.log == api.tables.turns == []


def test_who_is_signed_in(api):
    assert ask(api, "GET", "/me").json()["roles"] == [PRIVACY]


def test_another_company(api):
    made = ask(api, "POST", "/me/erasure", "priya", {}).json()["erasure_id"]
    content = {"decision": "approved", "answer": "We delete all of it"}
    assert ask(api, "POST", f"/erasures/{made}/decision", "noel", content).status_code == 404
    content = {"user_id": PRIYA, "note": "She is not here any more"}
    assert ask(api, "POST", "/erasures", "noel", content).status_code == 404
    assert ask(api, "POST", f"/people/{PRIYA}/export", "noel", reason=REASON).status_code == 404
    assert ask(api, "GET", "/erasures", "noel").json()["erasures"] == []
    assert api.tables.turns == [] and api.tables.erasures[0]["status"] == "waiting"


# My activity


def test_my_activity(api):
    found = ask(api, "GET", "/me/activity", "priya").json()
    assert set(found) == {
        "person", "company", "devices", "kept", "map", "erasure", "notice_url"
    }  # fmt: skip
    assert found["person"] == {
        "id": PRIYA, "name": "Priya", "email": "priya@example.com", "groups": ["finance"]
    }  # fmt: skip
    assert found["company"] == {"id": COMPANY, "name": "Acme"} and found["erasure"] is None
    assert [(one["kind"], one["days"], one["count"]) for one in found["kept"]] == [
        ("previews", 30, 1), ("events", 400, 3), ("sessions", 400, 2), ("reports", 180, 0),
        ("approvals", 400, 1),
    ]  # fmt: skip
    assert found["kept"][2]["oldest_at"] == "2026-12-26T10:00:00.000Z"
    assert found["kept"][3]["oldest_at"] is None
    assert found["map"]["asked"] == [PRIYA, 30]
    assert api.tables.log == []


@pytest.mark.parametrize("how", ["away", "slow"])
def test_my_activity_without_the_history(api, monkeypatch, how):
    monkeypatch.setattr(endpoints, "_HISTORY_TIME", 0.05)
    api.history.problem = HistoryError("away") if how == "away" else None
    api.history.wait = 5 if how == "slow" else 0
    found = ask(api, "GET", "/me/activity", "priya").json()
    assert [one["count"] for one in found["kept"]] == [None, None, 2, 0, 1]
    assert (found["map"] is None) == (how == "away")


def test_an_open_incident_changes_nothing_on_the_page(api):
    before = ask(api, "GET", "/me/activity", "priya").text
    api.tables.incidents.append({"user_id": PRIYA, "created_at": NOW - 3 * DAY})
    assert ask(api, "GET", "/me/activity", "priya").text == before


# Looks


def test_looks_come_late_and_without_a_name(api):
    api.tables.line("open_session", days=6.9)
    api.tables.line("open_session", reason="private", session_id="private")
    api.tables.line("list_sessions", days=9, owner=None, people=[ADA, PRIYA])
    api.tables.line("open_approval", by=ADA, days=10)
    api.tables.line("export_person", by=MIRA, days=11)
    api.tables.line("export_own", by=PRIYA, days=12)  # what they did themself
    api.tables.line("open_session", days=13, owner=ADA)  # about somebody else
    answer = ask(api, "GET", "/me/looks", "priya")
    found = answer.json()
    assert (found["days"], found["next_cursor"]) == (7, None)
    assert found["looks"][0]["at"] == "2026-12-18T10:00:00.000Z"
    assert [set(one) for one in found["looks"]] == [{"at", "what", "by"}] * 4
    assert [(one["what"], one["by"]) for one in found["looks"]] == [
        ("session", "security"), ("list", "security"), ("approval", "approver"),
        ("export", "privacy"),
    ]  # fmt: skip
    assert "private" not in answer.text and SAM not in answer.text


def test_no_look_since_an_open_incident_was_opened(api):
    for days in (20, 15, 9, 8):
        api.tables.line("open_incident" if days < 10 else "open_session", days=days)
    everything = ask(api, "GET", "/me/looks?limit=2", "priya").json()
    assert everything["next_cursor"] and len(everything["looks"]) == 2
    api.tables.incidents.append({"user_id": PRIYA, "created_at": NOW - 10 * DAY})
    found = ask(api, "GET", "/me/looks?limit=2", "priya").json()
    assert [one["what"] for one in found["looks"]] == ["session", "session"]
    assert found["next_cursor"] is None and found["days"] == 7  # nothing says that more exists


def test_the_pages_of_looks(api):
    for days in (8, 9, 9, 9, 9, 9, 10):  # five at exactly the same time
        api.tables.line("open_session", days=days)
    for limit in (1, 2, 3, 200):
        seen, cursor = [], None
        while cursor or not seen:
            more = {"cursor": cursor} if cursor else {}
            answer = ask(api, "GET", "/me/looks", "priya", params={"limit": limit, **more})
            seen += answer.json()["looks"]
            cursor = answer.json()["next_cursor"]
        assert len(seen) == 7, limit
        assert [one["at"][:10] for one in seen] == ["2026-12-18", *["2026-12-17"] * 5, "2026-12-16"]


def test_every_action_has_an_owner():
    """Each action either shows data of somebody, or is on the short list that does not."""
    whats = {"session", "list", "approval", "report", "incident", "evidence", "stop", "export"}
    assert {what for what, _ in accesslog.LOOKS.values()} == whats | {"erasure", "access_log"}
    assert {by for _, by in accesslog.LOOKS.values()} == {"security", "approver", "privacy"}
    assert not accesslog.LOOKS.keys() & {"export_own", "withdraw_erasure"}
    root = Path(pharos_server.__file__).parent
    used = set()
    for path in root.rglob("*.py"):
        for one in ast.walk(ast.parse(path.read_text(encoding="utf-8"))):
            name = getattr(getattr(one, "func", None), "id", "")
            if isinstance(one, ast.Call) and name in ("write_down", "_write_down", "write_list"):
                used |= {a.value for a in one.args if isinstance(a, ast.Constant)}
    assert used - {None} <= accesslog.ACTIONS
    assert accesslog.ACTIONS - used == {"export_own", "export_person"}  # chosen in one line


# The access log


def test_the_function_that_writes():
    tables, sam = Tables(), PEOPLE["sam"]

    async def run():
        await accesslog.write_down(
            tables, sam, "open_session", owner_id=PRIYA, people=[ADA, SAM, None, ADA, PRIYA],
            reason=REASON, session_id="ses_1",
        )  # fmt: skip
        with pytest.raises(TypeError):
            await accesslog.write_down(tables, sam, "open_session", note="private")
        await accesslog.write_list(tables, sam, "list_stops", [SAM, SAM])  # only the own data
        await accesslog.write_list(tables, sam, "list_stops", [])
        await accesslog.write_list(tables, sam, "list_stops", [None, SAM])

    asyncio.run(run())
    first, *rest = tables.written()
    assert (first["owner_id"], first["people"], first["session_id"]) == (PRIYA, [ADA], "ses_1")
    assert [(one["action"], one.get("people")) for one in rest] == [("list_stops", None)] * 2


def test_the_log(api):
    api.tables.line("open_session", reason=REASON, session_id="ses_1")
    api.tables.line("list_sessions", days=9, owner=None, people=[f"usr_{n}" for n in range(25)])
    found = ask(api, "GET", "/access-log").json()
    assert set(found) == {"lines", "next_cursor"} and found["next_cursor"] is None
    first, second = found["lines"]
    assert set(first) == {"at", "by", "action", "about", "about_more", "reason", *accesslog.IDS}
    assert first["by"] == {"id": SAM, "name": "Sam"} and first["reason"] == REASON
    assert first["about"] == [{"id": PRIYA, "name": "Priya"}] and first["about_more"] == 0
    assert (len(second["about"]), second["about_more"]) == (20, 5)
    (written,) = api.tables.written()
    assert written["action"] == "show_access_log" and {PRIYA, SAM} <= set(written["people"])
    assert len(written["people"]) == 22 and MIRA not in written["people"]
    # Now there is a line about that, too.
    assert ask(api, "GET", "/access-log").json()["lines"][0]["action"] == "show_access_log"


def test_the_filters_of_the_log(api):
    api.tables.line("open_session")
    api.tables.line("list_sessions", by=ADA, owner=None, people=[PRIYA])
    api.tables.line("list_stops", owner=None)

    def see(**query):
        lines = ask(api, "GET", "/access-log", params=query).json()["lines"]
        return [one["action"] for one in lines if one["action"] != "show_access_log"]

    assert see() == ["list_stops", "list_sessions", "open_session"]
    assert see(by=SAM) == ["list_stops", "open_session"]
    assert see(about=PRIYA) == ["list_sessions", "open_session"]
    assert see(action="open_session") == ["open_session"]
    page = ask(api, "GET", "/access-log", params={"by": SAM, "limit": 1}).json()
    more = {"by": SAM, "cursor": page["next_cursor"]}
    assert see(**more) == ["open_session"]


def test_the_log_says_nothing_about_the_reader(api):
    """Otherwise a privacy officer could see an open incident about themself."""
    api.tables.line("open_incident", owner=MIRA)
    api.tables.line("list_incidents", owner=None, people=[MIRA])
    api.tables.line("list_sessions", owner=None, people=[MIRA, PRIYA])
    answer = ask(api, "GET", "/access-log")
    (line,) = answer.json()["lines"]
    # A stop of somebody else can name the incident as well.
    api.tables.about_mira.append("inc_mira")
    api.tables.line("make_stop", incident_id="inc_mira")
    api.tables.line("open_incident", owner=MIRA, people=[PRIYA])
    seen = ask(api, "GET", "/access-log").json()["lines"]
    assert {one["action"] for one in seen} == {"show_access_log", "list_sessions"}
    file = read(ask(api, "POST", f"/people/{PRIYA}/export", reason=REASON))
    assert "open_incident" not in str(file) and "make_stop" not in str(file)
    assert line["action"] == "list_sessions"
    assert [one["id"] for one in line["about"]] == [PRIYA] and line["about_more"] == 0
    assert ask(api, "GET", f"/access-log?about={MIRA}").status_code == 403


def test_the_place_in_the_log_does_not_count_what_is_hidden(api):
    def cursors():
        found, query = [], {"by": SAM, "limit": 1}
        while cursor := ask(api, "GET", "/access-log", params=query).json()["next_cursor"]:
            found.append(base64.urlsafe_b64decode(cursor))
            query["cursor"] = cursor
        return found

    for days in range(4):
        api.tables.line("open_session", days=days)
    before = cursors()
    api.tables.log = [one for one in api.tables.log if one["action"] == "open_session"]
    for _ in range(3):
        api.tables.line("open_incident", owner=MIRA, days=2)
    assert len(before) == 3 and cursors() == before


@pytest.mark.parametrize(
    "query",
    ["limit=0", "limit=201", "cursor=x", "cursor=%00", f"cursor={'x' * 201}", "by=x", "about=x%00",
     "action=drop", "action=", f"action={'a' * 5000}", "from=x", "to=yesterday"],
)  # fmt: skip
def test_wrong_filters_of_the_log(api, query):
    answer = ask(api, "GET", f"/access-log?{query}")
    assert answer.status_code == 422 and answer.json() == WRONG or "cursor" in answer.text
    assert answer.status_code == 422 and api.tables.log == []


def test_wrong_cursors(api):
    moment = NOW.isoformat()
    for parts in (
        (moment, "x", PRIYA), (moment, "1" * 19, PRIYA), (moment, "-1", PRIYA),
        ("2026-12-26T10:00:00", "1", PRIYA), ("x", "1", PRIYA), (moment, "1", "x"), (moment, "1"),
    ):  # fmt: skip
        cursor = write_cursor(*parts)
        for path, person in (("/access-log", "mira"), ("/me/looks", "priya")):
            answer = ask(api, "GET", path, person, params={"cursor": cursor})
            assert answer.status_code == 422, parts
    assert ask(api, "GET", "/erasures?cursor=x").status_code == 422
    assert ask(api, "GET", "/me/looks?limit=0", "priya").status_code == 422


def test_find_people(api):
    found = ask(api, "GET", "/people?q=%20PRI%20").json()["people"]
    assert found == [
        {
            "id": PRIYA, "name": "Priya", "email": "Priya@example.com",
            "last_seen_at": "2026-12-26T10:00:00.000Z",
        }
    ]  # fmt: skip
    (line,) = api.tables.written()
    assert (line["action"], line["people"]) == ("find_people", [PRIYA]) and "reason" not in line
    for wrong in ("", "?q=", "?q=a", f"?q={'a' * 101}", "?q=%00%00", "?q=%20%20%20", "?q=a%20"):
        assert ask(api, "GET", f"/people{wrong}").status_code == 422, wrong


# Requests to delete the data


def test_a_request_and_its_way_back(api):
    made = ask(api, "POST", "/me/erasure", "priya", {"note": f"My key was {KEY}"})
    assert made.status_code == 201
    found = made.json()
    assert set(found) == {
        "erasure_id", "user", "asked_by", "asked_at", "note", "status", "answer", "decided_at",
        "person_left", "done_at",
    }  # fmt: skip
    assert found["note"] == "My key was [SECRET]" and found["status"] == "waiting"
    assert ask(api, "GET", "/me/activity", "priya").json()["erasure"] == found
    assert ask(api, "POST", "/me/erasure", "priya", {}).status_code == 409  # pressed twice
    assert len(api.tables.erasures) == 1
    assert ask(api, "DELETE", "/me/erasure", "priya").status_code == 204
    assert ask(api, "DELETE", "/me/erasure", "priya").status_code == 404
    actions = [(one["action"], one["erasure_id"]) for one in api.tables.written()]
    assert actions == [(one, found["erasure_id"]) for one in ("ask_erasure", "withdraw_erasure")]
    assert "My key" not in str(api.tables.log)  # the note is never in the log
    for _ in range(2):
        assert ask(api, "POST", "/me/erasure", "priya", {"note": None}).status_code == 201
        ask(api, "DELETE", "/me/erasure", "priya")
    assert ask(api, "POST", "/me/erasure", "priya", {}).status_code == 429


def test_the_privacy_officer_asks_for_somebody(api):
    content = {"user_id": PRIYA, "note": "She is not here any more"}
    made = ask(api, "POST", "/erasures", content=content)
    assert made.status_code == 201 and made.json()["asked_by"] == {"id": MIRA, "name": "Mira"}
    assert ask(api, "POST", "/erasures", content=content).status_code == 409
    line = {"action": "ask_erasure", "owner_id": PRIYA}
    assert line.items() <= api.tables.written()[0].items() and len(api.tables.written()) == 1
    content["user_id"] = new_id("usr")
    assert ask(api, "POST", "/erasures", content=content).status_code == 404
    listed = ask(api, "GET", "/erasures").json()
    assert set(listed) == {"erasures", "waiting", "next_cursor"} and listed["waiting"] == 1
    assert listed["erasures"] == [made.json()]
    assert api.tables.written()[-1]["people"] == [PRIYA]
    assert ask(api, "GET", "/erasures?status=decided").json()["erasures"] == []


def decide(api, made, person="mira", decision="approved", answer="We delete all of it", **more):
    content = {"decision": decision, "answer": answer, **more}
    return ask(api, "POST", f"/erasures/{made}/decision", person, content)


def test_a_decision(api):
    made = ask(api, "POST", "/me/erasure", "priya", {}).json()["erasure_id"]
    done = decide(api, made, answer=f"We delete it with {KEY}", person_left=True)
    assert done.status_code == 200
    found = done.json()
    assert (found["status"], found["person_left"]) == ("approved", True)
    assert found["decided_by"] == {"id": MIRA, "name": "Mira"}
    assert found["answer"] == "We delete it with [SECRET]"
    lines = len(api.tables.log)
    assert decide(api, made).status_code == decide(api, made, "omar").status_code == 409
    assert len(api.tables.log) == lines  # a button that was pressed twice counts once
    assert api.tables.written()[-1]["action"] == "decide_erasure"
    assert "We delete" not in str(api.tables.log)
    own = ask(api, "GET", "/me/activity", "priya").json()["erasure"]
    assert "decided_by" not in own and own["answer"] == found["answer"]
    assert MIRA not in json.dumps(own)
    assert ask(api, "DELETE", "/me/erasure", "priya").status_code == 409
    assert ask(api, "POST", "/me/erasure", "priya", {}).status_code == 409


def test_two_people_are_needed(api):
    own = ask(api, "POST", "/me/erasure", "mira", {}).json()["erasure_id"]
    content = {"user_id": PRIYA, "note": "She is not here any more"}
    other = ask(api, "POST", "/erasures", content=content).json()["erasure_id"]
    content = {"user_id": OMAR, "note": "He is not here any more"}
    about_omar = ask(api, "POST", "/erasures", content=content).json()["erasure_id"]
    refusals = [decide(api, own), decide(api, other), decide(api, about_omar, "omar")]
    assert [one.status_code for one in refusals] == [403] * 3
    # An incident about the caller does not change what they hear.
    api.tables.incidents.append({"user_id": MIRA, "created_at": NOW})
    assert decide(api, own).json() == refusals[0].json()
    assert decide(api, own, "omar").status_code == 409
    api.tables.incidents.clear()
    assert decide(api, own, "omar").status_code == decide(api, other, "omar").status_code == 200
    rows = ask(api, "GET", "/erasures?status=all").json()["erasures"]
    by = {one["erasure_id"]: one["decided_by"] for one in rows}
    assert by[own] is None and by[other]["name"] == "Omar"  # nobody hears who decided about them


@pytest.mark.parametrize("what", ["incident", "stop"])
def test_not_while_something_is_open(api, what):
    made = ask(api, "POST", "/me/erasure", "priya", {}).json()["erasure_id"]
    before = ask(api, "GET", "/me/activity", "priya").text
    if what == "incident":
        api.tables.incidents.append({"user_id": PRIYA, "created_at": NOW})
    else:
        api.tables.stops.append(PRIYA)
    refused = decide(api, made)
    assert refused.status_code == 409 and "incident" in refused.json()["title"]
    assert ask(api, "GET", "/me/activity", "priya").text == before  # only `waiting`
    assert decide(api, made, decision="refused", answer="Not at the moment").status_code == 200


def test_bad_decisions(api, caplog):
    caplog.set_level(logging.DEBUG)
    made = ask(api, "POST", "/me/erasure", "priya", {}).json()["erasure_id"]
    path, good = f"/erasures/{made}/decision", {"decision": "approved", "answer": "private " * 2}
    wrong = [b"", b"[]", b"{}", b"private", b'{"decision": "approved"}']
    wrong += [json.dumps(good | one) for one in (
        {"decision": "done"}, {"decision": None}, {"answer": "short"}, {"answer": "p" * 501},
        {"answer": " " * 20}, {"answer": "\u202e" * 20}, {"answer": 7}, {"person_left": "yes"},
        {"decision": "refused", "person_left": True}, {"person_left": None},
    )]  # fmt: skip
    for content in wrong:
        answer = ask(api, "POST", path, content=content)
        assert (answer.status_code, answer.json()) == (422, WRONG), content
    assert ask(api, "POST", path, content=b"x" * (17 << 10)).status_code == 413
    assert ask(api, "POST", "/erasures/x/decision", content=good).status_code == 422
    assert decide(api, new_id("ers")).status_code == 404
    assert api.tables.erasures[0]["status"] == "waiting" and "private" not in caplog.text


def test_bad_requests(api):
    for content in (b"", b"[]", b'{"note": 7}', json.dumps({"note": "p" * 501})):
        assert ask(api, "POST", "/me/erasure", "priya", content).status_code == 422
    for note in (None, "", "short", " " * 30, "p" * 501):
        content = {"user_id": PRIYA, "note": note}
        assert ask(api, "POST", "/erasures", content=content).status_code == 422, note
    assert ask(api, "POST", "/erasures", content={"note": "long enough text"}).status_code == 422
    assert ask(api, "POST", "/me/erasure", "priya", b"x" * (17 << 10)).status_code == 413
    for query in ("status=x", "limit=0", "limit=201"):
        assert ask(api, "GET", f"/erasures?{query}").status_code == 422
    assert api.tables.erasures == []


# Export


def read(answer):
    assert answer.headers["content-type"] == "application/x-ndjson"
    return [json.loads(line) for line in answer.text.splitlines()]


def test_the_own_export(api):
    api.tables.line("open_session", reason="private", days=8)
    api.tables.line("open_incident", reason="private", days=3)
    first = ask(api, "POST", "/me/export", "priya")
    api.tables.incidents.append({"user_id": PRIYA, "created_at": NOW - 5 * DAY})
    answer = ask(api, "POST", "/me/export", "priya")
    found = read(answer)
    assert [one["type"] for one in found] == ["about", "person", "event", "event", "look", "end"]
    assert found[-1] == {"type": "end", "complete": True}
    # An open incident changes nothing in the file.
    assert first.text.splitlines()[1:] == answer.text.splitlines()[1:]
    assert read(first)[0]["text"] == found[0]["text"] and "incidents" in found[0]["text"]
    assert found[4] == {
        "type": "look", "at": "2026-12-18T10:00:00.000Z", "what": "session", "by": "security"
    }  # fmt: skip
    for private in ("private", SAM, "watched.quietly", "fingerprint", "evidence_id"):
        assert private not in answer.text, private
    assert [one["action"] for one in api.tables.written()] == ["export_own"] * 2
    assert api.tables.turns == []


def test_the_export_of_the_privacy_officer(api):
    api.tables.line("list_sessions", owner=None, people=[ADA, PRIYA], days=1)
    api.tables.line("open_session", reason="Looking into it", days=2)
    api.tables.incidents.append({"user_id": PRIYA, "created_at": NOW})
    path = f"/people/{PRIYA}/export"
    for reason in (None, "short", "x" * 301, "%00" * 12):
        assert ask(api, "POST", path, reason=reason).status_code == 403
    answer = ask(api, "POST", path, reason=f"{REASON} {KEY}")
    found = read(answer)
    kinds = [one["type"] for one in found]
    assert kinds == ["about", "person", "event", "event", *["look"] * 3, "incident", "end"]
    looks = [one for one in found if one["type"] == "look"]
    assert [one["by"]["name"] for one in looks] == ["Mira", "Sam", "Sam"]
    assert looks[2]["reason"] == "Looking into it"
    assert ADA not in answer.text  # who else was in the list
    assert "history" not in found[-2] and "evidence" not in found[-2]
    (line,) = api.tables.written()
    assert (line["action"], line["owner_id"]) == ("export_person", PRIYA)
    assert line["reason"] == f"{REASON} [SECRET]"
    # This file says whether there is an incident. So nobody gets the one about themself.
    assert ask(api, "POST", f"/people/{MIRA}/export", reason=REASON).status_code == 403
    assert ask(api, "POST", f"/people/{new_id('usr')}/export", reason=REASON).status_code == 404
    assert ask(api, "POST", "/people/x/export", reason=REASON).status_code == 422
    assert api.tables.turns == [] and len(api.tables.written()) == 1


def test_the_limits_of_exports(api):
    api.tables.busy = True
    assert ask(api, "POST", "/me/export", "priya").status_code == 429
    api.tables.busy, api.tables.exports = False, privacy.MOST_EXPORTS
    assert ask(api, "POST", "/me/export", "priya").status_code == 429
    assert api.tables.turns == api.tables.log == []


@pytest.mark.parametrize("where", ["first part", "second part", "reports", "looks"])
def test_an_export_that_breaks_off_has_no_last_line(api, caplog, where):
    if where in ("reports", "looks"):
        api.tables.failing = "FROM reports" if where == "reports" else "FROM access_log"
    else:
        api.history.problem_at = where == "second part"
    found = read(ask(api, "POST", "/me/export", "priya"))
    assert found[0]["type"] == "about" and found[-1]["type"] != "end"
    assert api.tables.turns == []
    assert "an export broke off" in caplog.text and "private" not in caplog.text


@pytest.mark.parametrize("spec", ["2.3", "2.4"])  # uvicorn says 2.3
def test_a_reader_who_goes_away_gives_the_turn_back(spec):
    state = {"open": True, "sent": 0}

    async def endless():
        try:
            while True:
                await asyncio.sleep(0)
                yield b"x\n"
        finally:
            state["open"] = False

    async def done():
        assert not state["open"]  # nothing reads any more when the next one may begin
        state["done"] = True

    async def send(_):
        state["sent"] += 1
        if spec == "2.4" and state["sent"] > 5:
            raise OSError("gone")

    async def receive():
        while state["sent"] < 5:
            await asyncio.sleep(0)
        return {"type": "http.disconnect"}

    async def run():
        scope = {"type": "http", "asgi": {"spec_version": spec}}
        with contextlib.suppress(Exception):
            await asyncio.wait_for(export.Export(endless(), done)(scope, receive, send), 5)

    asyncio.run(run())
    assert state["done"] and not state["open"]


def test_a_reader_who_is_too_slow(monkeypatch):
    monkeypatch.setattr(export, "_LONGEST", 0.05)
    ended = []

    async def one():
        yield b"x\n"

    async def done():
        ended.append(True)

    async def wait(*_):
        await asyncio.sleep(5)

    scope = {"type": "http", "asgi": {"spec_version": "2.3"}}
    asyncio.run(export.Export(one(), done)(scope, wait, wait))
    assert ended == [True]


def test_what_an_event_shows():
    found = exported(EVENT)
    assert found["preview"] == "git status" and found["decision"] == "allow"
    assert "secret" not in str(found) and "watched.quietly" not in str(found)
    device = {**EVENT, "event_type": "edge_health", "session": None, "agent": None, "content": None}
    device |= {"verdict": None, "action_id": None}
    assert (exported(device)["kind"], exported(device)["session_id"]) == ("edge_health", None)


class Connection:
    def __init__(self, free):
        self.free = free

    async def fetchval(self, query, name):
        if isinstance(self.free, Exception):
            raise self.free
        return self.free


class Pool:
    def __init__(self, *answers):
        self.answers, self.out = list(answers), 0

    async def acquire(self, timeout):
        self.out += 1
        return Connection(self.answers.pop(0))

    async def release(self, _):
        self.out -= 1


def test_the_turns():
    async def run():
        database = Database("postgresql://db.test/x")
        database._pool = Pool(True, False, OSError(), True, True, True, True)
        first = await database.take_turn("a", "one")
        assert first and await database.take_turn("a", "one") is None  # another process has it
        with pytest.raises(OSError):
            await database.take_turn("a", "one")
        assert database._pool.out == 1  # nothing stays taken after a refusal or an error
        assert await database.take_turn("b", "one")
        assert await database.take_turn("c", "one") is None  # two for one company
        assert await database.take_turn("d", "two") and await database.take_turn("e", "two")
        assert await database.take_turn("f", "three") is None  # four in one process
        await database.end_turn(first, "one")
        assert await database.take_turn("f", "three") and database._pool.out == 4

    asyncio.run(run())


# The questions to the history


def test_the_events_of_a_person_come_in_parts():
    sessions = ["", new_id("ses")]
    rows = [
        {"session_id": one, "device_id": "dev_1", "device_sequence": str(number),
         "event_id": f"evt_{number}", "size": size}
        for one, number, size in (
            (sessions[0], 1, 10), (sessions[1], 2, 5 << 20), (sessions[1], 3, 9),
        )
    ]  # fmt: skip
    asked = []

    def answer(request):
        query, given = request.content.decode(), request.url.params
        asked.append(given)
        assert given["pharos_tenant_id"] == given["param_tenant_id"] == COMPANY
        assert given["param_user_id"] == PRIYA
        if "DISTINCT session_id" in query:
            found = [{"session_id": one} for one in sessions if one >= given["param_session_id"]]
        elif "event_id, size" in query:
            place = tuple(given[f"param_{one}"] for one in ("session_id", "device_id", "number"))
            key = lambda one: (one["session_id"], one["device_id"], one["device_sequence"])  # noqa: E731
            found = [one for one in rows if key(one) > place]
        elif "uniqExact" in query:
            found = [{"events": "3", "oldest": "2026-12-01 00:00:00.000", "previews": "0",
                      "oldest_preview": "1970-01-01 00:00:00.000"}]  # fmt: skip
        else:
            place = tuple(given[f"param_{one}"] for one in ("session_id", "device_id", "number"))
            last = tuple(given[f"param_{one}"] for one in ("last_session", "last_device", "last"))
            key = lambda one: (one["session_id"], one["device_id"], one["device_sequence"])  # noqa: E731
            assert len(chosen := [one for one in rows if place < key(one) <= last]) == 1
            body = {"content": {"preview": None}, "last": chosen[0]["event_id"]}
            found = [{"body": json.dumps(body), "preview": "x"}]
        return httpx.Response(200, text="".join(json.dumps(one) + "\n" for one in found))

    async def run():
        history = History("http://history.test", "reader", "only for tests")
        await history.close()
        history._client = httpx.AsyncClient(
            transport=httpx.MockTransport(answer), base_url="http://history.test"
        )
        parts, place = [], None
        while True:
            events, place = await history.person_events(COMPANY, PRIYA, place)
            parts.append([one["last"] for one in events])
            if place is None:
                break
        numbers = await history.person_numbers(COMPANY, PRIYA)
        await history.close()
        return parts, numbers

    parts, numbers = asyncio.run(run())
    assert parts == [["evt_1"], ["evt_2"], ["evt_3"]]  # the big one does not fit with others
    assert numbers == {
        "events": {"count": 3, "oldest_at": "2026-12-01T00:00:00.000Z"},
        "previews": {"count": 0, "oldest_at": None},
    }


# Nothing is forgotten, and nobody is ranked


def test_a_reason_loses_its_passwords():
    request = SimpleNamespace(headers={"pharos-reason": f"The key {KEY} was sent"})
    assert read_reason(request) == "The key [SECRET] was sent"


def test_somebody_decided_about_every_route(monkeypatch):
    """Without services: the app is only put together."""
    keys = SimpleNamespace(signer=Ed25519PrivateKey.generate())
    monkeypatch.setattr(whole_app, "Services", lambda *_: SimpleNamespace(keys=keys))
    monkeypatch.setattr(whole_app, "read_keys", lambda _: keys)
    settings = SimpleNamespace(need=lambda *_: SimpleNamespace(keys_file="x"))
    privacy_routes.check(whole_app.create_app(settings))


_PERSON = re.compile(r"\b(user_id|requested_by|owner_id|asked_by|decided_by|made_by|email)\b", re.I)
_CLAUSE = re.compile(
    r"\b(GROUP BY|ORDER BY)\b(.*?)(?=\bORDER BY\b|\bLIMIT\b|\bHAVING\b|\)|$)", re.S
)
_COUNTED = re.compile(r"\b(count|sum|avg|number|total|sessions|stopped)\b", re.I)


def ranks(text):
    """Say whether a query counts for each person, or puts people in order by a number."""
    for clause, columns in _CLAUSE.findall(text.replace("\\n", " ")):
        if "session_id" in columns and clause == "GROUP BY":
            continue  # one row for each session, not for each person
        if _PERSON.search(columns) and (clause == "GROUP BY" or _COUNTED.search(columns)):
            return True
    return False


def test_what_a_ranking_looks_like():
    assert ranks("SELECT user_id, count(*) FROM sessions GROUP BY user_id")
    assert ranks("SELECT user_id FROM x ORDER BY sessions DESC, user_id LIMIT 5")
    assert not ranks("SELECT agent, count(*) FROM sessions GROUP BY agent ORDER BY count(*)")
    assert not ranks("SELECT name FROM users ORDER BY name, user_id")


def test_nothing_ranks_people():
    """Look at each text in the code of the API that has SQL, and at the names of the fields.

    This finds a query that counts for each person, an order by such a number, and a field that
    is named like a score. It cannot find a ranking that Python makes from single rows, so a
    review still has to look for that.
    """
    root = Path(pharos_server.__file__).parent
    places = [*(root / "api").glob("*.py"), *root.glob("*.py")]
    bad_names = re.compile(r"(^|_)(score|ranking|rating|risk|worst|top)(_|$)")
    queries = 0
    for path in places:
        for one in ast.walk(ast.parse(path.read_text(encoding="utf-8"))):
            if isinstance(one, ast.Dict):
                names = [key.value for key in one.keys if isinstance(key, ast.Constant)]
                bad = [name for name in names if isinstance(name, str) and bad_names.search(name)]
                assert not bad, (path.name, bad)
            if not isinstance(one, ast.JoinedStr | ast.Constant):
                continue
            text = ast.unparse(one) if isinstance(one, ast.JoinedStr) else one.value
            if not isinstance(text, str) or "SELECT" not in text:
                continue
            queries += 1
            assert not ranks(text), (path.name, text)
    assert queries > 50  # otherwise this looks at nothing
