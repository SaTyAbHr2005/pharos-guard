"""Policies, their changes and tests of a change, without databases and with a pretend
pharos-decision. The live tests have the real queries, triggers and engine."""

import asyncio
import contextlib
import copy
import json
import logging
import re
from collections import Counter
from datetime import UTC, datetime, timedelta
from importlib import resources
from types import SimpleNamespace

import asyncpg
import httpx
import pytest
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from fastapi import FastAPI
from fastapi.testclient import TestClient

from pharos_server import accesslog, admin, bundles, policies, policyforms, policytests, privacy
from pharos_server.api import policies as endpoints
from pharos_server.api.app import _add_errors
from pharos_server.api.callers import ADMIN, PRIVACY, SECURITY
from pharos_server.contracts import Bundle, Settings, decode
from pharos_server.envelopes import BUNDLE, ServerKeys, open_envelope, public_key
from pharos_server.history import HistoryRefused
from pharos_server.ids import new_id
from pharos_server.settings import Settings as ServerSettings
from pharos_server.settings import SettingsError
from pharos_server.signin import NotSignedIn, Person

COMPANY, OTHER_COMPANY = new_id("ten"), new_id("ten")
NOW = datetime(2026, 12, 27, 10, tzinfo=UTC)
WRONG = {"title": "The request does not have the right form.", "status": 422}
KEY = "ghp_" + "a1B2c3D4e5F6" * 3  # made up
NOTE = "The team asked for this"
PEOPLE = {
    name: Person(company, new_id("usr"), (), frozenset(roles), "pharos-dashboard")
    for name, roles, company in (
        ("ada", (ADMIN,), COMPANY),
        ("ben", (ADMIN,), COMPANY),
        ("sam", (SECURITY,), COMPANY),
        ("priya", (), COMPANY),
        ("mira", (PRIVACY,), COMPANY),
        ("gita", (ADMIN, SECURITY), OTHER_COMPANY),
    )
}
NAMES = {one.user_id: name.title() for name, one in PEOPLE.items()}
RULES = Settings.model_validate(
    {
        "trusted_domains": ["example.com"], "path_labels": [], "mcp_tools": [],
        "detector_timeout_ms": 250, "approval_request_hours": 5, "approval_use_hours": 3,
    }
)  # fmt: skip
FORM = {
    "about": "actions", "effects": ["send_external"], "labels": [], "targets": None,
    "tools": None, "agents": None, "groups": None, "more_than": None, "result": "block",
    "approver": None, "title": "No unknown sites", "what": "Pharos stopped this.",
    "why": "The site is not known.", "next": "Ask your team.",
}  # fmt: skip


def cedar(name, title="A title", effect="forbid", more=""):
    return f'@id("{name}") @title("{title}") {effect} (principal, action, resource){more};'


def policy(name, mode="enforce", **more):
    return {"id": name, "mode": mode, "cedar": cedar(name, **more)}


FIRST = [policy("base.allow", effect="permit"), policy("flow.out"), policy("limit.deletes")]


class SignIn:
    async def person(self, token):
        name, _, where = token.partition(" at the ")
        if name not in PEOPLE:
            raise NotSignedIn
        one = PEOPLE[name]
        client = "pharos-edge" if where else one.client
        return Person(one.tenant_id, one.user_id, one.groups, one.roles, client)


class Decision:
    """A pretend pharos-decision. It knows a policy by its text."""

    def __init__(self):
        self.asked, self.status, self.requests = [], 200, []
        self.changed = lambda index, event: ("allow", "block")
        self.problems, self.wait = [], 0

    def names(self):
        return Counter(path for path, _ in self.asked)

    async def __call__(self, request):
        assert request.headers["authorization"] == "Bearer token"
        path, body = request.url.path, request.content
        self.asked.append((path, len(body)))
        await asyncio.sleep(self.wait)
        if self.status != 200:
            return httpx.Response(self.status, json={"title": "private"})
        if path == "/v1/policies/built-in":
            texts = [cedar("base.allow", effect="permit"), cedar("prompt.no_secrets")]
            names = ("base.allow", "prompt.no_secrets")
            found = [
                {"id": one, "title": "T", "cedar": text}
                for one, text in zip(names, texts, strict=True)
            ]
            return httpx.Response(200, json={"policies": found})
        if path == "/v1/decide-again":
            return httpx.Response(200, json=self._again(json.loads(body)))
        assert path == "/v1/bundles/check"
        found = decode(Bundle, body)
        self.requests.append(found)
        problems = [f"{one.id}: broken {one.cedar}" for one in found.policies if "((" in one.cedar]
        problems += self.problems
        return httpx.Response(
            200, json={"problems": problems, "policies": [] if problems else self._words(found)}
        )

    def _words(self, found):
        words = []
        for one in found.policies:
            forbid = "forbid" in one.cedar
            title = re.search(r'@title\(\s*"([^"]*)"', one.cedar)[1]
            text = {"what": "W", "why": "Y", "next": "N"} if forbid else dict.fromkeys(
                ("what", "why", "next"))  # fmt: skip
            words.append(
                {"id": one.id, "title": title, **text, "result": "block" if forbid else "allow",
                 "approver": None, "built_in": one.id in ("base.allow", "flow.out"),
                 "names_person": "Pharos::User" in one.cedar}
            )  # fmt: skip
        return words

    def _again(self, asked):
        self.again = asked
        events = asked["events"]
        answer = {"asked": 0, "fixed": 0, "unknown": 0, "changed": []}
        for index, event in enumerate(events):
            if "basis" not in event:
                answer["unknown"] += 1
                continue
            answer["asked"] += 1
            if outcome := self.changed(index, event):
                sides = [
                    {"outcome": one, "approvers": [], "policy_ids": ["private"]} for one in outcome
                ]
                answer["changed"].append({"index": index, "before": sides[0], "after": sides[1]})
        return answer


