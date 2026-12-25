import asyncio
import contextlib
import json
import logging
import os
import subprocess
import sys
import time
from pathlib import Path

import pytest

from pharos_server.contracts import DetectPart, encode
from pharos_server.detect import service as module
from pharos_server.detect.service import BusyError, DetectorService
from pharos_server.detect.worker import MAX_FRAME, read_frame, write_frame

FAKES = str(Path(__file__).with_name("detect_fakes.py"))
MB = 1 << 20


def part(text, field="/content/text", kind="text"):
    return DetectPart(field=field, kind=kind, text=text)


@contextlib.asynccontextmanager
async def service(*more, wait=True, **settings):
    made = DetectorService(
        # The memory comes last on the command line, and the worker reads it as the first.
        command=(sys.executable, "-c", _START, FAKES, *more),
        **{"workers": 1, "answer_time": 5, "memory": 200 * MB, **settings},
    )
    made.start()
    try:
        if wait:
            await until(lambda: made.ready == len(made._workers))
        yield made
    finally:
        await made.close()


_START = """
import runpy, sys
path, *more, memory = sys.argv[1:]
sys.argv = [path, memory, *more]
runpy.run_path(path, run_name="__main__")
"""


async def until(check, seconds=60):
    end = time.monotonic() + seconds
    while not check():
        assert time.monotonic() < end, "it did not happen in time"
        await asyncio.sleep(0.02)


def run(test):
    asyncio.run(test())


def test_findings_get_an_id_and_a_field():
    async def check():
        async with service() as made:
            answer = await made.look("a", [part("nothing"), part("finds abc", "/tool/input/x")])
            assert answer.complete
            one, two = answer.findings
            assert one.location.model_dump() == {"field": "/tool/input/x", "start": 6, "length": 3}
            assert two.location.model_dump() == {"field": "/tool/input/x", "start": 0, "length": 9}
            assert (one.detector, one.detector_version, one.note) == ("finds", "0.1.0", "A word")
            assert one.finding_id != two.finding_id
            # The place in the field is only known for the whole text of the field.
            answer = await made.look("a", [part("nothing"), part("finds abc")])
            assert [one.location for one in answer.findings] == [None, None]
            assert answer.complete
            both = [part("effects a.txt"), part("effects a.txt"), part("effects b.txt")]
            answer = await made.look("a", both)
            assert [one.target.value for one in answer.effects] == ["a.txt", "b.txt"]
            answer = await made.look("a", [part("anything", kind="sql"), part("")])
            assert (answer.findings, answer.effects, answer.complete) == ([], [], True)

    run(check)


@pytest.mark.parametrize(
    "order", ["broken hunter2", "strange", "nonsense", "outside", "half", "endless"]
)
def test_broken_detectors_are_never_silent(order, caplog):
    async def check():
        async with service() as made:
            answer = await made.look("a", [part(order), part("finds abc", "/b")])
            assert not answer.complete
            assert sum(one.detector == "finds" for one in answer.findings) == 2
            assert (await made.look("a", [part("finds abc")])).complete

    run(check)
    assert "hunter2" not in caplog.text


@pytest.mark.parametrize("order", ["hang", "eat", "swallow", "crash", "leave"])
def test_a_process_that_is_lost_comes_back(order):
    async def check():
        async with service(longest=1.0) as made:
            began = time.monotonic()
            answer = await made.look("a", [part("finds abc", "/b"), part(order)])
            took = time.monotonic() - began
            assert len(answer.findings) == 2  # what came before is kept
            assert not answer.complete or order == "swallow"
            assert took < 5, took
            await until(lambda: made.ready == 1)
            assert (await made.look("a", [part("finds abc")])).complete

    run(check)


def test_memory_really_ends():
    async def check():
        async with service(longest=30, answer_time=30, memory=100 * MB) as made:
            began = time.monotonic()
            assert not (await made.look("a", [part("eat")])).complete
            # Without a limit it would only end because of the time.
            assert time.monotonic() - began < 15

    run(check)


