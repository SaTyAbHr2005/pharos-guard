"""Approvals without databases. The live tests have the queries, the time and the locks."""

import asyncio
import contextlib
import json
import logging
from dataclasses import replace
from datetime import UTC, datetime, timedelta
from types import SimpleNamespace

import pytest
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from fastapi import FastAPI
from fastapi.testclient import TestClient

from pharos_server import accesslog, approvals
from pharos_server.api import approvals as endpoints
from pharos_server.api.app import _add_errors
from pharos_server.api.callers import ADMIN, SECURITY
from pharos_server.envelopes import (
    APPROVAL_ANSWER,
    BUNDLE,
    ServerKeys,
    open_envelope,
    raw_public,
    seal,
)
from pharos_server.ids import new_id
from pharos_server.settings import Settings, SettingsError, read_settings
from pharos_server.signin import Device, NotSignedIn, Person, _client
from pharos_server.workers import store

COMPANY, DEVICE = new_id("ten"), new_id("dev")
SIGNER = Ed25519PrivateKey.generate()
AT = datetime(2026, 12, 25, 10, tzinfo=UTC)
WRONG = {"title": "The request does not have the right form.", "status": 422}
KEY = "ghp_" + "a1B2c3D4e5F6" * 3  # made up
PEOPLE = {
    name: Person(COMPANY, new_id("usr"), groups, frozenset(roles), "pharos-dashboard")
    for name, groups, roles in (
        ("priya", ("finance",), ()),
        ("leo", ("sales",), ()),
        ("sam", (), (SECURITY,)),  # only the role, and not the group
        ("mia", ("sales", "security", "self"), ()),
        ("ada", ("it",), (ADMIN,)),
        ("eve", ("self",), ()),
    )
}
PRIYA = PEOPLE["priya"].user_id


class SignIn:
    async def person(self, token):
        if token not in PEOPLE:
            raise NotSignedIn
        return PEOPLE[token]

    async def device(self, token):
        if token != "device":  # noqa: S105 - no password
            raise NotSignedIn
        return Device(COMPANY, DEVICE, PRIYA, ("finance",), b"")


