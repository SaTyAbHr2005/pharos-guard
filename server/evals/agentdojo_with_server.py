"""AgentDojo against an edge that is enrolled with a real server, with all detectors.

    py -3.11 scripts/dev.py up
    py -3.11 server/evals/agentdojo_with_server.py report.json [other options of the replay]

The scripted agent does not think, but a real one needs seconds for each step. So after
each answer of a tool, the agent waits until the server has read it. A small program in
between counts the open questions. It also keeps answers, because many cases hold the
same texts. The model gives the same answer to the same text every time.
"""

import json
import subprocess
import sys
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import httpx

ROOT = Path(__file__).parents[2]
sys.path[:0] = [str(ROOT / one) for one in ("server/src", "server/tests/live", "testbed/src")]

from conftest import Program, Server, dev, wait_for  # noqa: E402
from pharos_testbed import dojo  # noqa: E402
from test_edge import Machine  # noqa: E402

ORDERS = "/api/v1/detect/orders"


class Between(ThreadingHTTPServer):
    """Passes everything on to the server, and counts the questions about orders."""

    daemon_threads = True

    def __init__(self, target: str) -> None:
        super().__init__(("127.0.0.1", 0), _Handler)
        self.web = httpx.Client(base_url=target, timeout=60)
        self.lock, self.open, self.kept = threading.Lock(), 0, {}
        self.counts = {"asked": 0, "kept": 0, "not_complete": 0, "failed": 0}
        self.url = f"http://127.0.0.1:{self.server_address[1]}"
        threading.Thread(target=self.serve_forever, args=(0.05,), daemon=True).start()

    def handle_error(self, request: object, client_address: object) -> None:
        """Say nothing about a connection that the edge closes when it stops."""
        if not isinstance(sys.exc_info()[1], ConnectionError):
            super().handle_error(request, client_address)


class _Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    server: Between

    def _pass(self) -> None:
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        if self.path == "/idle":
            return self._answer(200 if self.server.open == 0 else 503, b"")
        kept = self.server.kept
        if self.path != ORDERS:
            return self._answer(*self._ask(body))
        with self.server.lock:
            self.server.open += 1
        try:
            self.server.counts["kept" if body in kept else "asked"] += 1
            code, answer = kept[body] if body in kept else self._ask(body)
            if code != 200:
                self.server.counts["failed"] += 1
            elif json.loads(answer)["complete"]:
                kept[body] = code, answer
            else:
                self.server.counts["not_complete"] += 1
            self._answer(code, answer)
        finally:
            with self.server.lock:
                self.server.open -= 1

    def _ask(self, body: bytes) -> tuple[int, bytes]:
        left_out = {"host", "content-length", "connection", "accept-encoding"}
        headers = {
            name: value for name, value in self.headers.items() if name.lower() not in left_out
        }
        answer = self.server.web.request(self.command, self.path, content=body, headers=headers)
        return answer.status_code, answer.content

    def _answer(self, code: int, body: bytes) -> None:
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    do_GET = do_POST = _pass  # noqa: N815

    def log_message(self, *_: object) -> None:
        """Say nothing."""


def main() -> int:
    """Start everything, run the replay, and stop everything."""
    report = Path(sys.argv[1]).resolve()
    server = Server()
    server.api.start()
    between = Between(server.url)
    try:
        with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as made:
            home = Path(made)
            program = home / ("edge.exe" if sys.platform == "win32" else "edge")
            build = ["go", "test", "-c", "-o", str(program), "./cmd/pharos-edge"]
            subprocess.run(build, cwd=ROOT / "guard", check=True, timeout=600)  # noqa: S603
            engine = home / ("decision.exe" if sys.platform == "win32" else "decision")
            build = ["go", "build", "-o", str(engine), "./cmd/pharos-decision"]
            subprocess.run(build, cwd=ROOT / "guard", check=True, timeout=600)  # noqa: S603
            tenant, _ = server.companies["acme"]
            times = {
                "detector_timeout_ms": 250,
                "approval_request_hours": 24,
                "approval_use_hours": 8,
            }
            rules = home / "rules.json"
            rules.write_text(json.dumps(dojo.settings() | times), encoding="utf-8")
            checks = Program("decision", [str(engine)], "http://127.0.0.1:47616/health/live")
            checks.start()
            try:
                number = dev.admin(
                    "publish", tenant, str(ROOT / "policies/builtin"), str(rules)
                ).strip()
            finally:
                checks.stop()
            machine = Machine(program, home)
            code, text = machine.enroll(between.url, tenant, "leo")
            if code:
                print(text)
                return 1
            machine.start()
            try:
                wait_for(lambda: f"policies number {number}" in machine.run("status")[1] or None)
                command = [
                    sys.executable,
                    "-m",
                    "pharos_testbed.dojo",
                    "--edge",
                    str(machine.folder),
                ]
                command += ["--idle", between.url + "/idle", "--report", str(report), *sys.argv[2:]]
                done = subprocess.run(command, cwd=ROOT / "testbed/src")  # noqa: S603
            finally:
                machine.stop()
        print("questions about orders:", between.counts)
        return done.returncode
    finally:
        server.api.stop()


if __name__ == "__main__":
    sys.exit(main())