def test_the_answer_does_not_wait_for_a_slow_detector():
    async def check():
        async with service(answer_time=0.3, longest=10) as made:
            process = made._workers[0]._process
            began = time.monotonic()
            answer = await made.look("a", [part("finds abc"), part("slow 1")])
            assert time.monotonic() - began < 0.9
            assert not answer.complete
            assert len(answer.findings) == 2
            # It is still busy, so the next one gets no answer at all, but in time.
            answer = await made.look("a", [part("finds abc")])
            assert (answer.findings, answer.complete) == ([], False)
            await until(lambda: made.ready == 1)
            assert made._workers[0]._process is process  # it was slow, not lost
            assert (await made.look("a", [part("finds abc")])).complete

    run(check)


def test_one_device_does_not_keep_the_others_out():
    async def check():
        async with service(workers=2, longest=1.5, answer_time=1.0) as made:
            bad = [asyncio.create_task(made.look("bad", [part("hang")])) for _ in range(8)]
            await asyncio.sleep(0.1)
            with pytest.raises(BusyError):
                await made.look("bad", [part("finds abc")])
            for _ in range(5):
                assert (await made.look("good", [part("finds abc")])).complete
            assert not any(one.complete for one in await asyncio.gather(*bad))
            # Also while the process that was lost is starting again.
            await asyncio.sleep(0.6)
            again = asyncio.create_task(made.look("bad", [part("hang")]))
            assert (await made.look("good", [part("finds abc")])).complete
            await again

    run(check)


def test_devices_take_turns():
    async def check():
        async with service() as made:
            done = []

            async def ask(device, text):
                await made.look(device, [part(text)])
                done.append(device)

            slow = [asyncio.create_task(ask("a", "slow 0.5")) for _ in range(3)]
            await asyncio.sleep(0.1)
            await asyncio.gather(*slow, ask("b", "nothing"))
            assert done == ["a", "b", "a", "a"]

    run(check)


def test_too_much_from_everybody(monkeypatch):
    monkeypatch.setattr(module, "MAX_OPEN_IN_ALL", 3)

    async def check():
        async with service(answer_time=0.3) as made:
            some = [asyncio.create_task(made.look(str(i), [part("slow 0.1")])) for i in range(3)]
            await asyncio.sleep(0)
            with pytest.raises(BusyError):
                await made.look("x", [part("")])
            await asyncio.gather(*some)
            assert not made._open and not made._waiting

    run(check)


def test_a_caller_that_goes_away_leaves_nothing_behind():
    async def check():
        async with service() as made:
            first = asyncio.create_task(made.look("a", [part("slow 0.3")]))
            second = asyncio.create_task(made.look("a", [part("finds abc")]))
            await asyncio.sleep(0.05)
            for one in (first, second):
                one.cancel()
            await asyncio.gather(first, second, return_exceptions=True)
            await until(lambda: made.ready == 1)
            assert not made._open and not made._waiting and not made._running

    run(check)


def test_what_a_detector_prints_goes_nowhere(capfd):
    async def check():
        async with service() as made:
            assert (await made.look("a", [part("prints hunter2")])).complete

    run(check)
    assert "hunter2" not in "".join(capfd.readouterr())


@pytest.mark.parametrize("order", [
    "program", "system", "net", "name", "writes", "removes", "sqlite", "library", "times",
])  # fmt: skip
def test_a_detector_can_only_look(order, tmp_path):
    marker = tmp_path / "marker"
    if order == "removes":
        marker.write_text("x", encoding="utf-8")
    text = {
        "program": f"open({str(marker)!r}, 'w')",
        "system": f'echo x > "{marker}"',
        "net": "47999",
        "name": "pharos.invalid",
    }.get(order, str(marker))

    async def check():
        async with service() as made:
            answer = await made.look("a", [part(f"{order} {text}")])
            assert [one.note for one in answer.findings] == ["refused"]

    run(check)
    assert marker.exists() == (order == "removes")


def test_a_process_gets_no_passwords(monkeypatch):
    monkeypatch.setenv("PHAROS_DATABASE_URL", "postgresql://example.invalid")

    async def check():
        async with service() as made:
            answer = await made.look("a", [part("secrets")])
            assert answer.findings[0].note == "[]"

    run(check)