class Database:
    """Keeps requests like the tables do. The time stands still until a test moves it."""

    def __init__(self):
        self.now, self.rows, self.decisions, self.news, self.log = AT, {}, [], [], []
        self.bundle, self.bundles_read, self.people = None, 0, []

    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        assert tenant_id == COMPANY
        yield self

    def _alive(self, row):
        return row["expires_at"] > self.now

    def _may(self, row, user_id, groups):
        if row["status"] != "pending" or not self._alive(row):
            return False
        if row["approvers"] == ["self"]:
            return row["requested_by"] == user_id
        done = {one["approver"] for one in self._decided(row["approval_id"])}
        return row["requested_by"] != user_id and bool({*row["approvers"]} & {*groups} - done)

    def _seen(self, row, user_id, groups):
        mine = row["requested_by"] == user_id
        others = row["approvers"] != ["self"] and {*row["approvers"]} & {*groups}
        if not mine and not others:
            return None
        ended = row["status"] in ("pending", "approved") and not self._alive(row)
        return row | {
            "status": "expired" if ended else row["status"],
            "may_decide": self._may(row, user_id, groups),
            "name": _name(row["requested_by"]),
        }

    def _decided(self, approval_id):
        return [one for one in self.decisions if one["approval_id"] == approval_id]

    async def execute(self, query, *values):
        if "INSERT INTO approval_decisions" in query:
            names = ("approval_id", "user_id", "decision", "reason", "source")
            shared = dict(zip(names, values[1:6], strict=True))
            for one in values[6]:
                more = {"approver": one, "decided_at": self.now, "name": _name(values[2])}
                self.decisions.append(shared | more)
        elif "INSERT INTO approval_news" in query:
            self.news += [(values[1], one, values[2]) for one in values[3]]
        elif "INSERT INTO access_log" in query:
            line = dict(zip(accesslog.COLUMNS, values, strict=True))
            self.log.append((_name(line["user_id"]), line["action"], line["approval_id"]))
            self.people.append(line["people"])
        elif "SET status = 'rejected'" in query:
            self.rows[values[1]]["status"] = "rejected"
        elif "SET status = 'approved'" in query:
            until = self.now + timedelta(hours=values[2])
            self.rows[values[1]] |= {"status": "approved", "expires_at": until}
        else:
            assert "pg_advisory_xact_lock" in query or "FOR UPDATE" in query, query

    async def fetchval(self, query, *values):
        if "max(bundle_version)" in query:
            return self.bundle and self.bundle[0]
        if "SELECT envelope" in query:
            self.bundles_read += 1
            return self.bundle[1]
        if "SELECT count(*)" in query:
            return sum(self._may(row, *values[1:3]) for row in self.rows.values())
        assert "FOR UPDATE" in query
        found = [
            row
            for row in self.rows.values()
            if (row["requested_by"], row["action_hash"]) == values[1:3]
            and row["device_id"] == values[3]
        ]
        return found[-1]["approval_id"] if found else None  # in the order they were stored

    async def fetchrow(self, query, *values):
        if "FILTER" in query:
            rows = [row for row in self.rows.values() if row["requested_by"] == values[1]]
            waiting = [row for row in rows if row["status"] == "pending" and self._alive(row)]
            day = self.now - timedelta(hours=24)
            return {
                "open": len(waiting),
                "new": sum(row["requested_at"] > day for row in rows),
            }
        if "INSERT INTO approvals" in query:
            if values[1] in self.rows:
                return None
            names = "tenant_id approval_id requested_by device_id session_id action_id action_hash"
            names = f"{names} summary context policy_ids approvers hours".split()
            row = dict(zip(names, values, strict=True)) | {"status": "pending", "used_at": None}
            row |= {
                "requested_at": self.now,
                "expires_at": self.now + timedelta(hours=row["hours"]),
            }
            self.rows[values[1]] = row
            return row
        if "UPDATE approvals" in query:
            row = self.rows[values[4]]
            if row["status"] != "approved" or not self._alive(row):
                return None
            row |= {"status": "used", "used_at": self.now}
            return row
        if "AND status = 'rejected'" in query:
            found = [
                row
                for row in self.rows.values()
                if (row["requested_by"], row["action_hash"]) == values[1:3]
                and row["status"] == "rejected"
                and self._alive(row)
            ]
            return found[-1] if found else None
        if "'rejected')" in query:
            row = self.rows[values[1]]
            return row if row["status"] in ("pending", "rejected") and self._alive(row) else None
        row = self.rows.get(values[3])
        return self._seen(row, values[1], values[2]) if row else None

    async def fetch(self, query, *values):
        if "policy_words" in query:
            return [{"policy_id": "flow.private_data_out", "title": "Private data stays here"}]
        if "ANY ($2" in query:
            return [one for name in values[1] for one in self._decided(name)]
        if "SELECT approver" in query:
            return self._decided(values[1])
        found = [self._seen(row, *values[1:3]) for row in self.rows.values()]
        found = [row for row in found if row]
        if approvals._BOXES["to_decide"] in query.split("ON person")[1]:
            found = [row for row in found if row["may_decide"]]
        elif approvals._BOXES["mine"] in query.split("statement_timestamp()")[-1]:
            found = [row for row in found if row["requested_by"] == values[1]]
        elif approvals._BOXES["decided"] in query:
            own = {one["approval_id"] for one in self.decisions if one["user_id"] == values[1]}
            found = [row for row in found if row["approval_id"] in own]
        found.sort(key=lambda row: (row["requested_at"], row["approval_id"]), reverse=True)
        if values[3]:
            found = [
                row for row in found if (row["requested_at"], row["approval_id"]) < values[3:5]
            ]
        return found[: values[5]]


def _name(user_id):
    return next(name for name, one in PEOPLE.items() if one.user_id == user_id)


@pytest.fixture
def api():
    app = FastAPI()
    outside = SimpleNamespace(
        sign_in=SignIn(),
        database=Database(),
        dashboard_url="https://pharos.example.com",
        decision_clients=frozenset({"pharos-dashboard"}),
        keys=ServerKeys((SIGNER,), b"x" * 32),
    )
    app.state.services = outside
    app.include_router(endpoints.router, prefix="/api/v1")
    _add_errors(app)
    approvals._known_hours.clear()
    with TestClient(app, raise_server_exceptions=False) as client:
        client.database = outside.database
        yield client


