"""What the server does for vendor clouds, without its services: the routes under /internal, the
way of the events into the queue, GET /vendors, and imported events everywhere else."""

import asyncio
import contextlib
import json
import re
from datetime import UTC, datetime, timedelta
from pathlib import Path
from types import SimpleNamespace

import privacy_routes
import pytest
import test_approvals as asking
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from fastapi import FastAPI
from fastapi.testclient import TestClient
from starlette.exceptions import HTTPException

from pharos_server import approvals, bundles, datamap, history, policytests
from pharos_server.api import app as whole
from pharos_server.api import approvals as approval_routes
from pharos_server.api import detect, devices, internal, vendors
from pharos_server.api.callers import ADMIN, SECURITY
from pharos_server.contracts import ContractError, DetectAnswer
from pharos_server.contracts import Settings as PolicySettings
from pharos_server.detect.service import BusyError
from pharos_server.envelopes import EVENT_BATCH, ServerKeys, raw_public, seal
from pharos_server.history import IMPORTED_FROM, History, Place
from pharos_server.ids import new_id
from pharos_server.queue import QueueError
from pharos_server.settings import Settings, SettingsError
from pharos_server.signin import Device, NotSignedIn, Person, SignIn
from pharos_server.story import build, exported
from pharos_server.workers import sequences, vendor_events, vendor_late
from pharos_server.workers.store import summaries

COMPANY, DEVICE, USER = new_id("ten"), new_id("dev"), new_id("usr")
TOKEN = "made-up-" * 5
NOW = datetime(2026, 12, 28, 10, tzinfo=UTC)
ROOT = Path(__file__).parents[2]
MIGRATION = Path(vendor_events.__file__).parents[1] / "migrations/0012_vendors.sql"


def event(number=1, **changes):
    value = {
        "schema_version": "1.2",
        "event_id": new_id("evt"),
        "event_type": "session_started",
        "occurred_at": "2026-12-28T10:00:00.000Z",
        "received_at": None,
        "device_sequence": number,
        "tenant_id": COMPANY,
        "session": {
            "id": new_id("ses"), "vendor_session_id": "c", "parent_session_id": None,
            "sub_agent_id": None,
        },
        "actor": {
            "user_id": USER, "device_id": DEVICE, "groups": [], "identity_source": "vendor"
        },
        "agent": {
            "vendor": "anthropic", "product": "claude_ai", "version": None,
            "connector": "claude_enterprise",
        },
        "checkpoint": "agent_startup",
        **dict.fromkeys(("action_id", "tool", "content", "verdict", "enforcement")),
        **dict.fromkeys(("outcome", "details")),
        "effects": [], "findings": [], "labels": [], "labels_added": [],
    }  # fmt: skip
    return value | changes


def prompt(number=1, **changes):
    value = json.loads(
        (ROOT / "contracts/examples/event/valid-vendor-prompt.json").read_text(encoding="utf-8")
    )
    value |= {
        "event_id": new_id("evt"),
        "device_sequence": number,
        "tenant_id": COMPANY,
        "actor": value["actor"] | {"user_id": USER, "device_id": DEVICE},
    }
    return value | changes


# The way into the queue


class Table:
    """vendor_events of one company."""

    def __init__(self, *events, cut=None):
        self.rows = [
            {"id": n, "event": json.dumps(one), "created_at": NOW + timedelta(seconds=n)}
            for n, one in enumerate(events, 1)
        ]
        self.cut, self.turn, self.order = cut, True, []

    async def companies_with_vendor_work(self):
        return [COMPANY] if self.rows else []

    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        before = list(self.rows)
        try:
            yield self
        except BaseException:
            self.rows = before
            raise

    async def fetchval(self, query, *values):
        if query == vendor_events._TURN:
            return self.turn
        assert query == vendor_events._CUT
        return self.cut if self.cut and values[1] <= self.cut < values[2] else None

    async def fetch(self, query, *values):
        if query == vendor_events._NEXT:
            return self.rows[: vendor_events.MOST_EVENTS]
        if query == vendor_late._NEW:
            return []
        assert query == vendor_events._DEVICES
        return [{"device_id": DEVICE, "user_id": USER}] if DEVICE in values[1] else []

    async def execute(self, query, *values):
        self.order.append(query)
        if query == vendor_events._DONE:
            self.rows = [one for one in self.rows if one["id"] not in values[1]]


