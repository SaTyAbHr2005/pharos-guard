"""The log files of a vendor that Pharos can only watch, with the pretend one of testbed/. The
database and pharos-decision are made up here. The live test has the real ones."""

import asyncio
import importlib
import json
import logging
from datetime import UTC, datetime, timedelta

import httpx
import pytest
from test_vendor_history import COMPANY, KEY, PRIYA, ROOT, Database, Queue, sim

from pharos_server.bundles import DecisionError, RefusedError
from pharos_server.chat.config import ChatConfigError
from pharos_server.compliance import LogFiles, RecordsError
from pharos_server.history import IMPORTED_FROM
from pharos_server.workers import vendor_logs
from pharos_server.workers.vendor_logs import Source, Worker
from pharos_server.workers.vendor_records import read_companies

logs = importlib.import_module("pharos_testbed.log_cloud")
WORDS = "a private sentence"
START = datetime.now(UTC).replace(microsecond=123456)
SAM = sim.Somebody("user-sam", "sam@example.com")


class Decision:
    """Makes one event of each block, as pharos-decision would."""

    def __init__(self):
        self.asked, self.away, self.refuses, self.unchecked = [], False, None, 0

    async def read_history(self, vendor, body):
        assert vendor == "chatgpt-logs"
        asked = json.loads(body)
        if self.away:
            raise DecisionError("pharos-decision answered 503")
        if self.refuses and self.refuses in body.decode():
            raise RefusedError("pharos-decision answered 422")
        assert len(asked["messages"]) <= 100
        self.asked.append(asked)
        return [self._event(asked, one) for one in asked["messages"]], self.unchecked

    def _event(self, asked, message):
        name = sim.hashlib.sha256(message["id"].encode()).hexdigest()[:25].upper()
        at = datetime.fromisoformat(message["created_at"])
        return {
            "schema_version": "1.2",
            "event_id": "evt_0" + name,
            "event_type": "output_sent",
            "occurred_at": at.strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z",
            "tenant_id": asked["tenant_id"],
            "session": {"id": "ses_0" + "1" * 25, "vendor_session_id": asked["session"]["id"],
                        "parent_session_id": None, "sub_agent_id": None},
            "actor": {"user_id": asked["person"]["user_id"],
                      "device_id": asked["person"]["device_id"],
                      "groups": [], "identity_source": "vendor"},
            "agent": {"vendor": "openai", "product": asked["session"]["surface"],
                      "version": None, "connector": "chatgpt_logs"},
            "checkpoint": "output",
            **dict.fromkeys(("action_id", "tool", "content", "verdict", "enforcement")),
            **dict.fromkeys(("outcome", "details")),
            "effects": [], "findings": [], "labels": [], "labels_added": [], "imported": True,
        }  # fmt: skip


class World:
    """One company, its pretend ChatGPT, and a worker that looks at the time of this world."""

    def __init__(self, monkeypatch, **source):
        self.cloud, self.database = logs.LogCloud(KEY), Database()
        self.queue, self.decision = Queue(), Decision()
        self.now, self.time, self.other = START, 0.0, None
        self.cloud.now = lambda: self.now
        wanted = {"key": KEY, "workspace": logs.WORKSPACE, "days": 30}
        wanted |= {"chats": True, "apps": True, "codex": True}
        self.source = Source(**wanted | source)
        world = self

        class Clock(datetime):
            @classmethod
            def now(cls, tz=None):
                return world.now.astimezone(tz)

        monkeypatch.setattr(vendor_logs.vendor_history, "datetime", Clock)

    async def _sleep(self, seconds):
        self.time += seconds

    async def _reply(self, request):
        address = str(request.url)
        assert KEY not in address
        if not address.startswith("https://api.chatgpt.com/v1/compliance/"):
            assert address.startswith("https://files.example.net/signed/")
            assert KEY not in str(request.headers)
        status, more, body = self.cloud.answer(request.url.raw_path.decode(), dict(request.headers))
        if status == 307 and self.other is not None:
            more = {"Location": self.other}
        return httpx.Response(status, headers=more, content=body)

    def files(self, source):
        how = (httpx.MockTransport(self._reply), self._sleep, lambda: self.time)
        return LogFiles(source.key, source.workspace, "", *how)

    def run(self):
        async def once():
            shared = (self.database, self.queue, self.decision)
            worker = Worker(*shared, {COMPANY: self.source}, self.files)
            try:
                return await worker.once(COMPANY)
            finally:
                await worker.close()

        return asyncio.run(once())

    @property
    def problem(self):
        return self.database.row["problem"]

    @property
    def names(self):
        return [one["event_id"] for one in self.queue.events]

    @property
    def messages(self):
        return [one for asked in self.decision.asked for one in asked["messages"]]


