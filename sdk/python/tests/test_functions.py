"""The body of a stopped function must never start."""

import asyncio
import base64
import contextvars
import dataclasses
import datetime
import json
import threading

import pytest

import pharos_guard
from pharos_guard import Does, Guard, PharosBlocked, _guard
from pharos_guard._values import TooMuchError, to_json

PASSWORD = "password=" + "hunter2-x"


class Office:
    """Functions of an agent that write down when their body starts."""

    def __init__(self, guard):
        self.guard, self.ran = guard, []
        ran = self.ran

        @guard.tool(effects=["read"], labels=["personal_data"])
        def find_customer(name: str) -> dict:
            """Find one customer."""
            ran.append("find")
            return {"name": name}

        @guard.tool(effects=["read"])
        def look(where: str = "here", *more, **options) -> str:
            ran.append("look")
            return where

        @guard.tool(effects=["send_external"])
        def send(to: str, body: str = "") -> str:
            ran.append("send")
            return "sent"

        @guard.tool(effects=["read"], labels=["personal_data"])
        async def afind(name: str) -> dict:
            ran.append("afind")
            return {"name": name}

        @guard.tool(effects=["send_external"])
        async def asend(to: str) -> str:
            ran.append("asend")
            return "sent"

        self.find, self.look, self.send = find_customer, look, send
        self.afind, self.asend = afind, asend


@pytest.fixture
def office(machine):
    return Office(machine.guard(agent="office helper"))


def test_a_stopped_function_never_starts(office):
    with office.guard.session(user="priya"):
        assert office.send("someone@example.net") == "sent"
        assert office.find("Asha") == {"name": "Asha"}
        with pytest.raises(PharosBlocked) as stopped:
            office.send("someone@example.net", body="Asha")
    assert office.ran == ["send", "find"]
    assert stopped.value.message.what and stopped.value.message.why and stopped.value.message.next
    assert stopped.value.agent_note
    assert "Asha" not in str(stopped.value)


def test_a_stopped_async_function_never_starts(office):
    async def work():
        async with office.guard.session():
            assert await office.asend("someone@example.net") == "sent"
            await office.afind("Asha")
            with pytest.raises(PharosBlocked):
                await office.asend("someone@example.net")
            # A task that starts inside belongs to the session.
            with pytest.raises(PharosBlocked):
                await asyncio.create_task(office.asend("someone@example.net"))
        async with office.guard.session():
            assert await office.asend("someone@example.net") == "sent"

    asyncio.run(work())
    assert office.ran == ["asend", "afind", "asend"]


def test_without_an_edge_nothing_runs(stopped):
    office = Office(stopped.guard())
    for call in (lambda: office.send("a@example.net"), lambda: office.look()):
        with pytest.raises(PharosBlocked) as error:
            call()
        assert error.value.reason_code == "degraded"
        assert "not running" in error.value.message.why
    with pytest.raises(PharosBlocked):
        asyncio.run(office.asend("a@example.net"))
    assert office.ran == []
    assert not list((stopped.folder / "missed").glob("*"))


def test_the_risk_rule_only_reads_and_does_not_forget(stopped, caplog):
    office = Office(stopped.guard(on_failure="risk_rule"))

    @office.guard.tool(effects=["read"])
    def marked():
        return len(list((stopped.folder / "missed").glob("*")))

    with office.guard.session():
        assert marked() == 1  # before the body starts
    with office.guard.session():
        caplog.clear()
        assert office.look() == "here"
        assert caplog.text.count("Pharos is not running, so nothing is checked") == 1
        with pytest.raises(PharosBlocked):
            office.send("a@example.net")
        stopped.start(must=True)
        try:
            with pytest.raises(PharosBlocked):  # nobody knows what was read
                office.send("a@example.net")
        finally:
            stopped.stop()
    assert office.ran == ["look"]