class Tables:
    """Knows only the queries of these modules. A transaction that fails changes nothing."""

    def __init__(self, keys):
        self.keys, self.bundles, self.changes, self.words, self.log = keys, {}, {}, {}, []
        self.tenant_id, self.busy, self.turns, self.taken = None, False, [], []
        self.clock, self.publishing = NOW, False
        self.before_decision = lambda: None

    def publish(self, found, settings=RULES, tenant_id=COMPANY, version=None):
        version = version or max(self.of(tenant_id), default=0) + 1
        payload = bundles.build(self.keys, tenant_id, version, found, settings)
        self.put(version, self.keys.sign_bundle(payload).decode(), tenant_id)
        return version

    def put(self, version, envelope, tenant_id=COMPANY):
        self.clock += timedelta(minutes=1)
        self.bundles[tenant_id, version] = {
            "bundle_version": version, "created_at": self.clock, "envelope": envelope
        }  # fmt: skip

    def of(self, tenant_id=None):
        return {
            version: row
            for (tenant, version), row in sorted(self.bundles.items(), reverse=True)
            if tenant == (tenant_id or self.tenant_id)
        }

    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        self.tenant_id = tenant_id
        kept = copy.deepcopy((self.bundles, self.changes, self.words, self.log))
        try:
            yield self
        except BaseException:
            self.bundles, self.changes, self.words, self.log = kept
            raise

    async def take_turn(self, name, _):
        if self.busy:
            return None
        self.turns.append(name)
        self.taken.append(name)
        return name

    async def end_turn(self, turn, _):
        self.turns.remove(turn)

    def _mine(self):
        return [one for one in self.changes.values() if one["tenant_id"] == self.tenant_id]

    def _seen(self, user_id):
        rows = [one for one in self._mine() if one["made_by"] == user_id or one["sent_at"]]
        return [
            row | {"made_by_name": NAMES[row["made_by"]],
                   "decided_by_name": NAMES.get(row["decided_by"])}
            for row in rows
        ]  # fmt: skip

    def _change(self, row, **new):
        """What the trigger guard_policy_change does."""
        assert row["status"] in ("draft", "waiting")
        content = {"kind", "policy_id", "title", "mode", "cedar", "form", "restore_version",
                   "note", "base"}  # fmt: skip
        if any(row[name] != new[name] for name in content & new.keys()):
            assert row["status"] == "draft"
            row["revision"] += 1
        self.clock += timedelta(minutes=1)
        row |= new
        if new.get("status") == "waiting":
            assert row["test"] or row["kind"] == "restore"
            row["sent_at"] = self.clock
        if new.get("status") in ("refused", "published"):
            assert row["sent_at"] and row["decided_by"] != row["made_by"]
            row["decided_at"] = self.clock

    async def execute(self, query, *values):
        if query == accesslog._INSERT:
            self.log.append(dict(zip(accesslog.COLUMNS, values, strict=True)))
        elif "INSERT INTO policy_changes" in query:
            names = re.search(r"\((.*?)\)", query, re.S)[1].replace("\n", " ").split(",")
            row = dict(zip((one.strip() for one in names), values, strict=True))
            self.clock += timedelta(minutes=1)
            empty = ("sent_at", "test", "decided_by", "decided_at", "answer", "before", "after",
                     "bundle_version")  # fmt: skip
            self.changes[row["change_id"]] = row | dict.fromkeys(empty) | {
                "status": "draft", "made_at": self.clock, "revision": 1
            }  # fmt: skip
        elif "INSERT INTO bundles" in query:
            tenant_id, version, envelope = values
            decided = [one for one in self._mine() if one["bundle_version"] == version]
            assert decided and decided[0]["status"] == "published"
            if (tenant_id, version) in self.bundles:
                raise asyncpg.UniqueViolationError("private")
            self.put(version, envelope, tenant_id)
        elif "UPDATE policy_changes SET status = $3" in query:
            self._change(self.changes[values[1]], status=values[2])
        else:
            assert "pg_advisory_xact_lock" in query, query

    async def executemany(self, query, rows):
        assert "INSERT INTO policy_words" in query
        self.words |= {row[1]: row[2:] for row in rows}

    async def fetchval(self, query, *values):
        if "max(bundle_version)" in query:
            return max(self.of(), default=None)
        if query == bundles.TRY_TURN:
            self.before_decision()
            return not self.publishing
        if "SELECT envelope" in query:
            return self.of()[values[1]]["envelope"]
        if "status = 'waiting' AND made_by <> $2" in query:
            return sum(
                one["status"] == "waiting" and one["made_by"] != values[1] for one in self._mine()
            )
        if "count(*) FROM policy_changes" in query:
            return sum(
                one["status"] == "draft" and one["made_by"] == values[1] for one in self._mine()
            )
        if "FOR UPDATE" in query:
            return 1
        assert "UPDATE policy_changes" in query, query
        if "SET kind = $4" in query:
            row = self.changes[values[2]]
            if row["status"] != "draft" or row["made_by"] != values[1]:
                return None
            names = ("kind", "policy_id", "title", "mode", "cedar", "form", "restore_version",
                     "note", "base")  # fmt: skip
            self._change(row, **dict(zip(names, values[3:], strict=True)), test=None)
        elif "SET test = $4" in query:
            row = self.changes[values[1]]
            if row["revision"] != values[2] or row["status"] not in ("draft", "waiting"):
                return None
            self._change(row, test=values[3])
        else:
            row = self.changes[values[1]]
            if row["status"] != "waiting":
                return None
            names = ("status", "decided_by", "answer", "before", "after", "bundle_version")
            self._change(row, **dict(zip(names, values[2:], strict=True)))
        return values[1]

    async def fetchrow(self, query, *values):
        if query == policies._ONE:
            rows = [one for one in self._seen(values[1]) if one["change_id"] == values[2]]
            return rows[0] if rows else None
        assert "envelope FROM bundles" in query, query
        found = self.of()
        return found.get(values[1]) if values[1] else next(iter(found.values()), None)

    async def fetch(self, query, *values):
        if "FROM sessions" in query:
            return [{"agent": "claude_code"}, {"agent": "codex"}]
        if "unnest(groups)" in query:
            return [{"name": "finance"}]
        if "unnest($2::text[], $3::text[])" in query:
            texts = set(zip(values[1], values[2], strict=True))
            return [
                one for one in self._mine()
                if one["status"] == "published" and one["form"]
                and (one["policy_id"], one["cedar"]) in texts
            ]  # fmt: skip
        if "LEFT JOIN policy_changes" in query:
            made = {one["bundle_version"]: one for one in self._mine()}
            empty = dict.fromkeys(("change_id", "kind", "policy_id", "title"))
            rows = [
                {**empty, **{name: made[version][name] for name in empty if version in made}, **row}
                for version, row in self.of().items()
                if values[1] is None or version < values[1]
            ]
            return rows[: values[2]]
        if "FROM bundles" in query:
            rows = [row for version, row in self.of().items() if version < values[1]]
            return rows[: values[2]]
        if "FROM policy_words" in query:
            return [
                *({"policy_id": one} for one in self.words),
                *(one for one in self._mine() if one["policy_id"] and one["change_id"] != values[2]
                  and (one["status"] == "waiting"
                       or (one["status"], one["made_by"]) == ("draft", values[1]))),
            ]  # fmt: skip
        if "decided_by = $2" in query:
            _, user_id, full = values
            return [
                one for one in self._mine()
                if one["decided_by"] == user_id
                or (one["made_by"] == user_id and (one["sent_at"] or not full))
            ]  # fmt: skip
        assert "change.status = ANY ($3::text[])" in query, query
        _, user_id, statuses, at, last, limit = values
        rows = [one for one in self._seen(user_id) if one["status"] in statuses]
        rows = [
            one for one in rows if at is None or (one["made_at"], one["change_id"]) < (at, last)
        ]
        return sorted(rows, key=lambda one: one["made_at"], reverse=True)[:limit]


BASIS = {"labels": [], "recent": {}, "asked": [], "to_its_subject": False, "degraded": False,
         "removable": None}  # fmt: skip


