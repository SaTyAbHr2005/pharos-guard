"""Hand content to the detectors and collect what they found.

Each detector process works on one question at a time. Two time limits count: after the
first one the answer is sent with what is there, and after the second one the process is
ended. A process that only needs a little longer is not lost that way.
"""

import asyncio
import json
import logging
import os
import re
import subprocess
import sys
import threading
import time
from collections import Counter, deque
from collections.abc import Sequence
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

from ..contracts import ContractError, DetectAnswer, DetectPart, Effect, Finding, from_value
from ..ids import new_id
from .worker import read_frame, write_frame

_log = logging.getLogger("pharos.detect")

ANSWER_TIME = 0.2  # seconds. A device waits 250 ms by default, and the way back takes time
LONGEST_TIME = 2.0  # seconds, then the process is ended
START_TIME = 120.0  # seconds. Loading a language model takes several
MEMORY = 512 << 20  # bytes for one process, on top of what the loaded detectors need
WORKERS = 2
MAX_OPEN = 8  # questions of one device at the same time, also those that wait
MAX_OPEN_IN_ALL = 100
# A device whose content ended a process twice has to wait. Each time doubles it.
FIRST_WAIT = 5.0  # seconds
LONGEST_WAIT = 60.0
FORGET = 600.0  # seconds without such a thing, and it starts again at zero
_MAX_ITEMS = 1000
_MAX_SIZE = 900_000  # bytes of findings and effects. The whole answer may have 1 MiB
_SEVERITY = {"critical": 0, "high": 1, "medium": 2, "low": 3}
_COMMAND = (sys.executable, "-P", "-m", "pharos_server.detect.worker")
ORDERS_TIME = 10.0  # seconds. Nobody waits for this answer


class BusyError(Exception):
    """Too many questions at the same time."""


@dataclass(eq=False)
class _Job:
    device: str
    parts: list[DetectPart]
    done: asyncio.Event
    end: float
    findings: list[dict[str, Any]] = field(default_factory=list)
    effects: dict[str, dict[str, Any]] = field(default_factory=dict)
    complete: bool = True  # so far
    finished: bool = False  # every detector is through
    closed: bool = False  # the answer is on its way

    def add(self, answer: dict[str, Any]) -> None:
        """Take what one detector says about one part. Nothing in it is trusted."""
        if self.closed:
            return
        number = answer.get("part")
        if not isinstance(number, int) or not 0 <= number < len(self.parts):
            raise ValueError("an answer to nothing")
        if "failed" in answer:
            name, why = _word(answer.get("detector")), _word(answer["failed"])
            _log.warning("detector %s failed: %s", name, why)
            self.complete = False
            return
        self.complete = self.complete and answer.get("complete") is True
        for found in answer["found"]:
            self._keep(Finding, self._finding(number, answer, found))
        for effect in answer["effects"]:
            self._keep(Effect, effect)

    def _keep(self, kind: Any, value: Any) -> None:
        try:
            known = from_value(kind, value).model_dump()
            key = json.dumps(known, sort_keys=True, ensure_ascii=False)
            key.encode()  # fails for half of a surrogate pair
        except (ContractError, UnicodeEncodeError):
            _log.warning("a detector does not follow the contract")
            self.complete = False
            return
        if kind is Finding:
            self.findings.append(known)
        else:
            self.effects.setdefault(key, known)

    def _finding(self, number: int, answer: dict[str, Any], found: Any) -> dict[str, Any]:
        part, place = self.parts[number], None
        start, length = found.get("start"), found.get("length")
        size = len(part.text)
        if start is None and length is None:
            start, length = 0, size
        elif not (_is_count(start) and _is_count(length) and 0 < length <= size - start):
            self.complete = False
            start, length = 0, size
        # Only the first part of a field is its whole text.
        first = next(i for i, one in enumerate(self.parts) if one.field == part.field)
        if first == number and length > 0:
            place = {"field": part.field, "start": start, "length": length}
        return {
            "finding_id": new_id("fnd"),
            "detector": answer.get("detector"),
            "detector_version": answer.get("version"),
            "category": found.get("category"),
            "severity": found.get("severity"),
            "confidence": found.get("confidence"),
            "location": place,
            "note": found.get("note"),
        }

    def answer(self) -> DetectAnswer:
        """Return what is known now. The worst findings come first."""
        self.closed = True
        findings = sorted(self.findings, key=lambda one: _SEVERITY[one["severity"]])
        chosen: tuple[list[Any], list[Any]] = ([], [])
        size, all_in = 0, True
        for source, to in zip((findings, list(self.effects.values())), chosen, strict=True):
            for one in source:
                size += len(json.dumps(one, ensure_ascii=False).encode())
                if len(to) == _MAX_ITEMS or size > _MAX_SIZE:
                    all_in = False
                    break
                to.append(one)
        return DetectAnswer.model_validate(
            {
                "findings": chosen[0],
                "effects": chosen[1],
                "complete": self.complete and all_in and self.finished,
            }
        )