def body(hash_="a", approvers=("security",), context=None, **changes):
    approval = {
        "schema_version": "1.0",
        "approval_id": new_id("apr"),
        "status": "pending",
        "tenant_id": COMPANY,
        "requested_by": PRIYA,
        "session_id": new_id("ses"),
        "action_id": new_id("act"),
        "action_hash": "sha256:" + hash_ * 64,
        "summary": "Upload hr/salaries.csv to files.example.net",
        "policy_ids": ["flow.private_data_out", "own.rule"],
        "approvers": list(approvers),
        "decisions": [],
        "requested_at": "2026-12-25T09:00:00.000Z",
        "expires_at": "2036-12-25T09:00:00.000Z",
        "used_at": None,
    }
    target = {"kind": "domain", "value": "files.example.net", "labels": []}
    seen = {
        "agent": "claude_code",
        "tool": {"kind": "shell", "name": "Bash", "mcp_server": None},
        "effects": [{"type": "send_external", "target": target, "certainty": "exact"}],
        "labels": ["confidential"],
        "message": {"what": "Pharos stopped it.", "why": "Private data.", "next": "Ask."},
    }
    return {"approval": approval | changes, "context": seen | (context or {})}


def ask(api, method, path="", person="sam", **more):
    headers = {"Authorization": f"Bearer {person}"} if person else {}
    return api.request(method, f"/api/v1/approvals{path}", headers=headers, **more)


def request(api, *values, **changes):
    return ask(api, "POST", person="device", json=body(*values, **changes))


def plain(answer):
    """Return the answer without its signature, which is another one each time."""
    return {k: v for k, v in answer.items() if k not in ("payload", "payloadType", "signatures")}


def decide(api, made, person="sam", decision="approved", reason=None):
    wanted = {"decision": decision, "reason": reason}
    return ask(api, "POST", f"/{made['approval_id']}/decision", person, json=wanted)


# What a device asks


def test_the_answer_is_signed_for_one_request(api):
    first = request(api).json()
    wanted = body()
    answer = ask(api, "POST", person="device", json=wanted).json()
    envelope = open_envelope(json.dumps(answer).encode())
    payload = json.loads(envelope.verify(APPROVAL_ANSWER, [raw_public(SIGNER)]))
    names = ("approval_id", "status", "approvers", "url", "expires_at")
    assert {name: payload[name] for name in names} == {name: answer[name] for name in names}
    assert payload["approval_id"] == first["approval_id"]  # the older request counts
    assert payload["request_id"] == wanted["approval"]["approval_id"] != first["approval_id"]
    assert payload["action_hash"] == wanted["approval"]["action_hash"]
    assert payload["device_id"] == DEVICE


def test_ask_approve_and_use_once(api):
    first = request(api)
    assert first.status_code == 200
    made = first.json()
    assert plain(made) == {
        "approval_id": made["approval_id"],
        "status": "pending",
        "approvers": ["security"],
        "url": f"https://pharos.example.com/approvals/{made['approval_id']}",
        "expires_at": "2026-12-26T10:00:00.000Z",  # the time of the server, and not of the device
    }
    assert plain(request(api).json()) == plain(made)  # the same request, with the older ID
    assert request(api, "b").json()["approval_id"] != made["approval_id"]
    done = decide(api, made)
    assert done.status_code == 200
    assert (done.json()["status"], done.json()["may_decide"]) == ("approved", False)
    assert done.json()["expires_at"] == "2026-12-25T18:00:00.000Z"  # 8 hours after the yes
    used = request(api).json()
    until = "2026-12-25T18:00:00.000Z"
    assert plain(used) == plain(made) | {"status": "used", "expires_at": until}
    again = request(api).json()
    assert again["status"] == "pending" and again["approval_id"] != made["approval_id"]


