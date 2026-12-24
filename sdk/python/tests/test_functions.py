"""The body of a stopped function must never start."""

import asyncio
import contextvars
import dataclasses
import threading

import pytest

import pharos_guard
from pharos_guard import Does, Guard, PharosBlocked
from pharos_guard._values import to_json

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


def test_the_risk_rule_only_reads_and_does_not_forget(stopped):
    office = Office(stopped.guard(on_failure="risk_rule"))
    with office.guard.session():
        assert office.look() == "here"
        with pytest.raises(PharosBlocked):
            office.send("a@example.net")
        stopped.start(must=True)
        try:
            with pytest.raises(PharosBlocked):  # nobody knows what was read
                office.send("a@example.net")
        finally:
            stopped.stop()
    assert office.ran == ["look"]


def test_an_unready_folder_stops_everything(tmp_path):
    office = Office(Guard(folder=tmp_path / "nothing"))
    with pytest.raises(PharosBlocked):
        office.look()
    assert office.ran == []


def test_another_program_on_the_port_gets_nothing(stopped):
    import http.server

    seen = []

    class Liar(http.server.BaseHTTPRequestHandler):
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
        with office.guard.session():
            assert office.send("a@example.net") == "sent"
        with pytest.raises(PharosBlocked):
            office.send("a@example.net")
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

    loop: list = []
    loop.append(loop)
    seen = to_json([Mail("a@example.net", Private()), float("nan"), 2**60, "\ud800", {1: 2}, b"x"])
    assert "private" not in str(seen)
    assert seen[0]["to"] == "a@example.net"
    assert seen[1:4] == [{"python_type": "float"}, str(2**60), "?"]
    assert "python_type" in str(to_json(loop))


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