@pytest.fixture
def world(monkeypatch):
    return World(monkeypatch)


def ago(**how):
    return START - timedelta(**how)


def message(hours=1.0, person=PRIYA, chat="chat-1", text=WORDS, **more):
    return logs.says(person, chat, text, ago(hours=hours), **more)


def test_every_kind_of_record_becomes_events(world, caplog):
    caplog.set_level(logging.DEBUG)
    at = ago(hours=3)
    world.cloud.add(
        message(files=("salary.xlsx",)),
        logs.answers(PRIYA, "chat-1", "An answer", at, "browser"),
        logs.answers(PRIYA, "chat-1", "Only words", at),
        message(person=SAM, chat="chat-2"),
    )
    world.cloud.add(
        logs.app(PRIYA, "chat-1", "drive", at, input={"query": "x"}),
        logs.app(PRIYA, "chat-1", "drive", at + timedelta(seconds=2), output=[{"title": WORDS}]),
        logs.app(None, None, "mail", at, input="text"),
    )
    world.cloud.add(
        logs.codex(SAM, "PROMPT_SENT", at, session_id="s1", prompt_text=WORDS),
        logs.codex(SAM, "TOOL_CALL_FAILED", at, session_id="s1", tool_name="shell",
                   tool_type="function", tool_call_id="c1", tool_input='{"command": "ls"}'),
        logs.codex(SAM, "TOOL_CALL_SUGGESTED", at, session_id="s1", tool_name="shell"),
        logs.codex(SAM, "APP_MCP_CALL", at, call_id="m1", name="send", arguments={"to": "x"}),
        logs.codex(SAM, "APP_MCP_RESULT", at, call_id="m1", name="send", status="ok",
                   error_code="E1", error_message="no"),
        logs.codex(SAM, "PLUGIN_INSTALLED", at, plugin_id="p"),
    )  # fmt: skip
    assert world.run() == 900
    assert world.problem is None
    assert len(world.queue.events) == 10 == world.database.row["events"]
    assert set(world.database.people) == {PRIYA.id, SAM.id, ""}
    assert all(one["device_sequence"] >= IMPORTED_FROM for one in world.queue.events)
    assert {one["agent"]["product"] for one in world.queue.events} == {"chatgpt", "chatgpt_codex"}
    blocks = [block for one in world.messages for block in one["content"]]
    calls = {block["name"]: block for block in blocks if block["type"] == "tool_use"}
    assert set(calls) == {"browser", "drive", "mail", "shell", "send"}
    assert calls["mail"]["input"] == {"value": "text"}
    assert calls["shell"]["input"] == {"command": "ls"}
    given = {block["name"]: block for block in blocks if block["type"] == "tool_result"}
    for name, failed in (("drive", None), ("shell", True), ("send", True)):
        assert given[name]["tool_use_id"] == calls[name]["id"] and given[name]["is_error"] is failed
    assert world.messages[1].get("files") == [{"filename": "salary.xlsx"}]
    names = {asked["session"]["id"] for asked in world.decision.asked}
    assert {"chat-1", "chat-2", "s1"} < names and not any(SAM.id in one for one in names)
    for private in (WORDS, KEY, "salary"):
        assert private not in caplog.text


def test_work_an_agent_for_somebody_and_kinds_that_nobody_knows(world):
    work = message(text="in work")
    work["conversation"]["mode"] = "work"
    person = {"type": "ACCOUNT_USER", "user_id": PRIYA.id}
    work["actor"] = {"type": "AGENT", "id": "a", "agent_runtime": {"delegator": person}}
    quote = message(content={"type": "quotation", "file_name": "a.pdf", "quote": "words"})
    later = message(content={"type": "a new one", "value": WORDS}, author={"type": "robot"})
    empty = message(content={"type": "text", "value": None})
    world.cloud.add(work, quote, later, empty)
    world.run()
    assert world.problem is None and set(world.database.people) == {PRIYA.id}
    assert {one["agent"]["product"] for one in world.queue.events} == {"chatgpt", "chatgpt_work"}
    assert sorted(one["content"][0]["type"] for one in world.messages) == [
        "a new one", "attachment", "text"
    ]  # fmt: skip