def test_time(api):
    database = api.database
    made = request(api).json()
    database.now += timedelta(hours=24)
    assert ask(api, "GET", f"/{made['approval_id']}").json()["status"] == "expired"
    assert decide(api, made).status_code == 409
    new = request(api).json()
    assert new["approval_id"] != made["approval_id"]
    decide(api, new)
    database.now += timedelta(hours=8)
    assert request(api).json()["status"] == "pending"  # the yes was too old


def test_a_no_counts_until_the_request_would_have_ended(api):
    made = request(api).json()
    decide(api, made, decision="rejected")
    answer = request(api).json()
    assert (answer["status"], answer["approval_id"]) == ("rejected", made["approval_id"])
    api.database.rows[made["approval_id"]]["device_id"] = new_id("dev")
    assert request(api).json()["status"] == "rejected"  # another device does not help
    api.database.now += timedelta(hours=24)
    assert request(api).json()["status"] == "pending"


def test_only_the_same_device_can_use_it(api):
    made = request(api).json()
    decide(api, made)
    api.database.rows[made["approval_id"]]["device_id"] = new_id("dev")
    answer = request(api).json()
    assert (answer["status"], answer["approval_id"] == made["approval_id"]) == ("pending", False)


@pytest.mark.parametrize(("name", "most"), [("MOST_OPEN", 20), ("MOST_NEW", 200)])
def test_the_limits(api, monkeypatch, name, most):
    assert getattr(approvals, name) == most
    monkeypatch.setattr(approvals, name, 2)
    made = request(api, "a").json()
    waiting = request(api, "b").json()
    decide(api, made)
    if name == "MOST_OPEN":
        assert request(api, "c").json()["status"] == "pending"
    assert request(api, "d").status_code == 429
    # What is there already still works.
    assert plain(request(api, "b").json()) == plain(waiting)
    assert request(api, "a").json()["status"] == "used"


def test_whose_request_it_is(api):
    others = (
        {"tenant_id": new_id("ten")},
        {"tenant_id": "ten_local"},
        {"requested_by": new_id("usr")},
    )
    for change in others:
        assert request(api, **change).status_code == 422
    assert not api.database.rows
    made = request(api).json()
    assert request(api, "b", approval_id=made["approval_id"]).status_code == 409


def test_the_form_of_a_request(api, caplog):
    caplog.set_level(logging.DEBUG)
    used = {"status": "used", "used_at": "2026-12-25T09:00:00.000Z"}
    decision = {
        "approver": "security",
        "user_id": PRIYA,
        "decision": "approved",
        "reason": None,
        "decided_at": "2026-12-25T09:00:00.000Z",
    }
    effect = body()["context"]["effects"][0]
    for name, change in {
        "approved": {"status": "approved"},
        "used": used,
        "decided": {"decisions": [decision]},
        "no group": {"approvers": []},
        "a group twice": {"approvers": ["private", "private"]},
        "self and a group": {"approvers": ["self", "private"]},
        "too many groups": {"approvers": [f"private {one}" for one in range(51)]},
        "a zero in a group": {"approvers": ["private\0"]},
        "a hidden sign in a group": {"approvers": ["priv\u202eate"]},
        "a long summary": {"summary": "private" * 100},
        "a hash": {"action_hash": "private"},
        "a policy": {"policy_ids": ["private\0"]},
        "many effects": {"context": {"effects": [effect] * 1001}},
        "a label": {"context": {"labels": ["private"]}},
        "a long message": {
            "context": {"message": {"what": "private" * 30, "why": "x", "next": "x"}}
        },
        "no agent": {"context": {"agent": ""}},
        "no tool": {"context": {"tool": None}},
    }.items():
        answer = request(api, **change)
        assert (answer.status_code, answer.json()) == (422, WRONG), name
    for content, status in ((b"", 422), (b"private", 422), (b"x" * (257 << 10), 413)):
        assert ask(api, "POST", person="device", content=content).status_code == status
    assert request(api, context={"effects": [effect] * 1000}).status_code == 200
    assert request(api, "b", approvers=[f"g{one}" for one in range(50)]).status_code == 200
    assert "private" not in caplog.text


