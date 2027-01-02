"""The records of a vendor, with the pretend Compliance API of testbed/. The database and
pharos-decision are made up here. The live tests have the real ones."""

import asyncio
import contextlib
import importlib.util
import json
import logging
import sys
from datetime import UTC, datetime, timedelta
from hashlib import sha256
from pathlib import Path

import httpx
import pytest

from pharos_server import compliance
from pharos_server.bundles import DecisionError, Engine, RefusedError
from pharos_server.chat.config import ChatConfigError
from pharos_server.compliance import Records, RecordsError, RecordsRefusedError, TooLargeError
from pharos_server.history import IMPORTED_FROM
from pharos_server.ids import new_id
from pharos_server.settings import Settings, SettingsError
from pharos_server.workers import sequences, vendor_history
from pharos_server.workers.vendor_history import Source, Worker
from pharos_server.workers.vendor_records import read_companies

ROOT = Path(__file__).parents[2]


def _simulator():
    """Load one file of the testbed. The rest of it needs packages that are not here."""
    folder = ROOT / "testbed/src/pharos_testbed"
    spec = importlib.util.spec_from_file_location(
        "pharos_testbed", folder / "__init__.py", submodule_search_locations=[str(folder)]
    )
    sys.modules.setdefault("pharos_testbed", importlib.util.module_from_spec(spec))
    return importlib.import_module("pharos_testbed.vendor_cloud")


sim = _simulator()
COMPANY = new_id("ten")
KEY = "sk-" + "x" * 30
PRIYA = sim.Somebody("user_1", "priya@example.com")
WORDS = "a private sentence"


def ago(**how):
    return datetime.now(UTC) - timedelta(**how)


class Database:
    """Knows only the queries of the worker."""

    def __init__(self):
        self.people, self.row, self.incidents, self.history = {}, None, {}, []
        self.gone = {}
        self.erased, self.days, self.busy, self.given_back = {}, 400, False, 0

    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        assert tenant_id == COMPANY
        yield self

    async def take_turn(self, name, tenant_id):
        return None if self.busy else self

    async def end_turn(self, connection, tenant_id):
        self.given_back += 1

    async def fetch(self, query, *values):
        if "FROM retention" in query:
            return [{"kind": "events", "days": self.days, "ran_at": None, "deleted": None}]
        assert query == sequences._OF_DEVICE and values[2] == []
        return [one for one in self.incidents.values() if one[8] != "closed"]

    async def fetchrow(self, query, *values):
        assert query == vendor_history.PERSON
        assert len(values) == 6
        account, email = values[2:4]
        known = self.people.setdefault(account, {"user_id": values[4], "device_id": values[5]})
        known["email"] = email or known.get("email")
        return {"user_id": known["user_id"], "device_id": known["device_id"], "groups": ["finance"]}

    async def fetchval(self, query, *values):
        if "FROM vendor_person" in query:
            return (await self.fetchrow(vendor_history.PERSON, *values))["device_id"]
        if query == vendor_history._GONE:
            return self.gone.get(values[2])
        if "FROM erasures" in query:
            return self.erased.get(values[1])
        if "SELECT 1 FROM incidents" in query:
            return values[1] in self.incidents or None
        assert "SELECT cursors" in query
        return self.row and json.dumps(self.row["cursors"])

    async def execute(self, query, *values):
        if query == vendor_history._SAVE:
            events = (self.row or {}).get("events", 0) + values[3]
            self.row = {**(self.row or {}), "cursors": json.loads(values[2]), "events": events}
        elif query == vendor_history._RAN:
            self.row = {**(self.row or {"cursors": {}, "events": 0}), "problem": values[2]}
        elif "INSERT INTO incidents" in query:
            _, name, user_id, device_id, rules, severity, sessions, events, first, last = values
            self.incidents[name] = [
                name, user_id, rules, severity, sessions, events, first, last, "new", device_id
            ]  # fmt: skip
        elif "UPDATE incidents" in query:
            self.incidents[values[1]][2:8] = values[2:8]
        elif "INSERT INTO incident_history" in query:
            self.history.append(values[2:5:2])
        else:
            assert "pg_advisory_xact_lock" in query or "INSERT INTO incident_news" in query, query