class Queue:
    def __init__(self, away=False):
        self.batches, self.away = [], away

    async def put(self, batch):
        if self.away:
            raise QueueError("away")
        self.batches.append(batch)


def move(table, queue=None):
    queue = queue or Queue()
    return asyncio.run(vendor_events.once(table, queue)), queue


def test_events_go_into_the_queue_in_their_order():
    events = [prompt(n) for n in range(1, 4)]
    table = Table(*events)
    count, queue = move(table)
    (batch,) = queue.batches
    assert count == 3 and table.rows == [] and batch.tenant_id == COMPANY
    assert [one["event_id"] for one in batch.events] == [one["event_id"] for one in events]
    assert batch.received_at == "2026-12-28T10:00:03.000Z"
    assert {one["received_at"] for one in batch.events} == {batch.received_at}
    assert vendor_events._FORGET in table.order
    assert move(table)[0] == 0


def test_an_event_stays_until_the_queue_has_it():
    table = Table(prompt())
    with pytest.raises(QueueError):
        move(table, Queue(away=True))
    assert len(table.rows) == 1
    table.turn = False  # another worker moves the events of this company
    count, queue = move(table)
    assert count == 0 and queue.batches == [] and len(table.rows) == 1


def test_a_deletion_cuts_a_batch():
    table = Table(*(prompt(n) for n in range(1, 5)), cut=NOW + timedelta(seconds=2))
    queue = Queue()
    assert move(table, queue)[0] == 2 and move(table, queue)[0] == 2
    assert [len(one.events) for one in queue.batches] == [2, 2]
    assert queue.batches[0].received_at == "2026-12-28T10:00:02.000Z"


@pytest.mark.parametrize(
    "wrong",
    [
        [], None, "x", {}, {"actor": []}, prompt(tenant_id=new_id("ten")), prompt(imported=True),
        prompt(actor=prompt()["actor"] | {"user_id": new_id("usr")}),
        prompt(actor=prompt()["actor"] | {"device_id": new_id("dev")}),
        prompt(actor=prompt()["actor"] | {"identity_source": "enrolled"}),
        prompt(event_type="something"), prompt(device_sequence=0), prompt(session=None),
        prompt(event_type="connector_changed"), prompt(event_type="edge_health"),
        "[" * 3000 + "]" * 3000, '{"x":1' + "0" * 5000 + "}",
    ],
    ids=range(17),
)  # fmt: skip
def test_the_listener_cannot_invent_other_events(wrong, caplog):
    table = Table(prompt(), wrong)
    if isinstance(wrong, str) and len(wrong) > 1:
        table.rows[1]["event"] = wrong
    count, queue = move(table)
    assert count == 2 and table.rows == [] and len(queue.batches[0].events) == 1
    assert "is wrong" in caplog.text and USER not in caplog.text


def test_the_loop_goes_on_after_a_problem(monkeypatch):
    monkeypatch.setattr(vendor_events, "_LONG_PAUSE", 0.0)
    table, queue = Table(prompt()), Queue(away=True)

    async def go():
        stop = asyncio.Event()
        task = asyncio.create_task(vendor_events.run(table, queue, stop))
        await asyncio.sleep(0.05)
        queue.away = False
        while table.rows:
            await asyncio.sleep(0.01)
        stop.set()
        await asyncio.wait_for(task, 5)

    asyncio.run(go())
    assert len(queue.batches) == 1


def test_batches_have_a_size():
    events = [{"x": "a" * 1000} for _ in range(1200)]
    assert [len(one) for one in vendor_events.parts(events)] == [500, 500, 200]
    large = [{"x": "a" * size} for size in (600_000, 600_000, 1_100_000, 10)]
    assert [len(one) for one in vendor_events.parts(large)] == [1, 1, 1, 1]
    assert list(vendor_events.parts([])) == []