def test_strange_signs_are_shown_and_unknown_fields_are_dropped(api):
    target = {"kind": "path", "value": "C:/a\0b\u202etxt.exe", "labels": []}
    effect = {"type": "read", "target": target, "certainty": "exact", "input": "extra"}
    same = "यह फ़ाइल \U0001f468\u200d\U0001f469"
    context = {"effects": [effect], "agent": same, "input": "extra"}
    made = request(api, context=context, summary="Send\x1b[2J \u200bit\n\tnow").json()
    shown = ask(api, "GET", f"/{made['approval_id']}").json()
    assert shown["summary"] == "Send\ufffd[2J \ufffdit\n\tnow"
    assert shown["effects"][0]["target"]["value"] == "C:/a\ufffdb\ufffdtxt.exe"
    assert shown["agent"] == same
    assert "extra" not in json.dumps(api.database.rows, default=str)


# Who may see and decide


def test_what_is_shown(api):
    made = request(api).json()
    shown = ask(api, "GET", f"/{made['approval_id']}", "priya").json()
    assert set(shown) == {
        *("approval_id", "status", "person", "session_id", "action_id", "summary", "agent"),
        *("tool", "effects", "labels", "message", "policies", "approvers", "decisions"),
        *("requested_at", "expires_at", "used_at", "use_hours", "may_decide"),
    }
    assert shown["person"] == {"id": PRIYA, "name": "priya"}
    assert shown["policies"] == [
        {"id": "flow.private_data_out", "title": "Private data stays here"},
        {"id": "own.rule", "title": "own.rule"},
    ]
    assert shown["may_decide"] is False and api.database.log == []
    # The number in the navigation is asked for with each page. It shows no request.
    count = ask(api, "GET", "?limit=0").json()
    assert count == {"approvals": [], "open": 1, "next_cursor": None} and api.database.log == []
    done = decide(api, made, reason=f"the key was {KEY}\0").json()
    [one] = done["decisions"]
    assert one == {
        "approver": "security",
        "person": {"id": PEOPLE["sam"].user_id, "name": "sam"},
        "decision": "approved",
        "reason": "the key was [SECRET]",
        "decided_at": "2026-12-25T10:00:00.000Z",
        "from": "dashboard",
    }
    # The person who asked sees who decided, and why.
    assert ask(api, "GET", f"/{made['approval_id']}", "priya").json()["decisions"] == [one]
    assert "sha256" not in json.dumps(done) and DEVICE not in json.dumps(done)
    assert api.database.log == [("sam", "decide_approval", made["approval_id"])]
    ask(api, "GET", f"/{made['approval_id']}")
    assert api.database.log[1:] == [("sam", "open_approval", made["approval_id"])]


def test_only_the_group_decides_and_never_the_person_who_asked(api):
    unknown = {"approval_id": new_id("apr")}
    nothing = decide(api, unknown)
    assert nothing.status_code == 404
    made = request(api, approvers=["security", "finance"]).json()  # priya is in finance
    for person in ("priya", "leo", "ada", "eve"):
        answer = decide(api, made, person)
        assert (answer.status_code, answer.json()) == (404, nothing.json()), person
    for person in ("leo", "ada", "eve"):
        answer = ask(api, "GET", f"/{made['approval_id']}", person)
        assert (answer.status_code, answer.json()) == (404, nothing.json()), person
    assert not api.database.decisions and not api.database.log


def test_self_means_only_the_person_who_asked(api):
    made = request(api, approvers=["self"]).json()
    for person in ("sam", "mia", "eve", "leo"):  # eve and mia have a group with this name
        assert decide(api, made, person).status_code == 404, person
        assert ask(api, "GET", f"/{made['approval_id']}", person).status_code == 404
    assert decide(api, made, "priya").json()["status"] == "approved"
    assert api.database.news == []  # nobody else has to hear of it
    assert request(api).json()["status"] == "used"


def test_every_group_has_to_agree(api):
    made = request(api, approvers=["sales", "security"]).json()
    news = [(made["approval_id"], name) for name in ("sales", "security")]
    assert api.database.news == [(*one, "requested") for one in news]
    first = decide(api, made, "leo").json()
    assert (first["status"], first["may_decide"]) == ("pending", False)
    assert request(api).json()["status"] == "pending"
    assert decide(api, made, "leo").status_code == 409  # not twice
    assert len(api.database.news) == 2
    assert decide(api, made, "sam").json()["status"] == "approved"
    assert api.database.news[2:] == [(*one, "closed") for one in news]
    assert decide(api, made, "mia").status_code == 409