def _is_count(value: Any) -> bool:
    return isinstance(value, int) and not isinstance(value, bool) and value >= 0


def _word(value: Any) -> str:
    fits = isinstance(value, str) and re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]{0,60}", value)
    return value if fits else "unknown"


class _Worker:
    """One process and the thread that talks to it."""

    def __init__(self, service: "DetectorService") -> None:
        self._service = service
        self._wake = threading.Event()
        self._job: _Job | None = None
        self._process: subprocess.Popen[bytes] | None = None
        self._last: _Job | None = None  # the one during which the process ended
        self._pause = 1.0
        self._closed = False
        self.thread = threading.Thread(target=self._run, name="detector", daemon=True)

    def give(self, job: _Job) -> None:
        self._job = job
        self._wake.set()

    def close(self) -> None:
        self._closed = True
        self._wake.set()
        if self._process is not None:
            self._process.kill()

    def _run(self) -> None:
        while not self._closed:
            try:
                self._live()
            except (OSError, ValueError, KeyError, TypeError, AttributeError) as problem:
                if not self._closed:
                    _log.warning("a detector process ended: %s", type(problem).__name__)
            finally:
                self._end_process()
            if self._job is not None:
                self._job.complete = False
                if not self._closed:
                    self._service.tell_ended(self._job)
                self._service.tell_done(self._job)
                self._last, self._job = self._job, None
            else:
                # It broke while it was starting. Do not start it all the time.
                self._wake.wait(self._pause)
                self._pause = min(self._pause * 2, 60)

    def _live(self) -> None:
        """Start a process and give it work until it ends."""
        self._process = process = self._service.start_process()
        if self._closed:
            return
        assert process.stdin and process.stdout  # noqa: S101 - they are pipes
        with _Limit(process, START_TIME):
            hello = read_frame(process.stdout)
        if hello is None or "ready" not in hello:
            why = "unknown" if hello is None else _word(hello.get("failed"))
            _log.error("the detectors cannot be loaded: %s", why)
            raise ValueError("not loaded")
        _log.info("a detector process is ready")
        # A device that made a process end keeps its place until the next one is ready.
        last, self._last, self._pause = self._last, None, 1.0
        self._service.tell_free(self, last)
        while True:
            self._wake.wait()
            self._wake.clear()
            if self._closed or self._job is None:
                return
            self._work(self._job, process)
            job, self._job = self._job, None  # the next one can come as soon as it is told
            self._service.tell_done(job)
            self._service.tell_free(self, job)

    def _work(self, job: _Job, process: Any) -> None:
        longest = self._service.longest
        with _Limit(process, longest):
            write_frame(
                process.stdin,
                {
                    "time": job.end - time.monotonic(),
                    "longest": longest + 1,
                    "parts": [part.model_dump() for part in job.parts],
                },
            )
            while True:
                answer = read_frame(process.stdout)
                if answer is None:
                    raise ValueError("no answer")
                if "done" in answer:
                    job.complete = job.complete and answer["done"] is True
                    if answer.get("ends"):
                        raise ValueError("it has no memory left")
                    return
                job.add(answer)

    def _end_process(self) -> None:
        if self._process is None:
            return
        self._process.kill()
        self._process.wait()
        for pipe in (self._process.stdin, self._process.stdout):
            try:
                pipe.close()  # type: ignore[union-attr]
            except OSError:
                pass  # it still held a part of a message
        self._process = None


class _Limit:
    """End a process when the block takes too long. Reading from it then ends as well."""

    def __init__(self, process: Any, seconds: float) -> None:
        self._timer = threading.Timer(seconds, process.kill)
        self._timer.daemon = True

    def __enter__(self) -> None:
        self._timer.start()

    def __exit__(self, *_: object) -> None:
        self._timer.cancel()