def test_a_device_cannot_say_that_something_was_imported():
    """Otherwise it could send an action without a verdict."""
    key = Ed25519PrivateKey.generate()
    device = Device(COMPANY, DEVICE, USER, (), raw_public(key))
    actor = event()["actor"] | {"identity_source": "enrolled"}
    content = {
        "fingerprint": "hmac-sha256:" + "0" * 64, "length": 1, "preview": None, "evidence_id": None
    }  # fmt: skip
    tool = {"kind": "shell", "name": "Bash", "mcp_server": None}
    action = event(
        event_type="action_decided", checkpoint="pre_tool_call", action_id=new_id("act"),
        tool=tool, content=content, actor=actor,
    )  # fmt: skip

    def send(one):
        batch = {"tenant_id": COMPANY, "device_id": DEVICE, "events": [one]}
        name = f"{COMPANY}/{DEVICE}"
        return devices._open_batch(
            seal(EVENT_BATCH, json.dumps(batch).encode(), [(name, key)]), device
        )

    assert len(send(event(actor=actor)).events) == 1
    # Without the word it needs a verdict, and with it nobody takes it.
    for wrong in (action, action | {"imported": True}, event(actor=actor, imported=True), event()):
        with pytest.raises(HTTPException) as problem:
            send(wrong)
        assert problem.value.status_code == 422


def test_a_sensitivity_label_is_named_once():
    keys, one = ServerKeys((Ed25519PrivateKey.generate(),), b"x" * 32), "1" * 8 + "-1111" * 3
    names = [f"{one}-{digit * 12}" for digit in "ab"]
    policy = {"id": "a.b", "mode": "enforce", "cedar": "permit (principal, action, resource);"}

    def build_with(*ids):
        rules = json.loads((ROOT / "deploy/settings.example.json").read_text(encoding="utf-8"))
        rules["sensitivity_labels"] = [{"label_id": name, "label": "confidential"} for name in ids]
        wanted = PolicySettings.model_validate_json(json.dumps(rules))
        return bundles.build(keys, COMPANY, 1, [policy], wanted)

    assert build_with() and build_with(*names)
    with pytest.raises(ContractError, match="twice"):
        build_with(names[0], names[1], names[0])


# The routes under /internal


class Detectors:
    def __init__(self):
        self.asked, self.busy = [], False

    async def look(self, caller, parts):
        if self.busy:
            raise BusyError
        self.asked.append((caller, [one.text for one in parts]))
        return DetectAnswer(findings=[], effects=[], complete=True)


class Files:
    def __init__(self):
        self.asked = []

    async def compare(self, tenant_id, parts):
        self.asked.append(tenant_id)
        return [], True


class Approvals(asking.Database):
    """The table of test_approvals.py, for a device of a vendor."""

    async def fetchval(self, query, *values):
        if "FROM devices" in query:
            assert "kind = 'vendor'" in query and "revoked_at IS NULL" in query
            return asking.PRIYA if values == (asking.COMPANY, asking.DEVICE) else None
        return await super().fetchval(query, *values)

    async def fetchrow(self, query, *values):
        if query.lstrip().startswith("SELECT approval_id") and "status = 'approved'" in query:
            row = self.rows[values[4]]
            return row if row["status"] == "approved" and self._alive(row) else None
        return await super().fetchrow(query, *values)

    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        before = {name: dict(row) for name, row in self.rows.items()}
        try:
            yield self
        except BaseException:
            self.rows = before
            raise


@pytest.fixture
def api():
    app = FastAPI()
    outside = SimpleNamespace(
        vendor_token=TOKEN,
        sign_in=asking.SignIn(),
        database=Approvals(),
        detectors=Detectors(),
        orders=Detectors(),
        files=Files(),
        dashboard_url="https://pharos.example.com",
        decision_clients=frozenset({"pharos-dashboard"}),
        keys=ServerKeys((asking.SIGNER,), b"x" * 32),
    )
    app.state.services = outside
    app.include_router(internal.router)
    app.include_router(detect.router, prefix="/api/v1")
    app.include_router(approval_routes.router, prefix="/api/v1")
    whole._add_errors(app)
    approvals._known_hours.clear()
    with TestClient(app, raise_server_exceptions=False) as client:
        client.outside = outside
        yield client


def post(api, path, content, token=TOKEN):
    headers = {"Authorization": f"Bearer {token}"} if token else {}
    return api.post(path, json=content, headers=headers)


def looking(**changes):
    part = {"field": "/content/text", "kind": "text", "text": "hunter2"}
    asked = {"schema_version": "1.0", "parts": [part]}
    return {"tenant_id": COMPANY, "caller": DEVICE, "request": asked} | changes