def test_reading_twice_changes_nothing(world):
    one = message()
    world.cloud.add(one, end=ago(minutes=50))
    world.run()
    world.run()
    assert len(world.names) == 1
    # The vendor can write a record twice, and a message again when its chat gets a new name.
    renamed = json.loads(json.dumps(one)) | {"event_id": "another", "timestamp": logs.stamp(START)}
    renamed["conversation"]["title"] = "Another name"
    world.cloud.add(one, renamed, end=ago(minutes=5))
    world.run()
    numbers = {(one["event_id"], one["device_sequence"]) for one in world.queue.events}
    assert len(world.names) == 3 and len(numbers) == 1
    # A changed text is something new.
    renamed["message"]["content"]["value"] = "another text"
    world.cloud.add(renamed)
    world.run()
    assert len(set(world.names)) == 2


@pytest.mark.parametrize("most", [1, 3, 100])
def test_a_stop_for_a_day_loses_nothing(world, most):
    """The first line of "Done when" of M26."""
    world.cloud.most = most
    sent = 0

    def day(files):
        nonlocal sent
        begin = world.now
        for number in range(files):
            at = begin + timedelta(minutes=10 * number)
            about = [
                logs.says(PRIYA, f"chat-{sent}-{one}", f"{WORDS} {sent}", at) for one in range(2)
            ]
            world.cloud.add(*about, end=at + timedelta(minutes=10))
            sent += 2
        world.now = begin + timedelta(minutes=10 * files)

    day(6)
    world.run()
    assert len(set(world.names)) == sent
    day(144)  # a whole day without a run
    assert world.run() == 900
    assert len(set(world.names)) == sent == 300 and world.problem is None
    assert len(world.names) == sent  # and nothing was read twice


def test_a_file_that_is_late_in_the_list(world):
    world.cloud.add(message(), end=ago(minutes=10))
    world.run()
    world.cloud.add(message(chat="late"), end=ago(minutes=40))
    world.run()
    assert len(set(world.names)) == 2