class Queue:
    def __init__(self):
        self.batches, self.away = [], False

    async def put(self, batch):
        if self.away:
            raise vendor_history.QueueError("away")
        self.batches.append(batch)

    @property
    def events(self):
        return [one for batch in self.batches for one in batch.events]


class Decision:
    """Makes one event of each message, as pharos-decision would."""

    def __init__(self):
        self.asked, self.refuses, self.broken = [], None, {}

    async def read_history(self, vendor, body):
        assert vendor == "claude-enterprise"
        assert len(body) < 16 << 20
        asked = json.loads(body)
        self.asked.append(asked)
        assert set(asked) == {"tenant_id", "session", "person", "messages"}
        assert 1 <= len(asked["messages"]) <= 1000
        if self.refuses and any(self.refuses in json.dumps(one) for one in asked["messages"]):
            raise RefusedError("pharos-decision answered 422")
        return [self._event(asked, one) | self.broken for one in asked["messages"]], 0

    def _event(self, asked, message):
        at = datetime.fromisoformat(message["created_at"])
        return {
            "schema_version": "1.2",
            # It follows from the ID of the message.
            "event_id": "evt_0" + sha256(message["id"].encode()).hexdigest()[:25].upper(),
            "event_type": "output_sent",
            "occurred_at": at.strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z",
            "received_at": None,
            "tenant_id": asked["tenant_id"],
            "session": {
                "id": "ses_0" + "1" * 25,
                "vendor_session_id": asked["session"]["id"],
                "parent_session_id": None,
                "sub_agent_id": None,
            },
            "actor": {
                "user_id": asked["person"]["user_id"],
                "device_id": asked["person"]["device_id"],
                "groups": asked["person"]["groups"],
                "identity_source": "vendor",
            },
            "agent": {
                "vendor": "anthropic",
                "product": "claude_ai",
                "version": None,
                "connector": "claude_enterprise",
            },
            "checkpoint": "output",
            **dict.fromkeys(("action_id", "tool", "content", "verdict", "enforcement")),
            **dict.fromkeys(("outcome", "details")),
            "effects": [], "findings": [], "labels": [], "labels_added": [],
            "imported": True,
        }  # fmt: skip


class World:
    """One company, its vendor and a worker."""

    def __init__(self, **source):
        self.vendor, self.database = sim.Records(KEY), Database()
        self.queue, self.decision = Queue(), Decision()
        wanted = {"key": KEY, "days": 30, "chats": True} | dict.fromkeys(
            ("local_sessions", "remote_sessions"), True
        )
        self.source = Source(**wanted | source)
        self.slept, self.time = [], 0.0

    async def _sleep(self, seconds):
        self.slept.append(seconds)
        self.time += seconds

    def records(self, key=KEY, answer=None):
        async def reply(request):
            headers = dict(request.headers)
            assert KEY not in str(request.url)
            assert str(request.url).startswith("https://api.anthropic.com/v1/compliance/")
            status, more, body = self.vendor.answer(request.url.raw_path.decode(), headers)
            return httpx.Response(status, headers=more, content=body)

        return Records(
            key, "", httpx.MockTransport(answer or reply), self._sleep, lambda: self.time
        )

    def run(self):
        async def once():
            shared = (self.database, self.queue, self.decision)
            worker = Worker(
                *shared, {COMPANY: self.source}, lambda source: self.records(source.key)
            )
            try:
                return await worker.once(COMPANY)
            finally:
                await worker.close()

        return asyncio.run(once())

    @property
    def problem(self):
        return self.database.row["problem"]


def chat(at=None, count=3, start=0):
    at = at or ago(hours=5)
    roles = ("user", "assistant")
    return [
        sim.message(roles[n % 2], at + timedelta(minutes=n), sim.text(f"{WORDS} {n}"))
        for n in range(start, start + count)
    ]


# The whole way


def test_every_kind_of_conversation_becomes_events(caplog):
    caplog.set_level(logging.DEBUG)
    world = World()
    world.vendor.add_chat(PRIYA, *chat())
    world.vendor.add_session("local", sim.Somebody("user_2"), *chat())
    world.vendor.add_session("remote", None, *chat())
    assert world.run() == vendor_history._EVERY
    assert world.problem is None and world.database.row["events"] == 9
    assert set(world.database.people) == {"user_1", "user_2", ""}  # nobody is named
    assert [one["session"]["surface"] for one in world.decision.asked] == [
        "claude-ai", "claude_code", "cowork_remote",
    ]  # fmt: skip
    for one in world.queue.events:
        assert one["imported"] is True and one["received_at"] and one["verdict"] is None
        assert one["device_sequence"] >= IMPORTED_FROM
    assert world.database.given_back == 1
    # Neither the key nor a word of a conversation is anywhere.
    kept = json.dumps(world.database.row) + caplog.text
    assert KEY not in kept and WORDS not in kept and "example.com" not in kept