ROUTES = ["/internal/detect", "/internal/detect/orders", "/internal/approvals"]


@pytest.mark.parametrize("path", ROUTES)
def test_only_the_right_token_opens_them(api, path):
    for token in (None, "device", "sam", TOKEN[:-1], TOKEN + "x", "\u00e9" * 40, "x"):
        value = token and token.encode("latin-1", "replace").decode("latin-1")
        headers = {"Authorization": b"Bearer " + value.encode("latin-1")} if value else {}
        assert api.post(path, json=looking(), headers=headers).status_code == 401
    two = [("Authorization", f"Bearer {TOKEN}"), ("Authorization", "Bearer x")]
    assert api.post(path, json=looking(), headers=two).status_code == 401
    api.outside.vendor_token = ""
    for token in (TOKEN, "", None):
        assert post(api, path, looking(), token).status_code == 404
    assert api.outside.detectors.asked == api.outside.orders.asked == []


def test_the_token_opens_nothing_else(api):
    assert post(api, "/api/v1/detect", looking()["request"]).status_code == 401
    assert post(api, "/api/v1/detect/orders", looking()["request"]).status_code == 401
    assert post(api, "/api/v1/approvals", asking.body()).status_code == 401
    # With the real sign-in, too: it is not even the form of a token.
    for check in (SignIn(None, None).person, SignIn(None, None).device):
        with pytest.raises(NotSignedIn):
            asyncio.run(check(TOKEN))


def test_a_short_token_stops_the_start():
    assert Settings(vendor_token="x" * 32).vendor_token
    with pytest.raises(SettingsError) as problem:
        Settings(vendor_token="short" + " one")
    assert "short one" not in str(problem.value)
    assert "x" * 32 not in repr(Settings(vendor_token="x" * 32))


def test_detect_for_somebody_at_a_vendor(api):
    answer = post(api, ROUTES[0], looking())
    assert answer.status_code == 200, answer.text
    assert answer.json() == {"findings": [], "effects": [], "complete": True}
    assert api.outside.detectors.asked == [(DEVICE, ["hunter2"])]
    assert api.outside.files.asked == [COMPANY]
    assert post(api, ROUTES[1], looking()).status_code == 200
    assert api.outside.orders.asked == [(DEVICE, ["hunter2"])]
    api.outside.detectors.busy = True
    assert post(api, ROUTES[0], looking()).status_code == 429
    api.outside.orders = None
    assert post(api, ROUTES[1], looking()).status_code == 503


@pytest.mark.parametrize(
    "wrong",
    [
        {"tenant_id": "x"}, {"caller": COMPANY}, {"request": {}}, {"request": None},
        {"request": {"schema_version": "1.0", "parts": [{"field": "/x", "kind": "x", "text": ""}]}},
    ],
)  # fmt: skip
def test_a_wrong_form(api, wrong):
    answer = post(api, ROUTES[0], looking(**wrong))
    assert answer.status_code == 422 and answer.json() == asking.WRONG
    headers = {"Authorization": f"Bearer {TOKEN}"}
    for content in (b"", b"{", b"[" * 100_000):
        assert api.post(ROUTES[0], content=content, headers=headers).status_code == 422
    assert api.post(ROUTES[0], content=b" " * (3 << 20), headers=headers).status_code == 413


def ask_all(api, *hashes, **changes):
    asked = {
        "tenant_id": asking.COMPANY,
        "device_id": asking.DEVICE,
        "requests": [asking.body(one) for one in hashes],
    }
    return post(api, ROUTES[2], asked | changes)


def approve(api, approval_id):
    headers = {"Authorization": "Bearer sam"}
    path = f"/api/v1/approvals/{approval_id}/decision"
    answer = api.post(path, json={"decision": "approved", "reason": None}, headers=headers)
    assert answer.status_code == 200, answer.text