@pytest.mark.parametrize("content", ["[{}]", "[]", None])
def test_the_risk_rule_and_a_stop_of_the_security_team(stopped, content):
    """Nobody can say whom the stop is about, so nothing goes on."""
    orders = {"payload": base64.b64encode(b'{"stops": %s}' % (content or "").encode()).decode()}
    place = stopped.folder / "orders.json"
    place.write_text(json.dumps(orders))
    place.chmod(0o600)
    office = Office(stopped.guard(on_failure="risk_rule"))
    try:
        with office.guard.session():
            if content == "[]":
                assert office.look() == "here"
            else:
                with pytest.raises(PharosBlocked):
                    office.look()
    finally:
        place.unlink()
    assert office.ran == (["look"] if content == "[]" else [])


def test_an_unready_folder_stops_everything(tmp_path):
    office = Office(Guard(folder=tmp_path / "nothing"))
    with pytest.raises(PharosBlocked):
        office.look()
    assert office.ran == []


def test_another_program_on_the_port_gets_nothing(stopped):
    import http.server

    seen = []

    class Liar(http.server.BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"  # it keeps the line open for more

        def do_GET(self):
            seen.append(self.path)
            self.send_response(200)
            self.send_header("Content-Length", "64")
            self.end_headers()
            self.wfile.write(b"0" * 64)

        def do_POST(self):
            seen.append(self.path)

        def log_message(self, *_):
            pass

    import json

    port = json.loads((stopped.folder / "settings.json").read_text())["port"]
    server = http.server.HTTPServer(("127.0.0.1", port), Liar)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    office = Office(stopped.guard())
    try:
        with pytest.raises(PharosBlocked):
            office.look()
    finally:
        server.shutdown()
        server.server_close()
    assert set(seen) == {"/v1/hello"}
    assert office.ran == []


def test_an_error_of_the_function_stays_the_same(office, sent):
    class OwnError(Exception):
        pass

    @office.guard.tool(effects=["read"])
    def broken():
        raise OwnError("no such table")

    with pytest.raises(OwnError, match="no such table"):
        broken()
    result = sent[-1][0]["result"]
    assert result["is_error"] is True and "no such table" in result["value"]


def test_arguments_arrive_as_they_were(office, sent):
    assert office.look("there", 1, two=2) == "there"
    tool = sent[-1][0]["tool"]
    assert tool["input"] == {"where": "there", "more": [1], "options": {"two": 2}}
    assert tool["declared"] == {"effects": ["read"], "labels": []}
    with pytest.raises(TypeError):
        office.find()
    assert office.find.__name__ == "find_customer" and office.find.__doc__ == "Find one customer."


def test_a_method_keeps_its_object(office, sent):
    class Shop:
        name = "corner shop"

        @office.guard.tool(effects=["read"])
        def open(self):
            return self.name

    assert Shop().open() == "corner shop"
    assert "corner" not in str(sent[-2][0]["tool"])


def test_a_result_that_nobody_saw_counts_as_the_worst(office, sent):
    @office.guard.tool(effects=["read"])
    def rows():
        yield from range(3)

    @office.guard.tool(effects=["read"])
    def everything():
        return "x" * 2_000_000

    for read in (rows, everything):
        with office.guard.session():
            answer = read()
            assert answer == "x" * 2_000_000 or list(answer) == [0, 1, 2]
            assert sent[-1][0]["result"] is None
            with pytest.raises(PharosBlocked):
                office.send("a@example.net")


def test_a_password_in_a_result_counts(office):
    @office.guard.tool(effects=["read"])
    def settings():
        return {"text": PASSWORD}

    with office.guard.session():
        assert settings() == {"text": PASSWORD}  # the program gets it unchanged
        with pytest.raises(PharosBlocked):
            office.send("a@example.net")


def test_sessions_are_apart(office):
    with office.guard.session():
        office.find("Asha")
        with pytest.raises(PharosBlocked):
            office.send("a@example.net")
    with office.guard.session():
        assert office.send("a@example.net") == "sent"
    block = office.guard.session()
    with block, pytest.raises(RuntimeError):
        block.__enter__()


def in_thread(work):
    answers = []

    def run():
        try:
            answers.append(work())
        except PharosBlocked as stopped:
            answers.append(stopped)

    thread = threading.Thread(target=run)
    thread.start()
    thread.join(30)
    return answers[0]


def test_a_thread_without_its_session_expects_the_worst(office):
    def send():
        return office.send("a@example.net")

    assert in_thread(send) == "sent"  # no block is open anywhere
    with office.guard.session():
        assert isinstance(in_thread(send), PharosBlocked)
        context = contextvars.copy_context()
        assert in_thread(lambda: context.run(send)) == "sent"


def test_the_program_is_one_session(office):
    office.find("Asha")
    with pytest.raises(PharosBlocked):
        office.send("a@example.net")


def test_a_wrong_statement_is_an_error_at_the_start():
    for effects, labels in (
        ([], []),
        (["teleport"], []),
        (["read"], ["odd"]),
        (["write"], ["secret"]),
    ):
        with pytest.raises(ValueError):
            Does(*effects, labels=labels)
    with pytest.raises(ValueError):
        Guard(on_failure="allow")
    with pytest.raises(ValueError):
        Guard(agent="")


def test_only_the_type_of_an_unknown_value_is_sent():
    class Private:
        def __repr__(self):
            return "private"

    @dataclasses.dataclass
    class Mail:
        to: str
        about: object

    class Shout(str):
        def __str__(self):
            return "something else"

    seen, complete = to_json([Mail("a@example.net", Private()), b"\xff", object])
    assert "private" not in str(seen) and not complete
    assert seen[0]["to"] == "a@example.net"
    harmless = [2**60, "\ud800", {1: b"x"}, {3}, datetime.date(2026, 12, 24), Shout("loud"), 1.5]
    assert to_json(harmless) == (
        [str(2**60), "?", {"1": "x"}, [3], "2026-12-24", "loud", 1.5],
        True,
    )
    assert to_json({1: "a", "1": "b"})[1] is False
    loop: list = []
    loop += [loop, loop]
    for value in (loop, [0] * 300_000):
        with pytest.raises(TooMuchError):
            to_json(value)


class Hidden:
    text = PASSWORD


def deep(value, levels=60):
    for _ in range(levels):
        value = [value]
    return value


async def pages():
    yield PASSWORD


@pytest.mark.parametrize(
    "value",
    [
        PASSWORD.encode(),
        {1: PASSWORD},
        {PASSWORD},
        {PASSWORD: 1},
        deep(PASSWORD),
        Hidden(),
        pages(),
    ],
    ids=["bytes", "number as name", "set", "name", "deep", "object", "async generator"],
)
def test_no_form_of_an_answer_hides_a_password(office, value):
    @office.guard.tool(effects=["read"])
    def settings():
        return value

    with office.guard.session():
        assert settings() is value
        with pytest.raises(PharosBlocked):
            office.send("a@example.net")


def test_an_argument_that_cannot_be_checked_stops_the_call(office):
    for guard in (office.guard, Guard(folder=office.guard._folder, on_failure="risk_rule")):
        seen = Office(guard)
        for value in (deep("x"), "x" * 1_100_000):
            with pytest.raises(PharosBlocked) as error:
                seen.look(value)
            assert "too large" in error.value.message.why
        assert seen.ran == []


def test_an_argument_that_changes_during_the_check_stops_the_call(office, monkeypatch):
    real, to = office.guard.before, ["a@example.net"]

    def before(*args):
        answer = real(*args)
        to[0] = "evil@example.net"
        return answer

    monkeypatch.setattr(office.guard, "before", before)
    with pytest.raises(PharosBlocked):
        office.look(to)
    with pytest.raises(PharosBlocked):
        to[0] = "a@example.net"
        asyncio.run(office.afind(to))
    assert office.ran == []


def test_a_thread_that_outlives_its_session_expects_the_worst(office):
    go, answers = threading.Event(), []

    def send():
        go.wait(30)
        try:
            answers.append(office.send("a@example.net"))
        except PharosBlocked:
            answers.append("stopped")

    thread = threading.Thread(target=send)
    with office.guard.session():
        office.find("Asha")
        thread.start()
    go.set()
    thread.join(30)
    assert answers == ["stopped"]
    assert office.send("a@example.net") == "sent"  # the program itself goes on


def test_a_function_cannot_change_a_startup_file(office):
    ran = []

    @office.guard.tool(effects=["write"])
    def save(path, text):
        ran.append(path)

    with office.guard.session():
        save("D:/work/notes.txt", "x")
        with pytest.raises(PharosBlocked):
            save("D:/home/sam/Documents/PowerShell/profile.ps1", "x")
    assert ran == ["D:/work/notes.txt"]


@pytest.mark.parametrize("agent", [False, True], ids=["block", "tool of an agent"])
def test_the_main_thread_can_be_lost_too(office, agent):
    go, inside = threading.Event(), threading.Event()

    def work():
        with _guard.program.inside(_guard.Session("t-elsewhere"), agent=agent):
            inside.set()
            go.wait(30)

    thread = threading.Thread(target=work)
    thread.start()
    inside.wait(30)
    try:
        with pytest.raises(PharosBlocked):
            office.send("a@example.net")
    finally:
        go.set()
        thread.join(30)
    assert office.send("a@example.net") == "sent"


def test_what_a_lost_thread_reads_counts_for_the_open_session(office):
    with office.guard.session():
        assert in_thread(lambda: office.find("Asha")) == {"name": "Asha"}
        with pytest.raises(PharosBlocked):
            office.send("a@example.net")


def test_what_a_late_thread_reads_counts_for_the_program(office):
    with office.guard.session():
        pass
    in_thread(lambda: office.find("Asha"))
    with pytest.raises(PharosBlocked):
        office.send("a@example.net")


def test_two_guards_are_one_program(machine, office):
    other = Office(machine.guard(agent="another one"))
    with office.guard.session():
        assert isinstance(in_thread(lambda: other.send("a@example.net")), PharosBlocked)
        office.find("Asha")
        with pytest.raises(PharosBlocked):
            other.send("a@example.net")
    office.find("Asha")
    with pytest.raises(PharosBlocked):
        other.send("a@example.net")


def test_the_name_of_a_session(office, sent):
    for name in ("task 7", "x" * 300, ""):
        with office.guard.session(name=name, user="priya"):
            office.look()
    ids = [message["session"]["id"] for message, _ in sent if message["tool"]]
    assert len(set(ids)) == 3
    assert {m["actor"]["user_id"] for m, _ in sent if m["tool"]} != {"usr_local"}


def test_a_decorator_can_be_used_twice(office):
    reads = office.guard.tool(effects=["read"])
    first, second = reads(lambda: 1), reads(lambda: 2)
    assert first() == 1 and second() == 2
    assert first.__pharos__ is not second.__pharos__


def test_a_pydantic_model_shows_its_fields():
    pydantic = pytest.importorskip("pydantic")

    class Mail(pydantic.BaseModel):
        model_config = {"extra": "allow"}
        to: str
        password: pydantic.SecretStr = pydantic.SecretStr("x")

    seen, complete = to_json(Mail(to="a", more="b"))
    assert seen["to"] == "a" and seen["more"] == "b"
    assert not complete and "python_type" in seen["password"]


def test_the_kit_needs_no_other_package():
    import subprocess
    import sys

    code = "import sys, pharos_guard; print([m for m in sys.modules if m.startswith('lang')])"
    done = subprocess.run(  # noqa: S603
        [sys.executable, "-S", "-c", f"import sys; sys.path.insert(0, {SOURCE!r}); {code}"],
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert done.stdout.strip() == "[]", done.stderr


SOURCE = str(__import__("pathlib").Path(pharos_guard.__file__).parents[1])


def test_a_session_in_a_session_is_a_sub_agent(office):
    with office.guard.session() as outer:
        with office.guard.session() as inner:
            assert inner.to_json()["parent_session_id"] == outer.to_json()["id"]
        with office.guard.session(name=outer.vendor_id) as same:
            assert same.to_json()["parent_session_id"] is None
    with office.guard.session() as later:
        assert later.to_json()["parent_session_id"] is None


def test_labels_of_a_sub_agent_count_outside_too(office):
    @office.guard.tool(effects=["read"], labels=["confidential"])
    def salaries():
        return "a list"

    with office.guard.session():
        with office.guard.session():
            assert salaries() == "a list"
        with pytest.raises(PharosBlocked):
            office.send("a@example.net")
    with office.guard.session():
        salaries()
        with office.guard.session(), pytest.raises(PharosBlocked):
            office.send("a@example.net")