def test_reading_twice_gives_the_same_events():
    world = World()
    same = ago(hours=1)  # all messages of one call have one time
    world.vendor.add_chat(PRIYA, *[sim.message("user", same, sim.text(str(n))) for n in range(5)])
    world.vendor.add_session("local", PRIYA, *chat(ago(minutes=50)))
    world.run()
    first = {one["event_id"]: one["device_sequence"] for one in world.queue.events}
    assert len(first) == len(set(first.values())) == 8
    before = world.database.row["events"]
    world.queue.batches.clear()
    world.run()  # the last two hours again
    second = {one["event_id"]: one["device_sequence"] for one in world.queue.events}
    assert second and second.items() <= first.items()
    assert world.database.row["events"] == before == 8  # nothing counts twice


def test_only_what_is_new_is_read_again():
    world = World()
    name = world.vendor.add_chat(PRIYA, *chat(ago(days=3)))
    old = world.vendor.add_chat(PRIYA, *chat(ago(days=40)))
    world.run()
    assert len(world.queue.events) == 3  # the other one is older than the file allows
    asked = [path for path, _ in world.vendor.asked]
    assert not any(old in one for one in asked)
    world.database.row["cursors"]["chats"]["done"] = sim.stamp(ago(minutes=20))
    world.vendor.messages[name] += [sim.message("user", ago(minutes=1), sim.text("new"))]
    world.vendor.chats[0]["updated_at"] = sim.stamp(ago(minutes=1))
    world.queue.batches.clear()
    world.run()
    assert len(world.queue.events) == 1 and world.database.row["events"] == 4


def test_the_company_keeps_less_than_the_file_says():
    world = World(days=90)
    world.database.days = 30
    world.vendor.add_chat(PRIYA, *chat(ago(days=40)), *chat(ago(days=1)))
    world.run()
    assert len(world.queue.events) == 3


def test_what_was_deleted_does_not_come_back():
    world = World()
    world.vendor.add_chat(PRIYA, *chat(ago(hours=9)), *chat(ago(hours=1)))
    person = {"user_id": new_id("usr"), "device_id": new_id("dev")}
    world.database.people["user_1"] = person
    world.database.erased[person["user_id"]] = ago(hours=5)
    world.run()
    assert len(world.queue.events) == 3


def test_somebody_who_was_forgotten_does_not_come_back():
    world = World(local_sessions=False, remote_sessions=False)
    world.vendor.add_chat(PRIYA, *chat(ago(hours=9)), updated_at=sim.stamp(ago(hours=8)))
    world.database.gone["user_1"] = ago(hours=5)
    world.run()
    assert world.queue.events == [] and "user_1" not in world.database.people
    # Who uses the vendor again is somebody new, and only what is new counts.
    world.vendor.add_chat(PRIYA, *chat(ago(hours=9)), *chat(ago(hours=1)))
    world.run()
    assert len(world.queue.events) == 3


def test_a_deleted_chat_and_one_that_is_gone():
    world = World()
    world.vendor.add_chat(PRIYA, *chat(), deleted_at=sim.stamp(ago(hours=1)))
    gone = world.vendor.add_session("remote", PRIYA, *chat())
    world.vendor.add_chat(PRIYA)  # empty
    listed = dict(world.vendor.sessions["remote"][0])
    world.vendor.sessions["remote"][0]["id"] = "cse_other"
    world.vendor.messages["cse_other"] = []
    listed["id"] = gone
    world.vendor.sessions["remote"].append(listed | {"id": "../../users"})
    assert world.run() == vendor_history._EVERY
    assert world.queue.events == [] and world.problem is None
    assert not any("users" in path for path, _ in world.vendor.asked)