class DetectorService:
    """All detector processes. Everything except the threads runs in the event loop."""

    def __init__(
        self,
        command: Sequence[str] = _COMMAND,
        workers: int = WORKERS,
        answer_time: float = ANSWER_TIME,
        longest: float = LONGEST_TIME,
        memory: int = MEMORY,
        more: Sequence[str] = (),
    ) -> None:
        self.longest = longest
        self._command = [*command, str(memory), *more]
        self._answer_time = answer_time
        self._workers = [_Worker(self) for _ in range(workers)]
        # One device can never have all of them, except when there is only one.
        self._for_one_device = max(1, workers - 1)
        self._loop: asyncio.AbstractEventLoop | None = None
        self._free: list[_Worker] = []
        self._waiting: deque[_Job] = deque()
        self._running: Counter[str] = Counter()
        self._open: Counter[str] = Counter()
        self._turns: Counter[str] = Counter()  # answers for devices that still ask
        self._waits: dict[str, tuple[int, float]] = {}  # how often, and until when

    def start(self) -> None:
        """Start the processes. They load the detectors before the first question comes."""
        self._loop = asyncio.get_running_loop()
        for one in self._workers:
            one.thread.start()

    async def close(self) -> None:
        """End the processes."""
        for one in self._workers:
            one.close()
        for one in self._workers:
            if one.thread.is_alive():
                await asyncio.to_thread(one.thread.join, 10)

    @property
    def ready(self) -> int:
        """How many processes wait for work."""
        return len(self._free)

    async def look(self, device_id: str, parts: list[DetectPart]) -> DetectAnswer:
        """Return what the detectors find in time. It never fails, except with BusyError."""
        if self._open[device_id] >= MAX_OPEN or self._open.total() >= MAX_OPEN_IN_ALL:
            raise BusyError
        if device_id in self._waits and time.monotonic() < self._waits[device_id][1]:
            raise BusyError
        job = _Job(device_id, parts, asyncio.Event(), time.monotonic() + self._answer_time)
        self._open[device_id] += 1
        self._waiting.append(job)
        self._next()
        try:
            async with asyncio.timeout(self._answer_time):
                await job.done.wait()
        except TimeoutError:
            pass  # job.finished is still false, so the answer is not complete
        finally:
            _less(self._open, device_id)
            if job in self._waiting:
                self._waiting.remove(job)
        return job.answer()

    def _next(self) -> None:
        """Give waiting questions to free processes. The devices take turns."""
        self._turns = Counter({name: self._turns[name] for name in self._open})
        for job in sorted(self._waiting, key=lambda job: self._turns[job.device]):
            if not self._free:
                return
            if self._running[job.device] < self._for_one_device:
                self._waiting.remove(job)
                self._running[job.device] += 1
                self._turns[job.device] += 1
                self._free.pop().give(job)

    # The threads call these.

    def start_process(self) -> "subprocess.Popen[bytes]":
        """Start one process, without the passwords of the server."""
        kept = {name: value for name, value in os.environ.items() if not name.startswith("PHAROS_")}
        kept["ORT_DISABLE_TELEMETRY"] = "1"  # see orders.py
        folders = [str(Path(__file__).parents[2]), kept.get("PYTHONPATH", "")]
        kept["PYTHONPATH"] = os.pathsep.join(filter(None, folders))
        return subprocess.Popen(  # noqa: S603 - a fixed command, and no content in it
            self._command,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,  # a library could write the content there
            env=kept,
            creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0),
        )

    def tell_done(self, job: _Job) -> None:
        """Say that nothing more comes for this question."""

        def done() -> None:
            job.finished = True
            job.done.set()

        self._call(done)

    def tell_ended(self, job: _Job) -> None:
        """Say that a process ended because of this question."""

        def ended() -> None:
            now = time.monotonic()
            known = self._waits.items()
            self._waits = {name: one for name, one in known if one[1] > now - FORGET}
            count = self._waits.get(job.device, (0, 0.0))[0] + 1
            wait = min(FIRST_WAIT * 2 ** min(count - 2, 10), LONGEST_WAIT) if count > 1 else 0.0
            self._waits[job.device] = (count, now + wait)

        self._call(ended)

    def tell_free(self, worker: _Worker, job: _Job | None) -> None:
        """Say that a process waits for work, and which question it had before."""

        def free() -> None:
            if job is not None:
                _less(self._running, job.device)
            self._free.append(worker)
            self._next()

        self._call(free)

    def _call(self, what: Any) -> None:
        try:
            self._loop.call_soon_threadsafe(what)  # type: ignore[union-attr]
        except RuntimeError:
            pass  # the server is closing, and its event loop with it


def orders_service(model: str) -> DetectorService:
    """Return the service that looks for orders to an agent, with the model in this folder."""
    command = (sys.executable, "-P", "-m", "pharos_server.detect.orders")
    longest = ORDERS_TIME + 2
    return DetectorService(command, 1, ORDERS_TIME, longest, more=(model,))


def _less(counts: Counter[str], name: str) -> None:
    counts[name] -= 1
    if counts[name] <= 0:
        del counts[name]