def test_an_answer_has_limits():
    async def check():
        async with service() as made:
            answer = await made.look("a", [part("many 3000")])
            assert len(answer.findings) == 1000 and not answer.complete
            assert answer.findings[0].severity == "high"  # the worst one is never lost
            answer = await made.look("a", [part("wide")])
            assert answer.effects and not answer.complete
            assert len(encode(answer)) <= MB

    run(check)


def test_before_the_detectors_are_there():
    async def check():
        async with service("--slow", wait=False, answer_time=0.2) as made:
            answer = await made.look("a", [part("finds abc")])
            assert (answer.findings, answer.complete) == ([], False)
            await until(lambda: made.ready == 1)
            assert (await made.look("a", [part("finds abc")])).complete

    run(check)


def test_detectors_that_cannot_be_loaded(caplog):
    async def check():
        async with service("--broken", wait=False, answer_time=0.2) as made:
            await until(lambda: "cannot be loaded" in caplog.text)
            assert not (await made.look("a", [part("finds abc")])).complete
            starts = caplog.text.count("cannot be loaded")
            await asyncio.sleep(0.5)
            assert caplog.text.count("cannot be loaded") == starts  # not again and again

    caplog.set_level(logging.INFO)
    run(check)
    assert "Hacked" in caplog.text


def test_closing_leaves_no_process():
    async def check():
        async with service(workers=2) as made:
            found = [one._process for one in made._workers]
            hanging = asyncio.create_task(made.look("a", [part("hang")]))
            await asyncio.sleep(0.1)
        assert all(one.poll() is not None for one in found)
        assert not (await hanging).complete

    run(check)


def test_the_process_ends_when_the_api_is_gone():
    for text in ("finds abc", "hang"):
        process = subprocess.Popen(  # noqa: S603
            [sys.executable, "-c", _START, FAKES, str(200 * MB)],
            env={**os.environ, "PYTHONPATH": str(Path(module.__file__).parents[2])},
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
        )
        assert "ready" in read_frame(process.stdout)
        parts = [part(text).model_dump()]
        write_frame(process.stdin, {"time": 1, "longest": 1, "parts": parts})
        process.stdin.close()
        process.stdout.close()
        process.wait(20)


def test_frames(tmp_path):
    def read(data):
        (tmp_path / "x").write_bytes(data)
        with (tmp_path / "x").open("rb") as file:
            return read_frame(file)

    good = json.dumps({"a": 1}).encode()
    assert read(b"") is None
    assert read(len(good).to_bytes(4, "big") + good) == {"a": 1}
    for bad in (b"\0", b"\0\0\0\x09[]", (MAX_FRAME + 1).to_bytes(4, "big"), b"\0\0\0\1x",
                (100_000).to_bytes(4, "big") + b"[" * 100_000):  # fmt: skip
        with pytest.raises(ValueError, match="a message is"):
            read(bad)


def test_a_device_that_ends_processes_has_to_wait(monkeypatch):
    monkeypatch.setattr(module, "FIRST_WAIT", 1.5)

    async def check():
        async with service(longest=0.5, answer_time=1) as made:
            for _ in range(2):  # one time can happen to anybody
                assert not (await made.look("bad", [part("hang")])).complete
                await until(lambda: made.ready == 1)
            with pytest.raises(BusyError):
                await made.look("bad", [part("finds abc")])
            assert (await made.look("good", [part("finds abc")])).complete
            await asyncio.sleep(1.6)
            assert (await made.look("bad", [part("finds abc")])).complete
            # The next time it waits longer.
            await made.look("bad", [part("hang")])
            await until(lambda: made.ready == 1)
            assert made._waits["bad"][1] - time.monotonic() > 1.6

    run(check)


def test_a_slow_question_is_no_reason_to_wait():
    async def check():
        async with service(longest=5, answer_time=0.1) as made:
            for _ in range(3):
                assert not (await made.look("a", [part("slow 0.3")])).complete
                await until(lambda: made.ready == 1)
            assert (await made.look("a", [part("finds abc")])).complete

    run(check)