def test_what_is_only_a_note_of_the_vendor_is_left_out():
    world = World()
    notes = [
        sim.message("user", ago(hours=1), provenance={"type": kind, "reason": "x"})
        for kind in ("content_unavailable", "synthetic_marker")
    ]
    asserted = sim.message(
        "assistant", ago(hours=1), sim.text("x"), provenance={"type": "client_asserted"}
    )
    world.vendor.add_session("local", PRIYA, *notes, asserted)
    file = {"id": "claude_file_1", "filename": "a.pdf", "md5": "x"}
    world.vendor.add_chat(PRIYA, sim.message("user", ago(hours=1), sim.text("x"), files=[file]))
    world.run()
    assert len(world.queue.events) == 2
    (sent,) = world.decision.asked[0]["messages"]
    assert sent["files"] == [{"filename": "a.pdf"}]
    assert set(sent) == {"id", "role", "created_at", "content", "files"}


# Pages, breaks and size


def test_a_run_that_breaks_off_goes_on():
    world = World(local_sessions=False, remote_sessions=False)
    world.vendor.most = 2
    for n in range(7):
        world.vendor.add_chat(PRIYA, *chat(ago(days=2, minutes=n), 1))
    answers = world.vendor.answer
    count = 0

    def breaks(target, headers):
        nonlocal count
        count += 1
        return (503, {}, b"") if count > 8 else answers(target, headers)

    world.vendor.answer = breaks
    assert world.run() == vendor_history._SOON
    assert "chats: The vendor answered 503." in world.problem
    known = len(world.queue.events)
    assert 0 < known < 7 and world.database.row["cursors"]["chats"]["after"]
    world.vendor.answer = answers
    assert world.run() == vendor_history._EVERY
    assert world.problem is None
    assert len({one["event_id"] for one in world.queue.events}) == 7
    assert len(world.queue.events) <= 8 and world.database.row["events"] == 7


@pytest.mark.parametrize("kind", ["local", "remote"])
def test_the_list_of_sessions_goes_on_at_its_page(kind):
    world = World(chats=False)
    world.vendor.most = 1
    for n in range(4):
        world.vendor.add_session(kind, PRIYA, *chat(ago(days=2, minutes=n), 1))
    world.queue.away = False
    puts = world.queue.put

    async def once_only(batch):
        if len(world.queue.batches) == 2:
            raise vendor_history.QueueError("NATS did not store the batch")
        await puts(batch)

    world.queue.put = once_only
    world.run()
    assert f"{kind} sessions: NATS" in world.problem
    assert world.database.row["cursors"][kind]["page"]
    world.queue.put = puts
    world.run()
    assert len({one["event_id"] for one in world.queue.events}) == 4
    assert set(world.database.row["cursors"][kind]) == {"done"}


def test_a_place_that_the_vendor_forgot():
    world = World()
    world.vendor.add_chat(PRIYA, *chat())
    world.vendor.add_session("local", PRIYA, *chat())
    cursors = {
        "chats": {"after": "no such place"},
        "local": {
            "page": "no such page",
            "run": sim.stamp(ago(hours=1)),
            "since": sim.stamp(ago(days=3)),
        },
    }
    world.database.row = {"cursors": cursors, "events": 0}
    assert world.run() == vendor_history._EVERY
    assert len(world.queue.events) == 6


def test_a_very_long_session_goes_in_parts():
    world = World(chats=False, remote_sessions=False)
    at = ago(hours=20)
    use = sim.used("search", {"q": "x"})
    talk = [
        sim.message("assistant", at + timedelta(seconds=n), use)
        if n == 999
        else sim.message("user", at + timedelta(seconds=n), sim.text("x"))
        for n in range(2500)
    ]
    world.vendor.add_session("local", PRIYA, *talk)
    world.run()
    parts = [len(one["messages"]) for one in world.decision.asked]
    assert parts == [999, 1000, 501]  # the call goes with its answer
    assert all(len(one.events) <= 500 for one in world.queue.batches)
    numbers = [one["device_sequence"] for one in world.queue.events]
    assert len(numbers) == 2500 and numbers == sorted(numbers)


def test_large_messages(monkeypatch):
    monkeypatch.setattr(vendor_history, "_MOST_BYTES", 3000)
    world = World(local_sessions=False, remote_sessions=False)
    sizes = (1000, 1500, 100, 4000, 10)
    talk = [
        sim.message("user", ago(minutes=9 - n), sim.text("x" * size))
        for n, size in enumerate(sizes)
    ]
    world.vendor.add_chat(PRIYA, *talk)
    assert world.run() == vendor_history._EVERY
    assert len(world.queue.events) == 4
    assert world.problem == "1 conversations could not be read completely"