class Events:
    """The history. The newest event is the first one."""

    def __init__(self):
        self.rows, self.silent, self.asked, self.problem, self.wait = [], [], [], None, 0

    def add(self, user=0, session=0, basis=BASIS, size=700, kind="action_decided", **parts):
        number = len(self.rows)
        at = datetime.now(UTC) - timedelta(minutes=number)
        verdict = {"decision": "allow", "silent_policy_ids": []}
        body = {
            "actor": {"user_id": f"usr_{user}", "groups": []}, "agent": {"product": "codex"},
            "tool": {"name": "Bash"}, "effects": [{"type": "send_external"}], "findings": [],
            "verdict": verdict, "basis": basis or None, **parts,
        }  # fmt: skip
        self.rows.append(
            {
                "at": str(int(at.timestamp() * 1000)), "event_id": f"evt_{number:06}", "size": size,
                "user_id": f"usr_{user}", "session_id": f"ses_{session}", "event_type": kind,
                "goals": ["files.example.net", ""],
                **{name: json.dumps(one) if one is not None else "" for name, one in body.items()},
            }
        )  # fmt: skip

    async def find(self, tenant_id, query, **values):
        assert tenant_id == COMPANY and "tenant_id = {tenant_id:String}" in query
        assert " FINAL" in query and not re.search(r"\bpreview\b|occurred_at", query)
        self.asked.append((query, values))
        await asyncio.sleep(self.wait)
        if self.problem:
            raise self.problem
        if query == policytests._SILENT:
            return self.silent
        if query == policytests._KEYS:
            rows = [one for one in self.rows if int(one["at"]) >= values["start"]]
            return [{name: one[name] for name in ("at", "event_id", "size")} for one in rows][
                : values["most"]
            ]
        first = (values["first"], values["first_id"])
        last = (values["last"], values["last_id"])
        rows = [
            dict(one) for one in self.rows if first <= (int(one["at"]), one["event_id"]) <= last
        ]
        return rows[: values["most"]]


@pytest.fixture
def api():
    keys = ServerKeys((Ed25519PrivateKey.generate(),), bytes(32))
    app, decision = FastAPI(), Decision()
    app.state.services = SimpleNamespace(
        database=Tables(keys), sign_in=SignIn(), history=Events(), keys=keys,
        decision_clients=frozenset({"pharos-dashboard"}),
        engine=bundles.Engine("http://decision.test", "token", httpx.MockTransport(decision)),
    )  # fmt: skip
    app.include_router(endpoints.router, prefix="/api/v1")
    _add_errors(app)
    client = TestClient(app, raise_server_exceptions=False)
    client.outside, client.decision = app.state.services, decision
    client.tables, client.history = app.state.services.database, app.state.services.history
    client.tables.publish(FIRST)
    bundles._facts.clear()  # a number means another bundle in each test
    return client


def ask(api, method, path, person="ada", content=None, **query):
    if isinstance(content, dict):
        content = json.dumps(content)
    headers = {"Authorization": f"Bearer {person}"} if person else {}
    return api.request(method, f"/api/v1{path}", headers=headers, content=content, params=query)


def wanted(kind="set", **more):
    names = ("policy_id", "mode", "form", "cedar", "restore_version")
    return {"kind": kind, **dict.fromkeys(names), "note": NOTE, **more}


def silent_out(**more):
    return wanted(**{"policy_id": "flow.out", "mode": "silent", **more})


def made(api, content=None, person="ada", status=201):
    answer = ask(api, "POST", "/policy-changes", person, content or silent_out())
    assert answer.status_code == status, answer.text
    return answer.json()


def step(api, change, what, person="ada", content=None):
    return ask(api, "POST", f"/policy-changes/{change['change_id']}/{what}", person, content)


def test_it(api, change, person="ada", days=30):
    return step(api, change, "test", person, {"days": days})


test_it.__test__ = False  # it is a step of the tests below


def sent(api, content=None):
    change = made(api, content)
    if change["kind"] != "restore":
        assert test_it(api, change).status_code == 200
    answer = step(api, change, "send")
    assert answer.status_code == 200, answer.text
    return answer.json()


def decide(api, change, person="sam", decision="published", answer=None, seen=1):
    content = {"decision": decision, "answer": answer, "seen_version": seen}
    return step(api, change, "decision", person, content)


def newest(api):
    """Read the newest bundle as a device does."""
    row = next(iter(api.tables.of(COMPANY).values()))
    known = [public_key(one) for one in api.outside.keys.public()]
    return decode(Bundle, open_envelope(row["envelope"].encode()).verify(BUNDLE, known))


# Who may do what

CHANGE = f"/policy-changes/{new_id('chg')}"
READS = [("GET", "/policies"), ("GET", "/policies/versions"), ("GET", "/policies/silent"),
         ("GET", "/policy-changes"), ("GET", CHANGE)]  # fmt: skip
DRAFTS = [("POST", "/policy-changes"), ("PUT", CHANGE)]
STEPS = [("POST", f"{CHANGE}/{one}") for one in ("test", "send", "withdraw", "decision")]


def test_who_may_do_what(api):
    everything = [*READS, *DRAFTS, *STEPS, ("GET", "/policy-templates")]
    for method, path in everything:
        for person in (None, "stranger"):
            assert ask(api, method, path, person, b"x").status_code == 401, path
        for person in ("priya", "mira"):
            assert ask(api, method, path, person, b"x").status_code == 403, path
    for method, path in [*DRAFTS, ("GET", "/policy-templates")]:
        assert ask(api, method, path, "sam", b"x").status_code == 403, path
    for method, path in [*DRAFTS, *STEPS]:
        answer = ask(api, method, path, "ada at the edge", b"x")
        assert answer.status_code == 403 and "dashboard" in answer.text, path
    for method, path in READS:
        for person in ("ada", "sam", "ada at the edge"):
            status = 404 if path == CHANGE else 200
            assert ask(api, method, path, person).status_code == status, path
    assert api.tables.changes == {}


def test_another_company(api):
    change = sent(api)
    path = f"/policy-changes/{change['change_id']}"
    assert ask(api, "GET", path, "gita").status_code == 404
    for what, content in (
        ("test", {"days": 7}), ("send", None), ("withdraw", None),
        ("decision", {"decision": "published", "answer": None, "seen_version": 1}),
    ):  # fmt: skip
        assert step(api, change, what, "gita", content).status_code == 404, what
    found = ask(api, "GET", "/policies", "gita").json()
    assert found == {"bundle_version": None, "published_at": None, "policies": [], "waiting": 0}
    assert ask(api, "GET", "/policy-changes", "gita", status="all").json()["changes"] == []
    assert ask(api, "GET", "/policies/versions", "gita").json()["versions"] == []
    assert ask(api, "GET", "/policies/silent", "gita").json()["policies"] == []
    # Without a bundle there is nothing to change yet.
    for content in (
        silent_out(),
        wanted(mode="enforce", form=FORM),
        wanted("restore", restore_version=1),
    ):
        assert made(api, content, "gita", 409)["status"] == 409


# What counts now


def test_the_policies(api):
    found = ask(api, "GET", "/policies", "sam").json()
    assert (found["bundle_version"], found["waiting"]) == (1, 0)
    assert found["published_at"] == "2026-12-27T10:01:00.000Z"
    allow, out, _ = found["policies"]
    assert allow == {
        "id": "base.allow", "title": "A title", "mode": "enforce", "result": "allow",
        "approver": None, "message": None, "built_in": True, "form": None,
        "cedar": cedar("base.allow", effect="permit"),
    }  # fmt: skip
    assert out["message"] == {"what": "W", "why": "Y", "next": "N"}
    ask(api, "GET", "/policies", "sam")
    assert api.decision.names() == {"/v1/bundles/check": 1}  # a bundle never changes