def test_files_that_end_at_the_same_moment(world):
    world.cloud.most = 2
    for number in range(4):
        world.cloud.add(message(chat=f"chat-{number}"), end=ago(minutes=30 - 10 * (number // 3)))
    world.cloud.files[0]["end_time"] = logs.stamp(ago(minutes=31))
    world.run()
    assert len(set(world.names)) == 4


@pytest.mark.parametrize("what", ["detectors", "broken"])
def test_a_file_that_cannot_be_read_holds_up_nothing(world, what):
    first = world.cloud.add(message(text="the first"), end=ago(minutes=30))
    world.cloud.add(message(), end=ago(minutes=20))
    if what == "broken":
        world.cloud.broken.add(first)
    else:
        read = world.decision.read_history

        async def sometimes(vendor, body):
            if b"the first" in body:
                raise DecisionError("pharos-decision answered 503")
            return await read(vendor, body)

        world.decision.read_history = sometimes
    assert world.run() == 900
    assert len(world.names) == 1 == world.database.row["events"]
    assert world.problem == "1 files could not be read yet, and are tried again"
    world.cloud.broken.clear()
    if what != "broken":
        world.decision.read_history = read
    world.run()
    assert len(set(world.names)) == 2 and world.problem is None


def test_when_nothing_works_the_rest_waits(world):
    for number in range(9):
        world.cloud.add(message(chat=f"chat-{number}"), end=ago(minutes=90 - number * 10))
    world.decision.away = True
    assert world.run() == 120
    assert "Several files in a row" in world.problem and not world.names
    assert world.run() == 120
    world.decision.away = False
    world.run()
    assert len(set(world.names)) == 9 and world.problem is None


def test_the_queue_is_away(world):
    world.cloud.add(message())
    world.queue.away = True
    assert world.run() == 120 and world.problem
    world.queue.away = False
    assert world.run() == 900
    assert len(world.names) == 1


def test_a_stop_longer_than_the_vendor_keeps_is_told(world):
    world.cloud.add(message())
    world.run()
    world.cloud.add(message(chat="lost"), end=START + timedelta(days=1))
    world.now = START + timedelta(days=40)
    world.run()
    assert len(world.names) == 1
    gone = (START + timedelta(days=10)).strftime("%Y-%m-%d")
    assert world.problem == (
        f"Records from {START:%Y-%m-%d} to {gone} are lost, "
        "because the vendor keeps them for 30 days"
    )
    world.now += timedelta(days=5)
    world.run()
    assert "are lost" in world.problem
    world.now += timedelta(days=3)
    world.run()
    assert world.problem is None


def test_a_file_that_is_gone_before_it_was_read(world):
    name = world.cloud.add(message(), end=ago(days=29))
    world.cloud.broken.add(name)
    world.run()
    world.now = START + timedelta(days=2)
    world.run()
    assert world.problem == "1 files were deleted by the vendor before they were read"
    world.run()
    assert "were deleted" in world.problem  # a notice that is gone after one run helps nobody
    world.now += timedelta(days=8)
    world.run()
    assert world.problem is None


def test_a_long_stop_does_not_drop_what_is_older_than_the_first_run(monkeypatch):
    world = World(monkeypatch, days=1)
    world.cloud.add(message(hours=30), message(hours=2))
    world.run()
    assert len(world.names) == 1
    at = START + timedelta(hours=1)
    world.cloud.add(logs.says(PRIYA, "chat-2", WORDS, at), end=at)
    world.now = START + timedelta(days=5)
    world.run()
    assert len(world.names) == 2 and world.problem is None


YEARS = ("0001-01-01T00:00:00+01:00", "9999-12-31T23:59:59-01:00")


@pytest.mark.parametrize("wrong", [*YEARS, "deep"])
def test_one_strange_record_stops_nothing(world, wrong):
    strange = logs.app(PRIYA, "chat-1", "drive", ago(hours=1), input={})
    if wrong == "deep":
        for _ in range(3000):
            strange["input"] = {"x": strange["input"]}
        text = json.dumps({**strange, "input": 0})[:-1]
        line = text.replace('"input": 0', '"input": ' + '{"x":' * 3000 + "0" + "}" * 3000) + "}"
    else:
        line = json.dumps(strange | {"timestamp": wrong})
    good = json.dumps(logs.app(PRIYA, "chat-1", "drive", ago(hours=1), input={}))
    world.cloud.add_data("APP_LOG", f"{line}\n{good}\n".encode(), ago(minutes=30))
    world.cloud.add(logs.codex(PRIYA, "PROMPT_SENT", ago(hours=1), prompt_text=WORDS))
    assert world.run() == 900
    assert len(world.names) == 2 and world.problem == "1 records could not be read"


def test_one_file_that_the_vendor_refuses_holds_up_no_other(world):
    world.cloud.add(message(chat="a"), end=ago(minutes=30))
    world.cloud.add(message(chat="b"), end=ago(minutes=20))
    first, reply = world.cloud.files[0]["id"], world._reply

    async def refuse(request):
        return httpx.Response(403) if first in str(request.url) else await reply(request)

    world._reply = refuse
    world.run()
    assert len(world.names) == 1 and "could not be read yet" in world.problem


def test_what_the_detectors_did_not_see_is_told(world):
    world.cloud.add(message())
    world.decision.unchecked = 1
    world.run()
    assert world.problem == "1 messages or uses of a tool were not looked at completely"


def test_only_what_the_company_wants_and_keeps(monkeypatch):
    world = World(monkeypatch, days=10, apps=False, codex=False)
    world.cloud.add(message(hours=24 * 11), message(hours=24 * 9), message(hours=24 * 3))
    world.cloud.add(logs.app(PRIYA, "chat-1", "drive", ago(hours=1), input={}))
    world.database.days = 5
    world.run()
    assert len(world.names) == 1
    assert {query["event_type"][0] for path, query in world.cloud.asked if query} == {
        "CONVERSATION_MESSAGE"
    }


def test_what_was_deleted_does_not_come_back(world):
    world.cloud.add(message(hours=5), message(hours=1), message(hours=3, person=SAM))
    person = {"user_id": "usr_" + "1" * 26, "device_id": "dev_" + "1" * 26}
    world.database.people[PRIYA.id] = person
    world.database.erased[person["user_id"]] = ago(hours=2)
    world.database.gone[SAM.id] = ago(hours=2)
    world.run()
    assert len(world.names) == 1 and SAM.id not in world.database.people


def test_lines_that_nobody_can_read(world):
    other = message()
    other["principal"]["id"] = "33333333-3333-3333-3333-333333333333"
    lines = [b"{", b"[]", b"", b"{}", json.dumps(other).encode(), json.dumps(message()).encode()]
    world.cloud.add_data("CONVERSATION_MESSAGE", b"\r\n".join(lines))
    assert world.run() == 900
    assert len(world.names) == 1 and world.problem == "4 records could not be read"


def test_one_message_that_is_refused_takes_no_other_with_it(world):
    texts = ("one", "two", "a wrong one", "four")
    world.cloud.add(*(message(hours=5 - n, text=text) for n, text in enumerate(texts)))
    world.decision.refuses = "a wrong one"
    world.run()
    assert len(world.names) == 3 and world.problem == "1 records could not be read"


@pytest.mark.parametrize(
    "place",
    ["http://files.example.net/x", "https://127.0.0.1/x", "https://[::1]/x", "https://localhost/x",
     "https://10.0.0.1/x", "https://a@files.example.net/x", "file:///etc/passwd", "", "/x",
     "https://127.1/x", "https://127.0.0.1./x", "https://a.example.net:x/"],
)  # fmt: skip
def test_a_file_comes_only_from_a_public_address(world, place):
    world.cloud.add(message())
    world.other = place
    world.run()
    assert not world.names and world.problem.startswith("1 files could not")
    assert not any(path.startswith("/signed") for path, _ in world.cloud.asked)


def test_the_address_of_a_file_is_in_no_error(world):
    async def ask():
        files = world.files(world.source)
        try:
            await files.download(world.cloud.files[0])
        finally:
            await files.close()

    world.cloud.add(message())
    for place in ("https://files.example.net/signed/wrong?sig=hidden",):
        world.other = place
        with pytest.raises(RecordsError) as problem:
            asyncio.run(ask())
        assert "403" in str(problem.value) and "hidden" not in str(problem.value)


def test_a_key_without_a_right_for_one_kind(world):
    world.cloud.add(message())
    world.cloud.add(logs.app(PRIYA, "chat-1", "drive", ago(hours=1), input={}))
    world.cloud.problems.append(sim.Wrong(403))
    assert world.run() == 120
    assert world.problem == "chats: The vendor answered 403." and len(world.names) == 1


@pytest.mark.parametrize(
    "page",
    [{"data": [], "has_more": True}, {"data": [{"id": "x"}], "has_more": False}, {"data": 1}, {},
     {"data": [], "has_more": True, "last_end_time": "2020-01-01T00:00:00Z"}],
)  # fmt: skip
def test_a_list_that_nobody_knows(world, page):
    async def reply(_):
        return httpx.Response(200, json=page)

    world._reply = reply
    assert world.run() == 120 and world.problem


def test_the_file(tmp_path):
    path = tmp_path / "history.json"
    part = json.loads((ROOT / "deploy/history.example.json").read_text())
    ((company, found),) = part.items()
    both = {name: values | {"key": KEY} for name, values in found.items()}

    def read(value):
        path.write_text(json.dumps({company: value}))
        return read_companies(path)[company]

    assert read(both).chatgpt_logs.codex is False and read(both).claude_enterprise.days == 30
    only = {"chatgpt_logs": both["chatgpt_logs"]}
    assert read(only).claude_enterprise is None and KEY not in repr(read(only))
    for wrong in ({"workspace": "x"}, {"workspace": "../x"}, {"days": 31}, {"x": KEY}, {"key": ""}):
        with pytest.raises(ChatConfigError) as problem:
            read({"chatgpt_logs": both["chatgpt_logs"] | wrong})
        assert KEY not in str(problem.value)
    with pytest.raises(ChatConfigError):
        read({})