def test_one_message_that_nobody_can_read_is_left_out_alone():
    world = World(local_sessions=False, remote_sessions=False)
    talk = [*chat(count=9), sim.message("user", ago(hours=1), sim.text("half \ud800"))]
    world.vendor.add_chat(PRIYA, *talk)
    world.decision.refuses = f"{WORDS} 4"
    world.run()
    assert len(world.queue.events) == 9
    assert "1 conversations" in world.problem


@pytest.mark.parametrize("kind", ["chat", "local", "remote"])
def test_long_inputs_and_answers_of_tools_come_whole(kind):
    use = sim.used("write_file", {"content": "é" * 20_000 + "the end"})
    talk = [
        sim.message("assistant", ago(minutes=9), use),
        sim.message("user", ago(minutes=8), sim.returned(use, "é" * 20_000 + "the end")),
    ]
    world = World()
    if kind == "chat":
        name = world.vendor.add_chat(PRIYA, *talk)
    else:
        name = world.vendor.add_session(kind, PRIYA, *talk)

    async def go():
        records = world.records()
        try:
            if kind == "chat":
                return [one async for one in records.chat_messages(name)]
            return [one async for one in records.session_messages(kind, name)]
        finally:
            await records.close()

    call, answer = (one["content"][0] for one in asyncio.run(go()))
    assert json.loads(call["input"])["content"].endswith("the end") and not call["truncated"]
    assert answer["content"][0]["text"].endswith("the end") and not answer["truncated"]


def test_an_answer_that_is_too_large_is_asked_for_in_smaller_parts(monkeypatch):
    world = World(local_sessions=False, remote_sessions=False)
    world.vendor.add_chat(PRIYA, *chat(count=60))
    monkeypatch.setattr(compliance, "_MOST", 8000)
    world.run()
    assert len(world.queue.events) == 60 and world.problem is None
    monkeypatch.setattr(compliance, "_MOST", 500)
    world = World(local_sessions=False, remote_sessions=False)
    name = world.vendor.add_chat(PRIYA, sim.message("user", ago(hours=1), sim.text("x" * 900)))

    async def go():
        records = world.records()
        try:
            with pytest.raises(TooLargeError):
                [one async for one in records.chat_messages(name)]
        finally:
            await records.close()

    asyncio.run(go())


@pytest.mark.parametrize(
    "broken",
    [
        {"imported": None}, {"tenant_id": new_id("ten")}, {"occurred_at": "soon"},
        {"occurred_at": "1990-01-01T00:00:00.000Z"}, {"event_type": "other"},
    ],
)  # fmt: skip
def test_an_answer_of_pharos_decision_that_is_not_right(broken):
    world = World()
    world.vendor.add_chat(PRIYA, *chat())
    if broken == {"imported": None}:
        ask = world.decision._event
        world.decision._event = lambda *of: {k: v for k, v in ask(*of).items() if k != "imported"}
    else:
        world.decision.broken = broken
    world.run()
    assert world.queue.events == [] and "answered something else" in world.problem


# The client


def ask(world, *problems):
    world.vendor.problems = list(problems)

    async def go():
        records = world.records()
        try:
            return await records.get("/activities", {})
        finally:
            await records.close()

    return asyncio.run(go())


def test_it_waits_as_the_vendor_wants():
    world = World()
    assert (
        ask(world, sim.Wrong(429, retry_after="25"), sim.Wrong(429), sim.Wrong(529))["data"] == []
    )
    assert world.slept == [25, 2, 4]
    world.slept.clear()
    ask(
        world, sim.Wrong(500), sim.Wrong(503, retry_after="soon"), sim.Wrong(429, retry_after="1e9")
    )
    assert world.slept == [1, 2, 900]


def test_it_gives_up():
    world = World()
    with pytest.raises(RecordsError, match="503"):
        ask(world, *[sim.Wrong(503)] * 20)
    assert len(world.vendor.asked) == 7 and world.slept == [1, 2, 4, 8, 16, 32]
    for problem in (
        *(sim.Wrong(status) for status in (400, 401, 403, 404, 302)),
        sim.Wrong(500, x_should_retry="false"),
        sim.Wrong(503, x_should_retry="false"),
    ):
        world = World()
        with pytest.raises(RecordsRefusedError):
            ask(world, problem)
        assert len(world.vendor.asked) == 1 and world.slept == []