def test_a_changed_row_is_never_used(api, caplog):
    change = sent(api)
    good = api.tables.of(COMPANY)[1]["envelope"]
    stranger = ServerKeys((Ed25519PrivateKey.generate(),), bytes(32))
    payload = bundles.build(api.outside.keys, COMPANY, 1, FIRST[:1], RULES)
    older = bundles.build(api.outside.keys, COMPANY, 7, FIRST[:1], RULES)
    other = bundles.build(api.outside.keys, OTHER_COMPANY, 1, FIRST[:1], RULES)
    changed = json.loads(good) | {"payload": json.loads(stranger.sign_bundle(payload))["payload"]}
    keys = api.outside.keys
    for envelope in (
        json.dumps(changed), stranger.sign_bundle(payload).decode(), "private", "",
        keys.sign_bundle(older).decode(), keys.sign_bundle(other).decode(),
        keys.sign_answer(payload).decode(),
    ):  # fmt: skip
        api.tables.bundles[COMPANY, 1]["envelope"] = envelope
        for answer in (
            ask(api, "GET", "/policies"), ask(api, "GET", "/policies/silent"),
            ask(api, "GET", "/policy-changes"), decide(api, change), test_it(api, change),
            ask(api, "POST", "/policy-changes", content=silent_out()),
        ):  # fmt: skip
            assert answer.status_code == 503 and "operator" in answer.json()["title"]
        assert len(api.tables.of(COMPANY)) == 1
    assert "private" not in caplog.text and COMPANY in caplog.text
    api.tables.bundles[COMPANY, 1]["envelope"] = good
    assert decide(api, change).status_code == 200


def test_going_back_needs_a_good_older_bundle(api):
    api.tables.publish([*FIRST, policy("new.one")])
    stranger = ServerKeys((Ed25519PrivateKey.generate(),), bytes(32))
    payload = bundles.build(stranger, COMPANY, 1, [policy("base.allow", effect="permit")], RULES)
    api.tables.bundles[COMPANY, 1]["envelope"] = stranger.sign_bundle(payload).decode()
    made(api, wanted("restore", restore_version=1), status=503)


def test_the_versions(api):
    change = sent(api)
    assert decide(api, change).status_code == 200
    api.tables.publish(FIRST[:1])
    found = ask(api, "GET", "/policies/versions", limit=2).json()
    assert [one["bundle_version"] for one in found["versions"]] == [3, 2]
    assert [one["policies"] for one in found["versions"]] == [1, 3]
    assert found["versions"][0]["change"] is None and found["next_before"] == 2
    assert found["versions"][1]["change"] == {
        "change_id": change["change_id"], "kind": "set", "policy_id": "flow.out", "title": "A title"
    }  # fmt: skip
    rest = ask(api, "GET", "/policies/versions", before=2).json()
    assert [one["bundle_version"] for one in rest["versions"]] == [1] and not rest["next_before"]
    for wrong in ({"before": 0}, {"limit": 0}, {"limit": 101}, {"before": "x"}):
        assert ask(api, "GET", "/policies/versions", **wrong).status_code == 422


def test_the_templates(api, monkeypatch):
    monkeypatch.setattr(policyforms, "templates", lambda: [{"id": "secrets"}])
    assert ask(api, "GET", "/policy-templates").json() == {
        "templates": [{"id": "secrets"}],
        "built_in": [
            {"id": "prompt.no_secrets", "title": "T", "cedar": cedar("prompt.no_secrets")}
        ],
        "agents": ["claude_code", "codex"],
        "groups": ["finance"],
    }


# Drafts


def test_a_draft_of_a_mode(api):
    change = made(api)
    old = {"id": "flow.out", "title": "A title", "mode": "enforce", "result": "block",
           "approver": None, "message": {"what": "W", "why": "Y", "next": "N"},
           "cedar": cedar("flow.out")}  # fmt: skip
    assert change == {
        "change_id": change["change_id"], "kind": "set", "policy_id": "flow.out",
        "title": "A title", "mode": "silent", "cedar": cedar("flow.out"), "form": None,
        "restore_version": None, "note": NOTE, "status": "draft",
        "made_by": {"id": PEOPLE["ada"].user_id, "name": "Ada"}, "made_at": change["made_at"],
        "sent_at": None, "before": [old], "after": [old | {"mode": "silent"}], "stale": False,
        "test": None, "decided_by": None, "decided_at": None, "answer": None,
        "bundle_version": None, "may_decide": False,
    }  # fmt: skip
    # The whole set was checked, with the next number and the settings of the newest one.
    checked = api.decision.requests[-1]
    assert [one.id for one in checked.policies] == ["base.allow", "flow.out", "limit.deletes"]
    assert checked.bundle_version == 2 and checked.settings.approval_request_hours == 5
    assert api.tables.log == []


def test_a_draft_of_a_form(api):
    change = made(api, wanted(mode="enforce", form=FORM))
    assert change["policy_id"] == "company.no_unknown_sites" and change["form"] == FORM
    assert change["title"] == "No unknown sites" and change["before"] == []
    assert change["cedar"] == policyforms.to_cedar(
        change["policy_id"], policyforms.Form.model_validate(FORM)
    )
    assert [one["id"] for one in change["after"]] == [change["policy_id"]]
    # The own draft takes the name, and the same draft keeps it.
    assert made(api, wanted(mode="enforce", form=FORM))["policy_id"].startswith(
        "company.no_unknown_sites_"
    )
    path = f"/policy-changes/{change['change_id']}"
    again = ask(api, "PUT", path, content=wanted(mode="silent", form=FORM)).json()
    assert (again["policy_id"], again["mode"]) == (change["policy_id"], "silent")
    # Nobody else hears of the draft.
    other = made(api, wanted(mode="enforce", form=FORM), "ben")
    assert other["policy_id"] == change["policy_id"]
    replaced = made(api, wanted(policy_id="flow.out", mode="enforce", form=FORM))
    assert [one["id"] for one in replaced["before"]] == ["flow.out"]


def test_a_draft_keeps_its_own_id(api):
    """The dashboard sends no ID for a new policy, also when the draft changes."""
    content = wanted(mode="enforce", form=FORM)
    change = made(api, content)
    path = f"/policy-changes/{change['change_id']}"
    for note in ("Another reason for it", "And one more reason"):
        again = ask(api, "PUT", path, content=content | {"note": note}).json()
        assert (again["policy_id"], again["note"]) == ("company.no_unknown_sites", note)
    renamed = content | {"form": FORM | {"title": "Known sites only"}}
    assert ask(api, "PUT", path, content=renamed).json()["policy_id"] == "company.known_sites_only"


def test_a_draft_of_a_text(api):
    change = made(api, wanted(policy_id="own.one", mode="enforce", cedar=cedar("own.one")))
    assert (change["policy_id"], change["form"]) == ("own.one", None)
    gone = made(api, wanted("remove", policy_id="flow.out"))
    assert gone["after"] == [] and gone["before"][0]["id"] == "flow.out"
    assert (gone["title"], gone["mode"], gone["cedar"]) == ("A title", None, None)


def test_a_text_that_the_engine_refuses(api, caplog):
    text = cedar("own.one", more=" when { ((private")
    answer = ask(
        api, "POST", "/policy-changes",
        content=wanted(policy_id="own.one", mode="enforce", cedar=text),
    )  # fmt: skip
    assert answer.status_code == 422 and answer.headers["content-type"].startswith(
        "application/problem+json"
    )
    assert set(answer.json()) == {"title", "status", "problems"}
    assert answer.json()["problems"] == [f"own.one: broken {text}"]
    api.decision.problems = ["x" * 1000] * 1000
    problems = made(api, status=422)["problems"]
    assert len(problems) == 100 and {len(one) for one in problems} == {300}
    large = wanted(policy_id="own.one", mode="enforce", cedar="x" * 65537)
    assert "65536" in made(api, large, status=422)["problems"][0]
    assert api.tables.changes == {} and "private" not in caplog.text


