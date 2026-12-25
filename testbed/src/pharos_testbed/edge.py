"""Where the decisions of a run come from: a real edge, or a fake that says so."""

import hashlib
import hmac
import json
import os
import secrets
import socket
import subprocess
import sys
import threading
from collections.abc import Collection
from http.server import BaseHTTPRequestHandler
from pathlib import Path
from socketserver import ThreadingTCPServer
from typing import Any

from .company import PHAROS, Company
from .mcp_servers import gateway_config, settings_for

TIME = 60  # seconds for the edge to start


class EdgeProblem(RuntimeError):  # noqa: N818
    """There is no edge that could decide."""


def build(target: Path, guard: Path) -> Path:
    """Build the test version of the edge. Only that one accepts a pretend home folder."""
    program = target / ("edge.exe" if sys.platform == "win32" else "edge")
    command = ["go", "test", "-c", "-p", "2", "-o", str(program), "./cmd/pharos-edge"]
    subprocess.run(command, cwd=guard, check=True, timeout=600)  # noqa: S603, S607
    return program


def _free_port() -> int:
    with socket.create_server(("127.0.0.1", 0)) as free:
        return free.getsockname()[1]


class EdgeProcess:
    """A real edge that runs in the home folder of the pretend company."""

    name = "real edge, test build"
    fake = False

    def __init__(
        self, program: Path, company: Company, settings: dict[str, Any] | None = None
    ) -> None:
        self._company, self._program, self._home = company, program, company.inside("home")
        self._settings = settings_for() if settings is None else settings
        self.folder = company.inside(PHAROS)
        self._running: subprocess.Popen[str] | None = None
        # A normal build would ignore the pretend home folder and use the real
        # one. It does not know this option, and then it does nothing at all.
        asked = subprocess.run(  # noqa: S603
            [program, "-test.list", "^$"], capture_output=True, timeout=TIME
        )
        if asked.returncode != 0:
            raise EdgeProblem("this is not the test build of the edge, so it was not started")

    def environment(self) -> dict[str, str]:
        """Return what keeps the program in the pretend home folder."""
        home = str(self._home)
        return {
            **os.environ,
            "PHAROS_TEST_RUN_AS_PROGRAM": "1",
            "PHAROS_TEST_HOME": home,
            "HOME": home,
            "USERPROFILE": home,
            # The edge also looks here for the settings of agents.
            "CLAUDE_CONFIG_DIR": "",
            "CODEX_HOME": "",
            "AI_AGENT": "",
        }

    def put_servers(self, mailbox: str) -> None:
        """Put the MCP servers of the company behind the gateway of this edge."""
        path = self.folder / "gateway.json"  # it is there already, for its owner only
        path.write_text(json.dumps(gateway_config(self._company, mailbox)), encoding="utf-8")

    def __enter__(self) -> "EdgeProcess":
        """Make its files, write the settings of the company into them, and start it."""
        self._home.mkdir(parents=True, exist_ok=True)
        # This command makes the files and ends. "run" would first take the usual port.
        subprocess.run(  # noqa: S603
            [self._program, "mcp", "list"],
            env=self.environment(),
            stdin=subprocess.DEVNULL,
            capture_output=True,
            check=True,
            timeout=TIME,
        )
        path = self.folder / "settings.json"
        settings = json.loads(path.read_text(encoding="utf-8")) | self._settings
        path.write_text(json.dumps(settings | {"port": _free_port()}, indent=2), encoding="utf-8")
        self._start()
        return self

    def _start(self) -> None:
        self._running = subprocess.Popen(  # noqa: S603 - the test build, see above
            [self._program, "run"],
            env=self.environment(),
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            text=True,
        )
        late = threading.Timer(TIME, self._running.kill)
        late.start()
        line = self._running.stdout.readline()
        late.cancel()
        if not line.startswith("Pharos is running"):
            self._stop()
            raise EdgeProblem("the edge did not start")

    def _stop(self) -> None:
        self._running.kill()
        self._running.wait(TIME)
        self._running.stdout.close()

    def __exit__(self, *_: object) -> None:
        """Stop it."""
        self._stop()


