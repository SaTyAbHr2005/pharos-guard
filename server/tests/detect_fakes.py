"""A detector process with bad detectors. Each one acts when it reads its own word."""

import ctypes
import os
import socket
import sqlite3
import subprocess
import sys
import time
from pathlib import Path

from pharos_server.detect.base import Found, Report
from pharos_server.detect.worker import main


class Hacked(Exception):
    pass


class Fake:
    version = "0.1.0"
    kinds = frozenset({"text"})

    def __init__(self, name, act):
        self.name, self.act = name, act

    def look(self, part):
        order, _, rest = part.text.partition(" ")
        return self.act(rest) if order == self.name else Report()


def finds(rest):
    return Report([Found("secret", "high", 0.9, "A word", 6, 3), Found("secret", "low", 1, "All")])


def effects(rest):
    target = {"kind": "path", "value": rest, "labels": []}
    return Report(effects=[{"type": "read", "target": target, "certainty": "exact"}])


def hang(rest):
    while True:
        pass


def eat(rest):
    kept = []
    while True:
        kept.append(bytearray(10 << 20))


def swallow(rest):
    """Memory that is gone although the detector never says so."""
    try:
        eat(rest)
    except MemoryError:
        return Report()


def prints(rest):
    print(rest * 1000)
    print(rest * 1000, file=sys.stderr)
    os.write(1, b"x" * 100)
    sys.stdin.read()
    return Report()


def tries(what):
    def act(rest):
        try:
            what(rest)
        except PermissionError:
            return Report([Found("secret", "low", 1, "refused")])
        return Report([Found("secret", "critical", 1, "it worked")])

    return act


def many(rest):
    return Report([Found("secret", "low", 1, "n")] * int(rest) + [Found("secret", "high", 1, "n")])


def wide(rest):
    """More text than one answer may have."""
    target = {"kind": "path", "value": "é" * 8000, "labels": []}
    return Report(effects=[{"type": "read", "target": target | {"value": f"{i}" + "é" * 8000},
                            "certainty": "exact"} for i in range(500)])  # fmt: skip


def broken(rest):
    raise Hacked(rest)


FAKES = (
    Fake("finds", finds),
    Fake("effects", effects),
    Fake("broken", broken),
    Fake("slow", lambda rest: time.sleep(float(rest)) or Report()),
    Fake("hang", hang),
    Fake("eat", eat),
    Fake("swallow", swallow),
    Fake("crash", lambda rest: ctypes.string_at(0)),
    Fake("leave", lambda rest: os._exit(0)),
    Fake("prints", prints),
    Fake("program", tries(lambda rest: subprocess.run([sys.executable, "-c", rest]))),  # noqa: S603
    Fake("system", tries(os.system)),
    Fake("net", tries(lambda rest: socket.create_connection(("127.0.0.1", int(rest)), 1))),
    Fake("name", tries(lambda rest: socket.getaddrinfo(rest, 80))),
    Fake("writes", tries(lambda rest: Path(rest).write_text("x", encoding="utf-8"))),
    Fake("removes", tries(os.remove)),
    Fake("sqlite", tries(lambda rest: sqlite3.connect(rest).execute("CREATE TABLE a (b)"))),
    Fake("library", tries(lambda rest: ctypes.CDLL(rest))),
    Fake("times", tries(lambda rest: os.utime(rest, (0, 0)))),
    Fake("many", many),
    Fake("wide", wide),
    Fake("outside", lambda rest: Report([Found("secret", "low", 1, "far", 5, 5000)])),
    Fake("strange", lambda rest: Report([Found("verdict", "allow", 7, "")])),
    Fake("half", lambda rest: Report([Found("secret", "low", 1, "half \ud800")])),
    Fake("endless", lambda rest: Report([Found("secret", "low", 1, "x" * (20 << 20))])),
    Fake("nonsense", lambda rest: None),
    Fake("secrets", lambda rest: Report([Found("secret", "low", 1, repr(
        sorted(name for name in os.environ if name.startswith("PHAROS_"))))])),
)  # fmt: skip


def load():
    if "--broken" in sys.argv:
        raise Hacked("cannot load")
    if "--slow" in sys.argv:
        time.sleep(1.5)
    return FAKES


if __name__ == "__main__":
    main(load)