def test_bad_drafts(api):
    good = [silent_out(), wanted("remove", policy_id="flow.out")]
    form = wanted(mode="enforce", form=FORM)
    bad = [
        b"", b"[]", b"{}", b"\xff", wanted("other"), wanted(), wanted(mode="silent"),
        wanted(policy_id="flow.out"), silent_out(note="short"), silent_out(note="x" * 501),
        silent_out(note="\u202e" * 20), silent_out(restore_version=1), silent_out(mode="off"),
        silent_out(policy_id="../x"), form | {"cedar": "x"}, form | {"form": FORM | {"more": 1}},
        good[1] | {"mode": "silent"}, good[1] | {"cedar": "x"}, good[1] | {"policy_id": None},
        wanted("restore"), wanted("restore", restore_version=0),
        wanted("restore", restore_version="1"),
        wanted("restore", restore_version=1, policy_id="flow.out"),
    ]  # fmt: skip
    for content in bad:
        assert ask(api, "POST", "/policy-changes", content=content).json() == WRONG, content
    assert ask(api, "POST", "/policy-changes", content=b"x" * (2 << 20)).status_code == 413
    for content in (silent_out(policy_id="no.such"), wanted("remove", policy_id="no.such"),
                    wanted("restore", restore_version=9)):  # fmt: skip
        assert made(api, content, status=404)
    for content in (wanted(policy_id="flow.out", mode="enforce"),
                    wanted("restore", restore_version=1)):  # fmt: skip
        assert made(api, content, status=422)["title"] == "This changes nothing."
    assert api.tables.changes == {}


def test_a_note_loses_its_passwords(api):
    assert made(api, silent_out(note=f"The key is {KEY}"))["note"] == "The key is [SECRET]"


def test_only_the_maker_sees_and_changes_a_draft(api):
    change = made(api)
    path = f"/policy-changes/{change['change_id']}"
    for person in ("ben", "sam"):
        assert ask(api, "GET", path, person).status_code == 404
        assert test_it(api, change, person).status_code == 404
        assert ask(api, "GET", "/policy-changes", person, status="all").json()["changes"] == []
    assert ask(api, "PUT", path, "ben", silent_out()).status_code == 404
    assert step(api, change, "withdraw").json()["status"] == "withdrawn"
    assert ask(api, "GET", path, "sam").status_code == 404  # it was never sent
    assert ask(api, "PUT", path, content=silent_out()).status_code == 409
    assert step(api, change, "withdraw").status_code == 409


def test_too_many_drafts(api):
    for _ in range(policies.MOST_DRAFTS):
        change = made(api)
    made(api, status=429)
    made(api, person="ben")
    step(api, change, "withdraw")
    made(api)


def test_when_the_engine_is_away(api, caplog):
    change = sent(api)
    api.outside.engine._known.clear()
    api.decision.status = 500
    for answer in (
        ask(api, "GET", "/policies"), ask(api, "GET", "/policy-templates"), decide(api, change),
        ask(api, "POST", "/policy-changes", content=silent_out()), test_it(api, change, "sam"),
    ):  # fmt: skip
        assert answer.status_code == 503 and "private" not in answer.text
    # The reasons about policies of others are not for a reader.
    api.decision.status, api.decision.problems = 200, ["private"]
    answer = ask(api, "GET", "/policies")
    assert answer.status_code == 503 and "private" not in answer.text + caplog.text
    assert len(api.tables.of(COMPANY)) == 1


# Sending


def test_sending_needs_a_test_of_this_content(api):
    change = made(api)
    assert step(api, change, "send").status_code == 409
    assert test_it(api, change).status_code == 200
    path = f"/policy-changes/{change['change_id']}"
    assert ask(api, "GET", path).json()["test"]["days"] == 30
    new = ask(api, "PUT", path, content=wanted("remove", policy_id="flow.out")).json()
    assert new["test"] is None and new["kind"] == "remove"
    assert step(api, change, "send").status_code == 409
    assert test_it(api, change).status_code == 200
    waiting = step(api, change, "send").json()
    assert waiting["status"] == "waiting" and waiting["sent_at"] and not waiting["may_decide"]
    assert step(api, change, "send").status_code == 409
    assert ask(api, "PUT", path, content=silent_out()).status_code == 409
    for person in ("ben", "sam"):
        assert ask(api, "GET", path, person).json()["may_decide"] is True
        assert step(api, change, "withdraw", person).status_code == 403
        assert step(api, change, "send", person).status_code == 403
    assert ask(api, "PUT", path, "ben", silent_out()).status_code == 403
    assert ask(api, "GET", "/policies", "sam").json()["waiting"] == 1
    assert ask(api, "GET", "/policies").json()["waiting"] == 0
    assert test_it(api, change, "sam").status_code == 200  # the second person can test as well


def test_a_stale_change(api):
    change, other = made(api), made(api, wanted("remove", policy_id="limit.deletes"))
    test_it(api, change), test_it(api, other)
    api.tables.publish([FIRST[0], policy("flow.out", title="Another"), FIRST[2]])
    path = f"/policy-changes/{change['change_id']}"
    assert ask(api, "GET", path).json()["stale"] is True
    assert step(api, change, "send").status_code == 409
    # The other policy is still the same.
    waiting = step(api, other, "send").json()
    assert waiting["stale"] is False
    stale = {one["change_id"]: one["stale"] for one in
             ask(api, "GET", "/policy-changes").json()["changes"]}  # fmt: skip
    assert stale == {change["change_id"]: True, other["change_id"]: False}
    api.tables.publish(FIRST[:2])  # an operator was faster
    assert decide(api, waiting, seen=3).status_code == 409
    refused = decide(api, waiting, "sam", "refused", "It is gone already", 3).json()
    assert refused["status"] == "refused" and refused["stale"] is False
    # A new content belongs to the policies of now.
    new = ask(api, "PUT", path, content=silent_out()).json()
    assert new["stale"] is False and new["before"][0]["title"] == "A title"


def test_a_restore_is_stale_when_anything_changed(api):
    api.tables.publish(FIRST[:2])
    change = sent(api, wanted("restore", restore_version=1))
    assert change["title"] == "Go back to version 1" and change["policy_id"] is None
    assert [one["id"] for one in change["after"]] == ["limit.deletes"] and change["before"] == []
    api.tables.publish([FIRST[0]])
    assert decide(api, change, seen=3).status_code == 409


# Deciding