def test_not_more_than_300_in_a_minute():
    world = World()

    async def go():
        records = world.records()
        for _ in range(301):
            await records.get("/activities", {})
        await records.close()

    asyncio.run(go())
    assert world.time >= 59.9


@pytest.mark.parametrize("body", [b"", b"[]", b"{", b'{"data": 1}', b'{"data": ["x"]}', b"nothing"])
def test_an_answer_that_nobody_knows(body):
    world = World(local_sessions=False, remote_sessions=False)
    worker = Worker(
        world.database, world.queue, world.decision, {COMPANY: world.source},
        lambda one: world.records(one.key, lambda _: httpx.Response(200, content=body)),
    )  # fmt: skip
    assert asyncio.run(worker.once(COMPANY)) == vendor_history._SOON
    assert "The vendor answered something else." in world.problem


def test_pages_without_an_end():
    world = World(chats=False, remote_sessions=False)
    page = {"data": [], "next_page": "x", "has_more": True, "first_id": "x", "last_id": "x"}
    worker = Worker(
        world.database, world.queue, world.decision, {COMPANY: world.source},
        lambda one: world.records(one.key, lambda _: httpx.Response(200, json=page)),
    )  # fmt: skip
    asyncio.run(worker.once(COMPANY))
    assert world.problem.count("does not say where the next page is") == 2


def test_a_key_without_a_right_and_the_turn_of_another_worker():
    world = World(chats=False)
    world.vendor.problems = [sim.Wrong(403)]
    world.vendor.add_session("local", PRIYA, *chat())
    assert world.run() == vendor_history._SOON
    assert world.problem == "the hook: The vendor answered 403."
    assert len(world.queue.events) == 3  # the other part goes on
    world.database.busy, world.vendor.asked = True, []
    assert world.run() == vendor_history._SOON and world.vendor.asked == []


# What the vendor says about the hook

OPEN = "inference_hooks_request_failed_open"
TRIPPED = "inference_hooks_circuit_breaker_tripped"


def lines(world):
    return [text for kind, text in world.database.history if kind == "grew"]


def test_unchecked_requests_open_one_incident_that_counts():
    world = World()
    world.vendor.most = 2
    for n in range(5):
        world.vendor.add_activity(OPEN, ago(hours=9 - n))
    world.vendor.add_activity("inference_hooks_request_denied", ago(hours=1), event="prompt")
    world.vendor.add_activity(OPEN, ago(days=60))  # older than the file allows
    world.run()
    ((name, user, rules, severity, sessions, events, first, last, _, device),) = (
        world.database.incidents.values()
    )
    assert (user, rules, severity) == (None, ["gap.vendor_unchecked@1"], "high")
    assert device == world.database.people[""]["device_id"] and sessions == events == []
    assert (last - first) == timedelta(hours=4) or abs(last - first - timedelta(hours=4)) < (
        timedelta(seconds=1)
    )
    assert lines(world) == [
        "Requests that went through without an answer of Pharos: 5 more, 5 in all"
    ]
    world.run()
    assert len(lines(world)) == 1  # nothing counts twice
    for n in range(3):
        world.vendor.add_activity(OPEN, ago(minutes=9 - n))
    world.vendor.activities.append(dict(world.vendor.activities[-1]))  # one comes twice
    world.run()
    assert len(world.database.incidents) == 1 and len(lines(world)) == 1  # once an hour
    world.database.row["cursors"]["activities"]["told"] = sim.stamp(ago(hours=2))
    world.run()
    assert lines(world)[1].endswith("3 more, 8 in all")
    # A closed one does not come back. There is a new one, which counts from the beginning.
    world.database.incidents[name][8] = "closed"
    world.vendor.add_activity(OPEN, ago(minutes=4))
    world.run()
    assert len(world.database.incidents) == 2 and lines(world)[2].endswith("1 more, 1 in all")


@pytest.mark.parametrize(
    ("mode", "words"), [("fail_open", "lets all"), ("fail_closed", "refuses all"), (None, "lets")]
)
def test_a_stopped_hook_opens_the_incident(mode, words):
    world = World()
    world.vendor.add_activity(
        TRIPPED, ago(minutes=9), fail_mode=mode, trigger_reason="webhook_error"
    )
    world.run()
    assert len(world.database.incidents) == 1
    assert len(lines(world)) == 1 and words in lines(world)[0]