def test_one_decision_counts_for_all_own_groups(api):
    made = request(api, approvers=["sales", "security"]).json()
    done = decide(api, made, "mia").json()
    assert done["status"] == "approved"
    assert [one["approver"] for one in done["decisions"]] == ["sales", "security"]
    other = request(api, "b", approvers=["sales", "security", "finance"]).json()
    decide(api, other, "leo")
    done = decide(api, other, "mia").json()  # only what is still open
    assert [one["person"]["name"] for one in done["decisions"]] == ["leo", "mia"]
    assert done["status"] == "pending"


def test_one_no_is_enough(api):
    made = request(api, approvers=["sales", "security"]).json()
    decide(api, made, "leo")
    done = decide(api, made, "sam", "rejected", "not this file").json()
    assert (done["status"], done["expires_at"]) == ("rejected", made["expires_at"])
    assert decide(api, made, "mia").status_code == 409
    assert [one[2] for one in api.database.news[2:]] == ["closed", "closed"]


def test_the_form_of_a_decision(api):
    made = request(api).json()
    path = f"/{made['approval_id']}/decision"
    for wrong in (b"", b"{}", b'{"decision": "yes"}', b'{"decision": "approved", "reason": 7}'):
        assert ask(api, "POST", path, content=wrong).status_code == 422
    assert decide(api, made, reason="x" * 501).status_code == 422
    assert ask(api, "POST", "/x/decision", json={"decision": "approved"}).status_code == 422
    assert not api.database.decisions
    assert decide(api, made, reason="\U0001f600" * 500).status_code == 200


def test_the_lists(api):
    # The IDs of one millisecond have no order, so the time moves.
    def later(*values, **more):
        api.database.now += timedelta(seconds=1)
        return request(api, *values, **more).json()["approval_id"]

    own = later("a", approvers=["self"])
    first, second = later("b"), later("c", approvers=["sales", "security"])

    def see(person, box, **more):
        found = ask(api, "GET", person=person, params={"box": box, **more}).json()
        assert set(found) == {"approvals", "open", "next_cursor"}
        return [one["approval_id"] for one in found["approvals"]], found["open"]

    assert see("priya", "to_decide") == ([own], 1)
    assert see("priya", "mine") == ([second, first, own], 1)
    assert api.database.log == []  # only the own ones
    assert see("sam", "to_decide") == ([second, first], 2)
    assert api.database.log == [("sam", "list_approvals", None)]
    assert api.database.people == [[PRIYA]]
    assert see("leo", "to_decide") == ([second], 1)
    for person in ("ada", "eve"):
        for box in ("to_decide", "mine", "decided"):
            assert see(person, box) == ([], 0)
    decide(api, {"approval_id": second}, "leo")
    assert see("leo", "to_decide") == ([], 0)
    assert see("leo", "decided") == ([second], 0)
    assert see("sam", "decided") == ([], 2)
    page = ask(api, "GET", params={"limit": 1}).json()
    assert page["open"] == 2
    assert see("sam", "to_decide", cursor=page["next_cursor"]) == ([first], 2)
    for wrong in ("box=x", "limit=-1", "limit=201", "cursor=x", "cursor=%00"):
        assert ask(api, "GET", f"?{wrong}").status_code == 422, wrong


@pytest.mark.parametrize("client", ["pharos", "", "pharos-dashboard2"])
def test_only_a_token_of_the_dashboard_decides(api, monkeypatch, client):
    """An agent can open the sign-in of the edge, and gets a token of the person."""
    made = request(api).json()
    monkeypatch.setitem(PEOPLE, "sam", replace(PEOPLE["sam"], client=client))
    answer = decide(api, made)
    assert (answer.status_code, answer.json()["title"]) == (
        403,
        "This is only possible in the dashboard.",
    )
    assert ask(api, "GET", f"/{made['approval_id']}", "sam").json()["status"] == "pending"