def test_publishing(api):
    change = sent(api, wanted(mode="enforce", form=FORM))
    answer = decide(api, change, answer="ok")
    assert answer.status_code == 200, answer.text
    done = answer.json()
    assert (done["status"], done["bundle_version"], done["answer"]) == ("published", 2, "ok")
    assert done["decided_by"] == {"id": PEOPLE["sam"].user_id, "name": "Sam"}
    assert done["decided_at"] and not done["may_decide"] and not done["stale"]
    bundle = newest(api)
    assert bundle.bundle_version == 2 and bundle.settings == RULES
    assert [one.id for one in bundle.policies] == [
        "base.allow", "flow.out", "limit.deletes", "company.no_unknown_sites"
    ]  # fmt: skip
    # Exactly these bytes were checked.
    assert api.decision.requests[-1].created_at == bundle.created_at
    assert api.tables.words["company.no_unknown_sites"][0] == "No unknown sites"
    shown = ask(api, "GET", "/policies").json()["policies"][-1]
    assert shown["form"] == FORM
    # What it was then stays, also after the policy went away.
    api.tables.publish(FIRST)
    path = f"/policy-changes/{change['change_id']}"
    later = ask(api, "GET", path).json()
    assert (later["before"], later["after"]) == (done["before"], done["after"])
    assert later["after"][0]["id"] == "company.no_unknown_sites"


def test_removing_and_going_back(api):
    assert decide(api, sent(api, wanted("remove", policy_id="flow.out"))).status_code == 200
    assert [one.id for one in newest(api).policies] == ["base.allow", "limit.deletes"]
    back = sent(api, wanted("restore", restore_version=1))  # it needs no test
    assert back["test"] is None
    assert decide(api, back, person="ada", seen=2).status_code == 403  # two people, also here
    assert decide(api, back, person="ben", seen=2).status_code == 200
    assert newest(api).bundle_version == 3
    assert [one.model_dump() for one in newest(api).policies] == FIRST


def test_two_people_are_needed(api):
    change = sent(api)
    assert decide(api, change, "ada").status_code == 403
    assert decide(api, change, "ada", "refused", "Not a good idea").status_code == 403
    assert len(api.tables.of(COMPANY)) == 1
    draft = made(api)
    assert decide(api, draft, "ada").status_code == 403
    assert decide(api, draft, "sam").status_code == 404
    assert decide(api, change).status_code == 200
    assert decide(api, change, seen=2).status_code == 409


def test_refusing(api):
    change = sent(api)
    for answer in (None, "short", "x" * 501, "\u202e" * 20):
        assert decide(api, change, "sam", "refused", answer).status_code == 422
    done = decide(api, change, "sam", "refused", f"Not now, {KEY}").json()
    assert (done["status"], done["answer"]) == ("refused", "Not now, [SECRET]")
    assert done["before"] and done["bundle_version"] is None and len(api.tables.of(COMPANY)) == 1


def test_bad_decisions(api):
    change, good = sent(api), {"decision": "published", "answer": None, "seen_version": 1}
    for content in (
        b"", b"{}", {"decision": "published", "answer": None}, good | {"decision": "approved"},
        good | {"seen_version": "1"}, good | {"seen_version": 0}, good | {"answer": "x" * 501},
    ):  # fmt: skip
        assert step(api, change, "decision", "sam", content).status_code == 422, content
    for seen in (None, 2):
        assert decide(api, change, seen=seen).status_code == 409
    for path in ("/policy-changes/x", f"/policy-changes/{new_id('evt')}"):
        assert ask(api, "GET", path).status_code == 422
    # The policies were fine when they were drafted.
    api.outside.engine._known.clear()
    keep, api.decision._words = api.decision._words, None
    api.decision.problems = ["private"]
    answer = decide(api, change)
    assert answer.status_code == 409 and "private" not in answer.text
    api.decision._words, api.decision.problems = keep, []
    assert len(api.tables.of(COMPANY)) == 1
    assert api.tables.changes[change["change_id"]]["status"] == "waiting"


def test_two_decisions_at_the_same_time(api):
    first, second = sent(api), sent(api, wanted("remove", policy_id="limit.deletes"))

    async def both(one, other):
        return await asyncio.gather(
            *(
                policies.decide(
                    api.outside, PEOPLE[name], change["change_id"], "published", None, 1
                )
                for name, change in (("sam", one), ("ben", other))
            ),
            return_exceptions=True,
        )

    found = asyncio.run(both(first, first))
    assert sum(isinstance(one, dict) for one in found) == 1
    assert any(isinstance(one, policies.MovedError | policies.WrongStatusError) for one in found)
    assert list(api.tables.of(COMPANY)) == [2, 1]
    assert decide(api, second, seen=1).status_code == 409


@pytest.mark.parametrize("how", ["turn", "before reading", "newer", "same number"])
def test_an_operator_publishes_at_the_same_moment(api, how, monkeypatch):
    change = sent(api)
    if how == "turn":
        api.tables.publishing = True
    elif how == "before reading":  # after the look at the number, before the policies are read
        real = policies._sets

        async def later(*values):
            api.tables.publish(FIRST[:2])  # the policy of the change stays the same
            return await real(*values)

        monkeypatch.setattr(policies, "_sets", later)
    elif how == "newer":
        api.tables.before_decision = lambda: api.tables.publish(FIRST[:1])
    else:  # one that does not take turns, so only the primary key is left

        async def store(*_):
            raise asyncpg.UniqueViolationError("private")

        monkeypatch.setattr(bundles, "store", store)
    answer = decide(api, change)
    assert answer.status_code == 409 and "private" not in answer.text
    assert api.tables.changes[change["change_id"]]["status"] == "waiting"


def test_the_lists(api):
    changes = [made(api) for _ in range(3)]
    waiting = sent(api, wanted("remove", policy_id="flow.out"))
    done = sent(api, wanted("remove", policy_id="limit.deletes"))
    decide(api, done, "sam", "refused", "Not a good idea")

    def listed(person="ada", **query):
        answer = ask(api, "GET", "/policy-changes", person, **query)
        assert answer.status_code == 200, answer.text
        return answer.json()

    opened = [waiting["change_id"], *(one["change_id"] for one in reversed(changes))]
    assert [one["change_id"] for one in listed()["changes"]] == opened
    assert [one["change_id"] for one in listed("sam")["changes"]] == [waiting["change_id"]]
    assert [one["change_id"] for one in listed(status="decided")["changes"]] == [done["change_id"]]
    assert len(listed(status="all")["changes"]) == 5
    assert not {"cedar", "form", "before", "after", "test"} & listed()["changes"][0].keys()
    seen, cursor = [], None
    while True:
        page = listed(limit=2, **({"cursor": cursor} if cursor else {}))
        seen += [one["change_id"] for one in page["changes"]]
        if not (cursor := page["next_cursor"]):
            break
    assert seen == opened
    for wrong in ({"limit": 0}, {"limit": 201}, {"cursor": "x"}, {"status": "draft"}):
        assert ask(api, "GET", "/policy-changes", **wrong).status_code == 422


# Testing a change