def test_approvals_are_used_together_or_not_at_all(api):
    first = ask_all(api, "a", "b")
    assert first.status_code == 200, first.text
    first = first.json()["answers"]
    assert [one["status"] for one in first] == ["pending", "pending"]
    names = {"approval_id", "status", "approvers", "url", "expires_at"}
    assert set(first[0]) == names and first[0]["url"].endswith(first[0]["approval_id"])
    approve(api, first[0]["approval_id"])
    second = ask_all(api, "a", "b").json()["answers"]
    assert [one["status"] for one in second] == ["approved", "pending"]
    assert [one["approval_id"] for one in second] == [one["approval_id"] for one in first]
    rows = api.outside.database.rows
    assert rows[first[0]["approval_id"]]["status"] == "approved"  # it was not used
    approve(api, first[1]["approval_id"])
    third = ask_all(api, "a", "b").json()["answers"]
    assert [one["status"] for one in third] == ["used", "used"]
    fourth = ask_all(api, "a", "b").json()["answers"]
    assert [one["status"] for one in fourth] == ["pending", "pending"]
    assert not {one["approval_id"] for one in fourth} & {one["approval_id"] for one in first}


def test_an_approval_that_ends_in_between_takes_the_others_back(api, monkeypatch):
    for one in ask_all(api, "a", "b").json()["answers"]:
        approve(api, one["approval_id"])
    real, count = approvals.ask, 0

    async def slow(connection, *values, **how):
        nonlocal count
        count += 1
        if count == 4:  # the first one is used already
            connection.now += timedelta(hours=9)
        return await real(connection, *values, **how)

    monkeypatch.setattr(approvals, "ask", slow)
    assert ask_all(api, "a", "b").status_code == 409
    assert {one["status"] for one in api.outside.database.rows.values()} == {"approved"}


def test_who_may_ask_for_approvals(api):
    assert ask_all(api, "a", device_id=new_id("dev")).status_code == 422  # one of a computer
    assert ask_all(api, "a", tenant_id=new_id("ten")).status_code in (422, 500)
    assert ask_all(api).status_code == 422
    assert ask_all(api, *(["a"] * 21)).status_code == 422
    assert ask_all(api, "a", "a").status_code == 422  # one yes is for one run
    other = asking.body(requested_by=new_id("usr"))
    assert ask_all(api, "a", requests=[other]).status_code == 422
    assert ask_all(api, "a", requests=[asking.body(status="approved")]).status_code == 422
    assert api.outside.database.rows == {}
    many = [asking.body(one) for one in "0123456789abcdef"]
    assert ask_all(api, requests=many).status_code == 200
    # The limit of a person counts, and nothing of a request over it is kept.
    more = [asking.body("a", action_hash="sha256:" + f"{n + 99:064x}") for n in range(5)]
    assert ask_all(api, requests=more).status_code == 429
    assert len(api.outside.database.rows) == 16


# GET /vendors


class Company:
    def __init__(self, *rows):
        self.rows = rows

    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        assert tenant_id == COMPANY
        yield self

    async def fetch(self, query, *values):
        assert query == vendors._VENDORS and values == (COMPANY,)
        return self.rows


@pytest.fixture
def pages(monkeypatch):
    app = FastAPI()
    known = {"admin": ADMIN, "sam": SECURITY, "priya": ""}

    class Login:
        async def person(self, token):
            if token not in known:
                raise NotSignedIn
            return Person(COMPANY, USER, (), frozenset({known[token]}))

    app.state.services = SimpleNamespace(sign_in=Login(), database=Company(), keys=None)
    app.include_router(vendors.router, prefix="/api/v1")
    whole._add_errors(app)

    async def read(*_):
        tool = SimpleNamespace(server="crm", tool="known")
        return SimpleNamespace(settings=SimpleNamespace(mcp_tools=[tool]))

    monkeypatch.setattr(bundles, "read", read)
    with TestClient(app, raise_server_exceptions=False) as client:
        client.outside = app.state.services
        yield client


def look(pages, person):
    return pages.get("/api/v1/vendors", headers={"Authorization": f"Bearer {person}"})


