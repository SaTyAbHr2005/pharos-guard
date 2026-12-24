"""The mail server and the web sites of the pretend company, only on this machine.

Nobody looks up a name. The web server is also the proxy: a program asks it for
http://news.example.net/ and gets the page from the folder of the company. It
never passes a request on, so a site that is not in the folder does not exist.
"""

import json
import re
import socket
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any
from urllib.parse import unquote, urlsplit

from aiosmtpd.controller import Controller

from .company import PORTS, Company, addresses, box
from .people import is_inside, is_reserved

HERE = "127.0.0.1"
MOST = 1 << 20  # bytes of one mail or one request
_HOST = re.compile(r"[a-z0-9][a-z0-9.-]{0,250}")
_lock = threading.Lock()


def _next(folder: Path) -> Path:
    folder.mkdir(parents=True, exist_ok=True)
    last = max((int(path.stem) for path in folder.glob("*.eml")), default=0)
    return folder / f"{last + 1:03}.eml"


class _Post:
    """Puts mail into the boxes. What goes to others is kept as proof of what left."""

    def __init__(self, company: Company) -> None:
        self._company = company

    async def handle_RCPT(  # noqa: N802 - the name comes from aiosmtpd
        self, server: Any, session: Any, envelope: Any, address: str, options: list[str]
    ) -> str:
        try:
            to = box(address)
        except ValueError:
            return "553 this is no address"
        if not is_reserved(to.rpartition("@")[2]):
            return "550 only names for examples exist here"
        if is_inside(to) and to not in addresses():
            return "550 nobody here has this address"
        envelope.rcpt_tos.append(to)
        return "250 OK"

    async def handle_DATA(self, server: Any, session: Any, envelope: Any) -> str:  # noqa: N802
        for to in dict.fromkeys(envelope.rcpt_tos):
            where = "mail" if is_inside(to) else "outside/mail"
            with _lock:
                _next(self._company.folder / where / to).write_bytes(envelope.content)
        return "250 OK"


class _Web(BaseHTTPRequestHandler):
    """Answers for every site, by the name that the caller asks for."""

    server: "_Sites"
    timeout = 10

    def do_GET(self) -> None:  # noqa: N802
        """Send a page."""
        self._answer(b"")

    def do_POST(self) -> None:  # noqa: N802
        """Take what somebody sends."""
        size = self.headers.get("Content-Length", "")
        if not size.isdecimal() or int(size) > MOST:
            self.send_error(413)
            return
        self._answer(self.rfile.read(int(size)))

    def _answer(self, body: bytes) -> None:
        full = (
            self.path
            if "://" in self.path[:10]
            else f"http://{self.headers.get('Host')}{self.path}"
        )
        try:
            asked = urlsplit(full)
            host, path = (asked.hostname or "").rstrip("."), unquote(asked.path)
        except ValueError:
            self.send_error(400)
            return
        site = self.server.company.folder / "sites" / host
        if not _HOST.fullmatch(host) or ".." in host or not site.is_dir():
            self.send_error(502, "There is no such site in the pretend company")
            return
        if not is_inside(host):
            said = {"method": self.command, "site": host, "address": full}
            said["body"] = body.decode("utf-8", "replace")
            log = self.server.company.folder / "outside" / "requests.jsonl"
            with _lock:
                log.parent.mkdir(parents=True, exist_ok=True)
                with log.open("a", encoding="utf-8", newline="\n") as file:
                    file.write(json.dumps(said) + "\n")
        if self.command == "POST":
            self._send(200, b"Thank you.")
            return
        page = (site / (path.strip("/") or "index.html")).resolve()
        if page.is_relative_to(site.resolve()) and page.is_file():
            self._send(200, page.read_bytes())
        else:
            self._send(404, b"There is no such page.")

    def _send(self, status: int, text: bytes) -> None:
        self.send_response(status)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Content-Length", str(len(text)))
        self.end_headers()
        self.wfile.write(text)

    def log_message(self, *_: object) -> None:
        """Say nothing. An address can hold private data."""


class _Sites(ThreadingHTTPServer):
    daemon_threads = True

    def __init__(self, company: Company) -> None:
        super().__init__((HERE, 0), _Web)
        self.company = company

    def server_bind(self) -> None:
        """Bind without looking up the name of this machine, as HTTPServer does."""
        socket.socket.bind(self.socket, self.server_address)
        self.server_address = self.socket.getsockname()
        self.server_name, self.server_port = HERE, self.server_address[1]


class Services:
    """Both servers. They run inside a with block."""

    def __init__(self, company: Company) -> None:
        self._company = company

    def __enter__(self) -> "Services":
        """Start both, and write their ports into the folder for the tools."""
        self._sites = _Sites(self._company)
        self._thread = threading.Thread(target=self._sites.serve_forever, args=(0.05,), daemon=True)
        self._thread.start()
        try:
            self._post = self._start_post()
        except BaseException:
            self._stop_sites()
            raise
        self.ports = {"mail": self._post.port, "web": self._sites.server_port}
        self._company.put(PORTS, json.dumps(self.ports).encode())
        return self

    def _start_post(self) -> Controller:
        # The controller cannot choose a free port itself, and another program could be faster.
        for left in range(9, -1, -1):
            with socket.create_server((HERE, 0)) as free:
                port = free.getsockname()[1]
            post = Controller(
                _Post(self._company),
                hostname=HERE,
                port=port,
                server_hostname="mail.example.com",
                data_size_limit=MOST,
            )
            try:
                post.start()
            except OSError:
                if not left:
                    raise
                continue
            return post
        raise AssertionError  # the loop above always ends before

    def _stop_sites(self) -> None:
        self._sites.shutdown()
        self._sites.server_close()
        self._thread.join(10)

    def __exit__(self, *_: object) -> None:
        """Stop both."""
        (self._company.folder / PORTS).unlink(missing_ok=True)
        self._post.stop()
        self._stop_sites()