def test_the_numbers_of_a_test(api):
    for number in range(8):
        api.history.add(user=number % 6, session=number % 7)
    api.history.add(basis=False)
    api.history.add(user=1, session=1, kind="prompt_submitted", effects=[], tool=None)
    api.history.add(user=2, session=2, kind="action_finished", agent={"product": "claude_code"})
    api.decision.changed = lambda index, event: index != 0 and ("ask_person", "block")
    change = made(api)
    found = test_it(api, change, days=7).json()
    assert found["days"] == 7 and found["bundle_version"] == 1 and found["complete"] is True
    assert (found["asked"], found["fixed"], found["unknown"]) == (10, 0, 1)
    assert (found["changed"], found["sessions"], found["few_people"]) == (9, 7, False)
    assert found["outcomes"] == [{"before": "ask_person", "after": "block", "count": 9}]
    assert found["agents"] == [{"name": "codex", "count": 8}, {"name": "claude_code", "count": 1}]
    assert found["effects"] == [
        {"name": "send_external", "count": 7}, {"name": "receive_result", "count": 1},
        {"name": "submit_prompt", "count": 1},
    ]  # fmt: skip
    assert found["places"] == [{"name": "files.example.net", "count": 9}]
    assert sum(one["count"] for one in found["by_day"]) == 9
    assert "usr_" not in json.dumps(found) and "ses_" not in json.dumps(found)
    path = f"/policy-changes/{change['change_id']}"
    assert ask(api, "GET", path).json()["test"] == found
    # Only what is needed went to the engine.
    event = api.decision.again["events"][0]
    assert set(event) == {"event_type", *policytests.FIELDS}
    (line,) = api.tables.log
    assert (line["action"], line["change_id"], line["people"]) == (
        "test_policy", change["change_id"], []
    )  # fmt: skip
    assert api.tables.turns == [] and api.tables.taken == [f"policy-test/{COMPANY}"]


def test_what_a_test_does_with_silent_policies(api):
    api.history.add()
    api.tables.publish([*FIRST, policy("now.silent", "silent")])

    def modes(content):
        assert test_it(api, made(api, content)).status_code == 200
        name = content["policy_id"] or "company.no_unknown_sites"
        sides = (api.decision.again[side] for side in ("before", "after"))
        return [{one["id"]: one["mode"] for one in side}.get(name) for side in sides]

    # What is enforced today is tested as it would be. Otherwise nobody sees what gets lost.
    assert modes(silent_out()) == ["enforce", "silent"]
    assert modes(silent_out(cedar=cedar("flow.out", title="New"))) == ["enforce", "silent"]
    assert modes(wanted("remove", policy_id="flow.out")) == ["enforce", None]
    # A new one, or one that is silent today, is tested as if it was enforced.
    assert modes(wanted(mode="silent", form=FORM)) == [None, "enforce"]
    text = cedar("now.silent", title="New")
    changed = wanted(policy_id="now.silent", mode="silent", cedar=text)
    assert modes(changed) == ["silent", "enforce"]
    assert modes(wanted(policy_id="now.silent", mode="enforce")) == ["silent", "enforce"]
    assert modes(wanted("remove", policy_id="now.silent")) == ["silent", None]


def test_few_people(api):
    for number in range(20):
        api.history.add(user=number % 4, session=number)
    found = test_it(api, made(api)).json()
    assert (found["changed"], found["sessions"], found["few_people"]) == (20, 20, True)
    assert found["outcomes"]
    for name in ("agents", "effects", "places", "by_day"):
        assert found[name] == [], name


def test_a_policy_that_names_a_person(api):
    named = cedar("own.one", more=' when { principal == Pharos::User::"usr_1" }')
    change = made(api, wanted(policy_id="own.one", mode="enforce", cedar=named))
    assert test_it(api, change).status_code == 422
    # Also when it only goes away
    api.tables.publish([*FIRST, {"id": "own.one", "mode": "enforce", "cedar": named}])
    assert test_it(api, made(api, wanted("remove", policy_id="own.one"))).status_code == 422
    assert api.history.asked == [] and api.tables.log == []
    # Another policy in the same set does not matter.
    assert test_it(api, made(api)).status_code == 200


def test_the_parts_of_a_test(api, monkeypatch):
    monkeypatch.setattr(policytests, "MOST_IN_PART", 3)
    monkeypatch.setattr(policytests, "MOST_EVENTS", 7)
    for number in range(8):
        api.history.add(user=number, size=policytests.MAX_PART if number == 1 else 700)
    found = test_it(api, made(api)).json()
    assert (found["asked"], found["complete"]) == (7, False)
    # The large one is alone.
    assert api.decision.names()["/v1/decide-again"] == 4
    parts = [values for query, values in api.history.asked if query == policytests._EVENTS]
    assert [(one["first_id"], one["last_id"]) for one in parts] == [
        ("evt_000000", "evt_000000"), ("evt_000001", "evt_000001"),
        ("evt_000004", "evt_000002"), ("evt_000006", "evt_000005"),
    ]  # fmt: skip


def test_one_wrong_event_does_not_stop_the_test(api):
    """The real engine refuses a whole part when a basis does not belong to its event."""
    api.history.add()
    for wrong in (
        {"basis": BASIS | {"asked": [True, False]}}, {"basis": BASIS | {"removable": 1}},
        {"tool": None}, {"agent": None}, {"kind": "prompt_submitted"},
    ):  # fmt: skip
        api.history.add(**wrong)
    found = test_it(api, made(api)).json()
    assert (found["asked"], found["unknown"]) == (1, 5)
    assert sum("basis" in one for one in api.decision.again["events"]) == 1


def test_no_request_is_too_large(monkeypatch):
    monkeypatch.setattr(policytests, "MAX_PART", 1000)
    events = Events()
    for _ in range(5):
        events.add(tool={"name": "x" * 200})

    async def run():
        return [one async for one in policytests._requests(events.rows, b'{"events": [')]

    found = asyncio.run(run())
    assert len(found) > 1 and sum(len(rows) for rows, _ in found) == 5
    for rows, body in found:
        assert len(body) <= 1000 and len(json.loads(body)["events"]) == len(rows)


def test_a_double_counts_once(api):
    """The history can give an event in a part where the list does not have it."""
    for number in range(4):
        api.history.add(user=number)
    find = api.history.find

    async def twice(tenant_id, query, **values):
        rows = await find(tenant_id, query, **values)
        if query == policytests._EVENTS:
            rows.append(rows[0] | {"at": str(int(rows[0]["at"]) + 1)})
        return rows

    api.history.find = twice
    found = test_it(api, made(api)).json()
    assert (found["asked"], found["complete"]) == (4, True)


def test_a_test_that_takes_too_long(api, monkeypatch):
    monkeypatch.setattr(policytests, "LONGEST", 0.05)
    api.history.add()
    change = made(api)
    api.history.wait = 1
    found = test_it(api, change).json()
    assert (found["complete"], found["asked"]) == (False, 0)
    assert api.tables.turns == []


def test_too_many_tests(api, monkeypatch):
    change = made(api)
    api.tables.busy = True
    assert test_it(api, change).status_code == 429
    api.tables.busy = False
    monkeypatch.setattr(policytests, "_TURNS", asyncio.Semaphore(0))
    assert test_it(api, change).status_code == 429
    assert api.tables.log == [] and api.tables.turns == []


def test_nobody_replaces_the_own_test_after_sending(api):
    api.history.add()
    change = sent(api)
    assert test_it(api, change, days=7).status_code == 409
    assert step(api, change, "decision", "sam", None).status_code == 422  # still open
    assert ask(api, "GET", f"/policy-changes/{change['change_id']}").json()["test"]["days"] == 30
    assert test_it(api, change, "sam", days=7).status_code == 200