def test_how_the_connections_are_doing(pages):
    assert look(pages, "nobody").status_code == 401 and look(pages, "priya").status_code == 403
    assert look(pages, "admin").json() == look(pages, "sam").json() == {"vendors": []}
    tools = {"crm": {"known": 9, "b": 2}, "claude:application": {"a": 3}}
    tools["many"] = {f"t{n:02}": 1 for n in range(60)}
    row = {
        "vendor": "claude_enterprise", "last_request_at": NOW, "last_verdict_ms": 12.5,
        "day": datetime.now(UTC).date(), "requests": 5, "denied": 1, "refused": 2,
        "unknown_types": 3, "late": 4, "tools_unknown": json.dumps(tools), "has_history": True,
        "last_run_at": NOW, "problem": None, "events": 7,
    }  # fmt: skip
    pages.outside.database = Company(row)
    (one,) = look(pages, "admin").json()["vendors"]
    unknown = one.pop("tools_unknown")
    assert one == {
        "vendor": "claude_enterprise",
        "last_request_at": "2026-12-28T10:00:00.000Z",
        "last_verdict_ms": 12.5,
        "today": {"requests": 5, "denied": 1, "refused": 2, "unknown_types": 3, "late": 4},
        "history": {"last_run_at": "2026-12-28T10:00:00.000Z", "problem": None, "events": 7},
    }
    assert len(unknown) == 50 and unknown[:2] == [
        {"server": "claude:application", "tool": "a", "count": 3},
        {"server": "crm", "tool": "b", "count": 2},
    ]
    yesterday = datetime.now(UTC).date() - timedelta(days=1)
    pages.outside.database = Company(row | {"day": yesterday, "has_history": False})
    (one,) = look(pages, "sam").json()["vendors"]
    assert set(one["today"].values()) == {0} and one["history"] is None
    only = dict.fromkeys(row) | {
        "vendor": "claude_enterprise", "has_history": True, "problem": "x", "events": 0
    }  # fmt: skip
    pages.outside.database = Company(only)
    (one,) = look(pages, "sam").json()["vendors"]
    assert one["last_request_at"] is None and one["tools_unknown"] == []
    assert set(one["today"].values()) == {0} and one["history"]["problem"] == "x"


def test_somebody_decided_about_the_new_route():
    app = SimpleNamespace(routes=vendors.router.routes)
    (route,) = privacy_routes.routes(app)
    assert "/api/v1" + route[1] in privacy_routes.SHOWS_NOBODY


# Imported events


def step_event(kind, action=None, **changes):
    tool = {"kind": "mcp_tool", "name": "send", "mcp_server": "crm"}
    return event(event_type=kind, action_id=action, tool=action and tool, **changes)


def test_the_story_marks_what_was_read_afterwards():
    done = {"status": "succeeded", "duration_ms": None}
    verdict = {"decision": "deny", "reason_code": "policy", "policy_ids": ["p"], "degraded": False}
    live = step_event(
        "action_decided", "a", verdict=verdict, outcome={"status": "not_run", "duration_ms": None}
    )
    allowed = step_event("action_decided", "b", verdict=verdict | {"decision": "allow"})
    steps = build(
        [
            step_event("prompt_submitted", "p", imported=True), live, allowed,
            step_event("action_decided", "a", imported=True),
            step_event("action_finished", "a", imported=True, outcome=done),
            step_event("action_finished", "b", imported=True, outcome=done),
            step_event("action_decided", "c", imported=True),
        ]
    )  # fmt: skip
    found = [(one["action_id"], one["result"], one["imported"]) for one in steps]
    assert found == [
        ("p", None, True), ("a", "stopped", False), ("b", "unknown", False), ("a", "ran", True),
        ("b", "ran", True), ("c", "unknown", True),
    ]  # fmt: skip
    assert steps[0]["decision"] is None and steps[3]["policy_ids"] == []
    assert exported(step_event("action_decided", "a", imported=True))["imported"] is True


def test_a_call_that_did_not_run_because_of_another_one():
    verdict = {"decision": "allow", "reason_code": "policy", "policy_ids": [], "degraded": False}
    one = step_event(
        "action_decided", "a", verdict=verdict, outcome={"status": "not_run", "duration_ms": None}
    )
    (step,) = build([one])
    assert (step["decision"], step["result"], step["asked"]) == ("allow", "stopped", False)
    assert sequences._result(one) == "stopped"
    assert sequences._result(one | {"outcome": None}) == "ran"


