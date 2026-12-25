"""The process in which the detectors run.

What they look at is written by an agent, and it can make a parser hang, eat memory
or crash. So they run in a process of their own, which service.py can end. It gets no
passwords. Once it has loaded the detectors, Python itself refuses to start programs, to
use the network, to load C libraries, to write files and to open SQLite databases. That
stops a mistake in a detector. A library written in C that opens a file by itself, or
somebody who has taken over the process, is not stopped by it.

Messages go through stdin and stdout: four bytes with the length, then JSON. The API
never reads anything else from here, so a hacked worker cannot make it run code.
"""

import faulthandler
import json
import os
import signal
import struct
import sys
import threading
import time
from collections.abc import Callable
from dataclasses import asdict
from typing import Any, BinaryIO

from .base import Detector, Part
from .registry import detectors

MAX_FRAME = 32 << 20
_STACK = 64 << 20  # bytes. Python's own parser can crash on deep code with less
_NOT_ALLOWED = (
    "subprocess.", "os.system", "os.exec", "os.spawn", "os.posix_spawn", "os.startfile",
    "os.fork", "pty.", "socket.connect", "socket.bind", "socket.sendto", "socket.getaddrinfo",
    "socket.gethostby", "os.remove", "os.rename", "os.rmdir", "os.mkdir", "os.link",
    "os.symlink", "os.truncate", "os.chmod", "os.chown", "os.utime", "os.setxattr",
    "os.removexattr", "os.putenv", "os.unsetenv", "os.kill", "shutil.", "winreg.", "webbrowser.",
    "sqlite3.", "socket.sendmsg", "_winapi.Create", "signal.pthread_kill", "syslog.", "fcntl.",
    "msvcrt.", "os.add_dll_directory",
)  # fmt: skip
_WRITING = os.O_WRONLY | os.O_RDWR | os.O_CREAT | os.O_TRUNC | os.O_APPEND


# spaCy loads these when they are installed, and the detectors do not use them. They
# take 20 seconds and much memory.
_NOT_NEEDED = ("torch", "transformers", "tensorflow", "jax", "cupy", "mxnet")


def _pack(value: Any) -> bytes:
    # A detector may return half of a sign. service.py refuses it.
    return json.dumps(value, ensure_ascii=False).encode("utf-8", "surrogatepass")


def write_frame(to: BinaryIO, value: Any) -> None:
    """Send one message."""
    data = _pack(value)
    if len(data) > MAX_FRAME:
        raise ValueError("a message is too large")
    to.write(struct.pack(">I", len(data)) + data)
    to.flush()


def read_frame(source: BinaryIO) -> Any:
    """Return the next message, or None at the end. A ValueError means that it is broken."""
    head = source.read(4)
    if not head:
        return None
    size = struct.unpack(">I", head)[0] if len(head) == 4 else MAX_FRAME + 1
    if size > MAX_FRAME:
        raise ValueError("a message is broken")
    data = source.read(size)
    if len(data) != size:
        raise ValueError("a message is cut off")
    try:
        return json.loads(data)
    except (ValueError, RecursionError):
        raise ValueError("a message is broken") from None


_sealed: list[bool] = []  # filled when the memory limit is set, which needs a C library


def _refuse(event: str, details: tuple[Any, ...]) -> None:
    writes = event == "open" and isinstance(details[2], int) and details[2] & _WRITING
    if writes or event.startswith(_NOT_ALLOWED) or (_sealed and event == "ctypes.dlopen"):
        raise PermissionError("a detector may only look")


def limit_memory(more: int) -> None:
    """Allow this process only so many bytes more than it uses now."""
    if sys.platform == "win32":
        from ._windows import limit

        limit(more)
        return
    import resource

    with open("/proc/self/statm", encoding="ascii") as file:
        now = int(file.read().split()[0]) * resource.getpagesize()
    resource.setrlimit(resource.RLIMIT_AS, (now + more, now + more))
    resource.setrlimit(resource.RLIMIT_CORE, (0, 0))  # a crash must not write the content to a disk


def _look(one: Detector, part: Part) -> dict[str, Any]:
    answer: dict[str, Any] = {"detector": one.name, "version": one.version}
    try:
        report = one.look(part)
        answer |= {
            "found": [asdict(found) for found in report.found],
            "effects": report.effects,
            "complete": report.complete,
        }
        if len(_pack(answer)) > MAX_FRAME // 2:
            raise ValueError("this detector says too much")
    except Exception as problem:  # noqa: BLE001 - whatever it is, only its type may be told
        answer = {
            "detector": one.name,
            "version": one.version,
            "failed": type(problem).__name__,
        }
    return answer


def _serve(
    load: Callable[[], tuple[Detector, ...]], source: BinaryIO, to: BinaryIO, more: int
) -> None:
    try:
        for name in _NOT_NEEDED:
            sys.modules.setdefault(name, None)  # type: ignore[arg-type]
        known = load()
        sys.addaudithook(_refuse)
        for one in known:  # many load their data when they are used for the first time
            for kind in sorted(one.kinds):
                _look(one, Part("", kind, "select 1"))  # type: ignore[arg-type]
        limit_memory(more)
        _sealed.append(True)
    except Exception as problem:  # noqa: BLE001 - its text could hold anything
        write_frame(to, {"failed": type(problem).__name__})
        return
    write_frame(to, {"ready": [one.name for one in known]})
    while (job := read_frame(source)) is not None:
        end = time.monotonic() + job["time"]
        # If the API is gone, nobody else ends a detector that hangs.
        faulthandler.dump_traceback_later(job["longest"], exit=True)
        parts = [Part(**part) for part in job["parts"]]
        full, late = False, False
        for one in known:
            for number, part in enumerate(parts):
                if part.kind not in one.kinds:
                    continue
                late = late or time.monotonic() > end
                if late:
                    break
                answer = _look(one, part) | {"part": number}
                full = full or answer.get("failed") == "MemoryError"
                write_frame(to, answer)
        write_frame(to, {"done": not late, "ends": full})
        faulthandler.cancel_dump_traceback_later()
        if full:
            return  # a new process starts with clean memory


def main(load: Callable[[], tuple[Detector, ...]] = detectors) -> None:
    """Answer questions until stdin ends. The argument is the memory for the work in bytes."""
    signal.signal(signal.SIGINT, signal.SIG_IGN)  # the API ends this process
    source, to = os.fdopen(os.dup(0), "rb"), os.fdopen(os.dup(1), "wb")
    # A detector that prints something, or reads, must not disturb the messages. What it
    # prints could hold the content, so it goes nowhere.
    nothing = os.open(os.devnull, os.O_RDWR)
    for number in (0, 1, 2):
        os.dup2(nothing, number)
    threading.stack_size(_STACK)
    work = threading.Thread(target=_serve, args=(load, source, to, int(sys.argv[1])), daemon=True)
    work.start()
    work.join()


if __name__ == "__main__":
    main()