def test_a_test_that_fails(api, caplog):
    api.history.add()
    change = made(api)
    api.history.problem = HistoryRefused("ClickHouse: status 500, code 159")
    assert test_it(api, change).status_code == 503
    api.history.problem = None
    for answer in ({}, {"asked": 1, "fixed": 0, "unknown": 0, "changed": [{"index": 5}]}, []):
        api.decision._again = lambda _, answer=answer: answer
        assert test_it(api, change).status_code == 503
    assert api.tables.turns == [] and not policytests._TURNS.locked()
    path = f"/policy-changes/{change['change_id']}"
    assert ask(api, "GET", path).json()["test"] is None
    assert len(api.tables.log) == 4  # the line comes before the numbers
    for days in (0, 1, 8, 31, "7", None):
        assert test_it(api, change, days=days).status_code == 422
    step(api, change, "withdraw")
    assert test_it(api, change).status_code == 409


def test_a_draft_that_changes_during_its_test(api):
    api.history.add()
    change = made(api)
    row = api.tables.changes[change["change_id"]]

    def meanwhile(*_):
        api.tables.changes[change["change_id"]]["revision"] += 1
        return None

    api.decision.changed = meanwhile
    assert test_it(api, change).status_code == 409 and row["test"] is None


def test_the_counter_stays_small(monkeypatch):
    monkeypatch.setattr(policytests, "_MOST_NAMES", 10)
    count = policytests.Count()
    for number in range(100):
        count._add("places", [f"n{number}.example.net", "often.example.net", "", None])
        assert len(count.names["places"]) <= 11
    assert count.names["places"].most_common(1) == [("often.example.net", 100)]


# Silent policies


def silent_row(what, name="", number=6, people=5, one="flow.out"):
    return {"policy": one, "what": what, "name": name, "number": str(number),
            "sessions": "4", "people": people}  # fmt: skip


def test_what_silent_policies_would_have_changed(api):
    silent = [FIRST[0], policy("flow.out", "silent"), policy("limit.deletes", "silent")]
    api.tables.publish([*silent[:2], FIRST[2]])
    api.tables.publish(silent)
    api.tables.publish(silent)
    api.history.silent = [
        silent_row("total"), silent_row("day", "2026-12-27", 4), silent_row("day", "2026-12-26", 2),
        silent_row("agent", "codex"), silent_row("agent", ""), silent_row("effect", "delete"),
        silent_row("total", one="limit.deletes", people=4, number=9),
        silent_row("agent", "codex", one="limit.deletes", people=4),
    ]  # fmt: skip
    found = ask(api, "GET", "/policies/silent", "sam", days=7).json()
    out, deletes = found["policies"]
    assert out == {
        "id": "flow.out", "title": "A title", "result": "block",
        "since": "2026-12-27T10:02:00.000Z", "changed": 6, "sessions": 4, "few_people": False,
        "agents": [{"name": "codex", "count": 6}], "effects": [{"name": "delete", "count": 6}],
        "by_day": [{"day": "2026-12-26", "count": 2}, {"day": "2026-12-27", "count": 4}],
    }  # fmt: skip
    assert deletes["since"] == "2026-12-27T10:03:00.000Z"
    assert (deletes["changed"], deletes["few_people"], deletes["agents"]) == (9, True, [])
    ((_, values),) = api.history.asked
    assert values["ids"] == "['flow.out','limit.deletes']" and values["versions"] == "[2,3]"
    assert [one["action"] for one in api.tables.log] == ["silent_results"]
    api.history.silent = []
    none = ask(api, "GET", "/policies/silent").json()["policies"][0]
    assert (none["changed"], none["few_people"], none["by_day"]) == (0, True, [])
    for days in (0, 1, 31, 91):
        assert ask(api, "GET", "/policies/silent", days=days).status_code == 422


def test_no_silent_policy(api):
    assert ask(api, "GET", "/policies/silent").json()["policies"] == []
    assert api.history.asked == []


# The rest


def test_the_export_has_the_work_on_policies(api):
    sent_one, own = sent(api), made(api, silent_out(note="Only for the person"))
    decide(api, sent_one, answer="A good idea")

    async def work(name, full):
        async with api.tables.company(COMPANY) as connection:
            return await policies.own_changes(connection, COMPANY, PEOPLE[name].user_id, full)

    drafted, last = asyncio.run(work("ada", False))
    assert drafted == {
        "type": "decision", "change_id": sent_one["change_id"], "kind": "set",
        "policy_id": "flow.out", "title": "A title", "decision": "drafted", "reason": NOTE,
        "decided_at": sent_one["made_at"],
    }  # fmt: skip
    assert last["change_id"] == own["change_id"]
    # The privacy officer does not see a draft that was never sent.
    assert asyncio.run(work("ada", True)) == [drafted]
    (decided,) = asyncio.run(work("sam", True))
    assert (decided["decision"], decided["reason"]) == ("published", "A good idea")
    assert "own_changes" in privacy.own_work.__code__.co_names


def test_the_migration_knows_every_action():
    text = (resources.files("pharos_server") / "migrations/0011_policies.sql").read_text("utf-8")
    actions = set(re.findall(r"'(\w+)'", text[text.index("access_log_action_check\n") :]))
    assert actions == accesslog.ACTIONS


def test_an_operator_publishes(api, monkeypatch, tmp_path, capsys):
    """The same code as in the API, with the owner of the database."""
    folder, rules = tmp_path / "policies", tmp_path / "settings.json"
    folder.mkdir()
    (folder / "base.allow.cedar").write_text(cedar("base.allow", effect="permit"))
    rules.write_text(RULES.model_dump_json())
    asked = []

    class Owner:
        def __getattr__(self, name):
            return getattr(api.tables, name)

        def transaction(self):
            return api.tables.company(COMPANY)

        async def fetchval(self, query, *values):
            if "FROM tenants" in query:
                return values[0] if values[0] == COMPANY else None
            return await api.tables.fetchval(query, *values)

        async def execute(self, query, *values):
            asked.append(query)
            if "INSERT INTO bundles" in query:
                return api.tables.put(values[1], values[2])
            return await api.tables.execute(query, *values)

        async def close(self):
            pass

    async def owner(_):
        return Owner()

    settings = ServerSettings(decision_token="token", keys_file="x")  # noqa: S106
    monkeypatch.setattr(admin, "_owner", owner)
    monkeypatch.setattr(admin, "read_keys", lambda _: api.outside.keys)
    monkeypatch.setattr(admin, "read_settings", lambda: settings)
    engine = bundles.Engine
    monkeypatch.setattr(
        bundles, "Engine", lambda url, token: engine(url, token, httpx.MockTransport(api.decision))
    )
    words = ["publish", COMPANY, str(folder), str(rules)]
    assert admin.main(words) == 0 and capsys.readouterr().out.strip() == "2"
    assert asked[0] == bundles.WAIT_FOR_TURN
    assert newest(api).bundle_version == 2 and "base.allow" in api.tables.words
    assert admin.main(["publish", OTHER_COMPANY, *words[2:]]) == 1
    (folder / "base.allow.cedar").write_text(cedar("base.allow", more="(("))
    assert admin.main(words) == 1 and "broken" in capsys.readouterr().err
    api.decision.status = 500
    assert admin.main(words) == 1 and "answered 500" in capsys.readouterr().err
    assert len(api.tables.of(COMPANY)) == 2


def test_the_api_needs_the_engine():
    with pytest.raises(SettingsError, match="PHAROS_DECISION_TOKEN"):
        ServerSettings().need("decision_token")


def test_nothing_private_in_the_log(api, caplog):
    caplog.set_level(logging.INFO)
    change = sent(api, silent_out(note="something private"))
    decide(api, change, answer="also private")
    assert "private" not in caplog.text