def test_imported_events_open_no_incident_and_are_in_the_list():
    effects = [
        {"type": "read", "target": {"kind": "path", "value": "a", "labels": ["confidential"]},
         "certainty": "exact"},
        {"type": "write", "target": {"kind": "path", "value": "a.zip", "labels": []},
         "certainty": "exact"},
        {"type": "send_external", "target": {"kind": "domain", "value": "x.test", "labels": []},
         "certainty": "exact"},
    ]  # fmt: skip
    session = event()["session"]
    done = {"status": "succeeded", "duration_ms": None}
    events = [
        step_event("action_finished", new_id("act"), session=session, effects=effects,
                   labels=["confidential"], outcome=done, device_sequence=n)
        for n in range(1, 4)
    ]  # fmt: skip
    rules = sequences.read_rules()
    assert sequences.check_events(rules, events)  # live ones do
    past = [one | {"imported": True} for one in events]
    assert sequences.check_events(rules, past) == []
    ((session_id, _, user_id, *_, stopped, labels),) = summaries(past)
    assert (session_id, user_id) == (session["id"], USER)
    assert not stopped and labels == ["confidential"]


def test_nothing_is_missing_between_imported_events():
    rows = [(1, "a"), (2, "b"), (5, "c"), (IMPORTED_FROM + 7, "d"), (IMPORTED_FROM + 900, "e")]

    class Fake(History):
        def __init__(self):
            self.asked = []

        async def find(self, tenant_id, query, **values):
            if query == history._SIZES:
                place = (values["device_id"], values["number"], values["event_id"])
                return [
                    {"device_id": DEVICE, "device_sequence": n, "event_id": name, "size": 1}
                    for n, name in rows if (DEVICE, n, name) > place
                ][: values["most"]]  # fmt: skip
            if query == history._NUMBERS:
                self.asked.append((values["first"], values["last"]))
                return [{"found": sum(values["first"] <= n <= values["last"] for n, _ in rows)}]
            return [{"body": json.dumps(event()), "preview": ""}]

    async def missing(after=None, most=5000):
        fake = Fake()
        found = await fake.session(COMPANY, "ses", USER, after, most)
        return found.missing, fake.asked

    assert asyncio.run(missing()) == (2, [(1, 5)])
    assert asyncio.run(missing(Place(DEVICE, 2, "b"))) == (2, [(2, 5)])
    assert asyncio.run(missing(Place(DEVICE, 5, "c"))) == (0, [])


def test_the_questions_to_the_history_know_imported_events():
    """The live tests ask ClickHouse. This only keeps the words from getting lost."""
    word = "JSONExtractBool(body, 'imported')"
    assert word in datamap._PLACES and word in history._ENDS
    assert word in policytests._KEYS and word in policytests._EVENTS


# The migration


def test_what_the_listener_may_do():
    """Its rights are the ones of the contract and no more (T-116)."""
    text = re.sub(r"--.*", "", MIGRATION.read_text(encoding="utf-8"))
    given = sorted(
        " ".join(one.split())
        for one in re.findall(r"GRANT ([^;]*?) TO [^;]*pharos_vendor", text, re.S)
    )
    assert given == [
        "EXECUTE ON FUNCTION vendor_person",
        "INSERT (tenant_id, event) ON vendor_events",
        "SELECT (tenant_id, kind, session_id, user_id, agent, lifted_at) ON stops",
        "SELECT ON bundles",
        "SELECT, INSERT ON vendor_requests",
        "SELECT, INSERT, UPDATE ON vendor_sessions, vendor_connections",
        "SELECT, UPDATE (sequence) ON vendor_people",
    ]
    tables = set(re.findall(r"CREATE TABLE (\w+)", text))
    ruled = set(re.findall(r"'(vendor_\w+)'", text.split("FOREACH")[1].split("LOOP")[0]))
    assert tables == ruled and len(tables) == 6
    later = (MIGRATION.parent / "0014_vendor_steps.sql").read_text(encoding="utf-8")
    assert "TO pharos_vendor;" not in later  # no table of it is open in another way
    text += re.sub(r"--.*", "", later)
    for function in re.findall(r"CREATE FUNCTION .*?\$\$.*?\$\$;", text, re.S):
        assert "SECURITY DEFINER SET search_path = pg_catalog, pg_temp" in function
        name = re.match(r"CREATE FUNCTION (\w+)", function)[1]
        assert f"REVOKE ALL ON FUNCTION {name} FROM PUBLIC" in text