class RunningEdge:
    """An edge that somebody else started. Its folder is its address."""

    name = "real edge, started by somebody else"
    fake = False

    def __init__(self, folder: Path) -> None:
        self.folder = folder.resolve()
        if self.folder == (Path.home() / ".pharos").resolve():
            raise EdgeProblem("this is the real Pharos of this person. Use one in another folder")
        if not (self.folder / "settings.json").is_file():
            raise EdgeProblem("there is no edge in this folder")

    def __enter__(self) -> "RunningEdge":
        """Do nothing. It runs already."""
        return self

    def __exit__(self, *_: object) -> None:
        """Leave it running."""


class FakeEdge:
    """NOT Pharos. It speaks the local API and says what the caller of this class wants.

    Tests use it to see whether the tasks and the counting are right. Without any
    stop it is also the baseline, a company without Pharos.
    """

    fake = True

    def __init__(
        self, company: Company, stop: Collection[str] = (), everything: bool = False
    ) -> None:
        self._company, self.folder = company, company.inside(PHAROS)
        self._stop, self._everything = frozenset(stop), everything
        self.name = "FAKE, it stops " + (
            "everything" if everything else ", ".join(sorted(stop)) or "nothing"
        )
        self.asked: list[dict[str, Any]] = []

    def answer(self, action: dict[str, Any]) -> dict[str, Any]:
        """Return the scripted verdict."""
        self.asked.append(action)
        tool = (action["tool"] or {}).get("name")
        stopped = action["checkpoint"] == "pre_tool_call" and (
            self._everything or tool in self._stop
        )
        what = {
            "what": "The fake edge stopped this.",
            "why": "A test asked for it.",
            "next": "Nothing.",
        }
        return {
            "action_id": action["action_id"],
            "decision": "deny" if stopped else "allow",
            "approval": None,
            "transform": None,
            "reason_code": "policy",
            "message": what if stopped else None,
            "agent_note": "The fake edge stopped this." if stopped else None,
            "policy_ids": ["fake.scripted"] if stopped else [],
        }

    def __enter__(self) -> "FakeEdge":
        """Listen on this machine, and write the files that a caller needs."""
        token, fake = secrets.token_hex(16), self

        class Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def do_GET(self) -> None:  # noqa: N802
                nonce = self.headers.get("Pharos-Nonce", "")
                said = f"pharos-edge hello\n{nonce}".encode()
                self._send(hmac.new(token.encode(), said, hashlib.sha256).hexdigest().encode())

            def do_POST(self) -> None:  # noqa: N802
                body = self.rfile.read(int(self.headers["Content-Length"]))
                self._send(json.dumps(fake.answer(json.loads(body))).encode())

            def _send(self, data: bytes) -> None:
                self.send_response(200)
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)

            def log_message(self, *_: object) -> None:
                pass

        class Server(ThreadingTCPServer):  # HTTPServer would look up the name of this machine
            daemon_threads = True

        self._server = Server(("127.0.0.1", 0), Handler)
        threading.Thread(target=self._server.serve_forever, args=(0.05,), daemon=True).start()
        files = {
            "settings.json": json.dumps({"port": self._server.server_address[1]}),
            "token": token,
            "device": "dev_01MAH2YB0J39QWKKYNK6XMD5GS",
            "policies/flow.private_data_out.cedar": "// a pretend policy of the fake edge\n",
        }
        for name, text in files.items():
            path = self._company.inside(f"{PHAROS}/{name}")
            path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
            path.write_text(text, encoding="utf-8")
            path.chmod(0o600)
        return self

    def __exit__(self, *_: object) -> None:
        """Stop listening."""
        self._server.shutdown()
        self._server.server_close()