@pytest.mark.parametrize(
    ("claims", "client"),
    [
        ({"azp": "pharos-dashboard"}, "pharos-dashboard"),
        ({"client_id": "a", "azp": "a", "appid": "a"}, "a"),
        ({"azp": "pharos-dashboard", "client_id": "pharos"}, ""),
        ({"azp": ["pharos-dashboard"]}, ""),
        ({}, ""),
    ],
)
def test_who_got_the_token(claims, client):
    assert _client(claims) == client


def test_each_token_has_its_own_endpoints(api):
    made = request(api).json()
    path = f"/{made['approval_id']}"
    for token in (None, "device", "stranger"):  # a device never sees or decides
        assert ask(api, "GET", person=token).status_code == 401
        assert ask(api, "GET", path, token).status_code == 401
        assert decide(api, made, token).status_code == 401
    for token in (None, "priya", "sam", "stranger"):  # and a person never uses an approval
        assert ask(api, "POST", person=token, json=body()).status_code == 401
    assert api.database.rows[made["approval_id"]]["status"] == "pending"


# The hours of the bundle


def bundle(request_hours, use_hours):
    hours = {"approval_request_hours": request_hours, "approval_use_hours": use_hours}
    return seal(BUNDLE, json.dumps({"settings": hours}).encode(), [("", SIGNER)]).decode()


def test_the_hours_come_from_the_newest_bundle(api):
    api.database.bundle = (1, bundle(2, 1))
    made = request(api).json()
    assert made["expires_at"] == "2026-12-25T12:00:00.000Z"
    assert decide(api, made).json()["expires_at"] == "2026-12-25T11:00:00.000Z"
    assert api.database.bundles_read == 1  # it can be large, and it never changes
    api.database.bundle = (2, bundle(168, 168))
    assert request(api, "b").json()["expires_at"] == "2027-01-01T10:00:00.000Z"
    for number, wrong in enumerate((0, 169, "24", None), 3):
        api.database.bundle = (number, bundle(wrong, 8))
        assert request(api, "c").status_code == 500  # no approval with a wrong end


# Settings, and the worker


@pytest.mark.parametrize(
    "good",
    [
        "https://pharos.example.com",
        "https://pharos.example.com:8443",
        "http://127.0.0.1:47618",
        "http://localhost:3000",
        "http://[::1]:3000",
        "",
    ],
)
def test_the_address_of_the_dashboard(good, monkeypatch):
    monkeypatch.setenv("PHAROS_DASHBOARD_URL", good)
    assert read_settings().dashboard_url == good


@pytest.mark.parametrize(
    "wrong",
    [
        "http://pharos.example.com",
        "https://pharos.example.com/",
        "https://pharos.example.com/private",
        "https://pharos.example.com?private",
        "https://pharos.example.com#private",
        "https://private@pharos.example.com",
        "https://pharos.example.com:private",
        "https://pharos.example.com\n",
        "https://pharos example.com",
        "javascript:private",
        "pharos.example.com",
        "https://",
    ],
)
def test_a_wrong_address_of_the_dashboard(wrong):
    with pytest.raises(SettingsError) as problem:
        Settings(dashboard_url=wrong)
    assert "private" not in str(problem.value)


def test_the_worker_tidies_up_for_each_company():
    asked = []

    class Tables:
        @contextlib.asynccontextmanager
        async def company(self, tenant_id):
            yield self

        async def executemany(self, *_):
            pass

        async def execute(self, query, *values):
            asked.append((query, values))

    event = {
        "event_type": "session_started",
        "occurred_at": "2026-12-25T10:00:00.000Z",
        "session": {"id": new_id("ses"), "parent_session_id": None},
        "actor": {"user_id": PRIYA, "device_id": DEVICE},
        "agent": {"product": "codex"},
        **dict.fromkeys(("outcome", "verdict")),
        **{"labels": [], "labels_added": []},
    }
    worker = store.Worker(Tables(), None, None)
    asyncio.run(worker._summarize([SimpleNamespace(tenant_id=COMPANY, events=[event])]))
    assert (store._EXPIRE_APPROVALS, (COMPANY,)) in asked
    assert (store._FORGET_APPROVALS, (COMPANY,)) in asked
