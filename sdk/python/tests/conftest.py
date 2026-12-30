"""Every test talks to a real edge that runs in a pretend home folder."""

import json
import os
import socket
import subprocess
import sys
from pathlib import Path

import pytest
from jsonschema import Draft202012Validator
from referencing import Registry
from referencing.jsonschema import DRAFT202012

from pharos_guard import Guard, _edge, _guard
from pharos_guard._edge import Edge

ROOT = Path(__file__).parents[3]


class Machine:
    """A pretend home folder with its own edge."""

    def __init__(self, program: Path, home: Path, prepare=None) -> None:
        self.program, self.home, self.folder = program, home, home / ".pharos"
        self.edge: subprocess.Popen | None = None
        self.start()  # the first start makes the folder
        self.stop()
        with socket.create_server(("127.0.0.1", 0)) as free:
            port = free.getsockname()[1]
        settings = self.folder / "settings.json"
        text = settings.read_text(encoding="utf-8")
        assert "47600" in text
        settings.write_text(text.replace("47600", str(port), 1), encoding="utf-8")
        if prepare:
            prepare(self)
        self.start(must=True)

    def env(self) -> dict[str, str]:
        """Return the environment in which the test build uses this home folder."""
        home = str(self.home)
        return {
            **os.environ,
            "PHAROS_TEST_RUN_AS_PROGRAM": "1",
            "PHAROS_TEST_HOME": home,
            "HOME": home,
            "USERPROFILE": home,
            "CLAUDE_CONFIG_DIR": "",
            "CODEX_HOME": "",
            "AI_AGENT": "",
        }

    def start(self, must: bool = False) -> None:
        self.edge = subprocess.Popen(  # noqa: S603 - the test build of this project
            [self.program, "run"],
            env=self.env(),
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            text=True,
        )
        line = self.edge.stdout.readline()
        assert not must or line.startswith("Pharos is running"), line

    def stop(self) -> None:
        self.edge.kill()
        self.edge.wait(30)
        self.edge.stdout.close()

    def guard(self, **options) -> Guard:
        return Guard(folder=self.folder, **options)


@pytest.fixture(scope="session")
def program(tmp_path_factory):
    path = tmp_path_factory.mktemp("bin") / ("edge.exe" if sys.platform == "win32" else "edge")
    # A normal build would use the real home folder.
    command = ["go", "test", "-c", "-o", str(path), "./cmd/pharos-edge"]
    subprocess.run(command, cwd=ROOT / "guard", check=True, timeout=300)  # noqa: S603
    return path


@pytest.fixture(scope="session")
def machine(program, tmp_path_factory):
    made = Machine(program, tmp_path_factory.mktemp("home"))
    yield made
    made.stop()


@pytest.fixture
def stopped(program, tmp_path):
    """Return a machine whose edge has ended."""
    made = Machine(program, tmp_path)
    made.stop()
    return made


SCHEMAS = [
    json.loads(path.read_text(encoding="utf-8"))
    for path in (ROOT / "contracts/schemas").glob("*.schema.json")
]
REGISTRY = Registry().with_resources((s["$id"], DRAFT202012.create_resource(s)) for s in SCHEMAS)
ACTION = Draft202012Validator(
    next(s for s in SCHEMAS if s["$id"].endswith("action.schema.json")), registry=REGISTRY
)


@pytest.fixture(autouse=True)
def program_session(monkeypatch):
    """Give each test its own program."""
    monkeypatch.setattr(_guard, "program", _guard.Program())


@pytest.fixture(autouse=True)
def patient(monkeypatch):
    """Wait longer than a person would, because other tests can keep the disk busy."""
    monkeypatch.setattr(_edge, "_TIME", 60.0)


@pytest.fixture(autouse=True)
def sent(monkeypatch):
    """Check each message against the schema, and return all messages with their verdicts."""
    real, messages = Edge.ask, []

    def ask(edge, action):
        entry = [action, None]
        messages.append(entry)
        try:
            entry[1] = real(edge, action)
        except _edge.EdgeError as problem:  # pytest shows this when the test fails
            print(f"the edge gave no verdict: {problem!r}, because of {problem.__cause__!r}")
            raise
        finally:
            seen = json.loads(json.dumps(action))
            if not seen["actor"]["device_id"]:  # there was no edge to ask for it
                seen["actor"]["device_id"] = "dev_01MAH2YB0J39QWKKYNK6XMD5GS"
            ACTION.validate(seen)
        return entry[1]

    monkeypatch.setattr(Edge, "ask", ask)
    return messages