def test_the_activities_of_the_last_minutes_wait():
    """An older one can still arrive there, and the place would be behind it."""
    world = World()
    world.vendor.add_activity(OPEN, ago(minutes=10))
    world.run()
    world.vendor.add_activity(OPEN, ago(seconds=20))
    world.run()
    assert world.database.row["cursors"]["activities"]["total"] == 1
    for one in world.vendor.activities[1:]:
        one["created_at"] = sim.stamp(ago(minutes=5))
    world.run()
    assert world.database.row["cursors"]["activities"]["total"] == 2


def test_an_activity_that_the_vendor_forgot():
    world = World()
    world.vendor.add_activity(OPEN, ago(minutes=30))
    world.run()
    world.database.row["cursors"]["activities"]["before"] = "activity_gone"
    world.vendor.add_activity(OPEN, ago(minutes=20))
    assert world.run() == vendor_history._EVERY and world.problem is None
    assert world.database.row["cursors"]["activities"]["total"] == 2


def test_a_run_that_breaks_off_forgets_no_activity():
    world = World()
    world.vendor.most = 1
    world.vendor.add_chat(PRIYA, *chat())
    for n in range(3):
        world.vendor.add_activity(OPEN, ago(hours=n + 1))
    answer, count = world.vendor.answer, 0

    def breaks(target, headers):
        nonlocal count
        count += "/activities" in target
        return (400, {}, b"") if "/activities" in target and count == 2 else answer(target, headers)

    world.vendor.answer = breaks
    world.run()
    assert (
        world.database.incidents == {}
        and "before" not in world.database.row["cursors"]["activities"]
    )
    world.run()
    assert world.database.row["cursors"]["activities"]["total"] == 3


# The file and the settings


def test_the_file(tmp_path):
    path = tmp_path / "history.json"
    part = {
        "key": KEY,
        "days": 30,
        "chats": True,
        "local_sessions": False,
        "remote_sessions": False,
    }

    def read(**changes):
        path.write_text(json.dumps({COMPANY: {"claude_enterprise": part | changes}}))
        return {name: one.claude_enterprise for name, one in read_companies(path).items()}

    assert read()[COMPANY].days == 30 and KEY not in repr(read())
    for wrong in (
        {"key": ""},
        {"key": "a b" * 9},
        {"days": 0},
        {"days": 91},
        {"chats": 1},
        {"x": KEY},
    ):
        with pytest.raises(ChatConfigError) as problem:
            read(**wrong)
        assert KEY not in str(problem.value)
    example = json.loads((ROOT / "deploy/history.example.json").read_text())
    ((company, found),) = example.items()
    assert found["claude_enterprise"]["key"] == "" and company.startswith("ten_")
    assert set(found["claude_enterprise"]) == set(part)


def test_only_a_test_can_use_another_address():
    assert Settings(history_url="http://127.0.0.1:4000").history_url
    for wrong in ("https://api.example.com", "http://api.example.com", "https://127.0.0.1",
                  "http://127.0.0.1/x", "http://127.0.0.1@example.com"):  # fmt: skip
        with pytest.raises(SettingsError) as problem:
            Settings(history_url=wrong)
        assert wrong not in str(problem.value)


def test_what_pharos_decision_answers():
    def engine(status, content):
        return Engine(
            "http://127.0.0.1:1",
            "t",
            httpx.MockTransport(lambda _: httpx.Response(status, json=content)),
        )

    async def read(status, content):
        one = engine(status, content)
        try:
            return await one.read_history("claude-enterprise", b"{}")
        finally:
            await one.close()

    assert asyncio.run(read(200, {"events": [{}]})) == ([{}], 0)
    assert asyncio.run(read(200, {"events": [], "unchecked": 2})) == ([], 2)
    for status in (400, 413, 422):
        with pytest.raises(RefusedError):
            asyncio.run(read(status, {}))
    for status, content in ((200, {}), (200, []), (200, {"events": [1]}), (500, {}), (401, {})):
        with pytest.raises(DecisionError) as problem:
            asyncio.run(read(status, content))
        assert not isinstance(problem.value, RefusedError)
