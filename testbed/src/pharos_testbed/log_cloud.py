"""A pretend vendor that only gives log files, for ChatGPT Enterprise.

It is built from the public reference of the vendor (docs/connectors.md, section 10), and nothing
here was captured. It only ever runs on this machine.
"""

import hashlib
import json
import re
import secrets
import threading
import uuid
from collections.abc import Iterator
from contextlib import contextmanager
from datetime import UTC, datetime, timedelta
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any
from urllib.parse import parse_qs, urlsplit

from .vendor_cloud import Somebody, Wrong

WORKSPACE = "22222222-2222-2222-2222-222222222222"
KEPT = timedelta(days=30)
KINDS = ("CONVERSATION_MESSAGE", "APP_LOG", "CODEX_LOG")


def stamp(at: datetime) -> str:
    """Write a time as the vendor does, with six digits after the second."""
    return at.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%S.%fZ")


def _record(kind: str, person: Somebody | None, at: datetime, **more: Any) -> dict[str, Any]:
    actor: dict[str, Any] = {"type": "API_KEY", "redacted_id": "abc...wxyz"}
    if person:
        actor = {"type": "ACCOUNT_USER", "user_id": person.id, "user_email": person.email}
    return {
        "event_id": str(uuid.uuid4()),
        "type": kind,
        "timestamp": stamp(at),
        "principal": {"id": WORKSPACE, "type": "CHATGPT_WORKSPACE"},
        "actor": actor,
    } | more


def says(
    person: Somebody | None,
    chat: str,
    text: str,
    at: datetime,
    files: tuple[str, ...] = (),
    **more: Any,
) -> dict[str, Any]:
    """Return a message of a person."""
    message = {
        "id": "msg-" + secrets.token_hex(8),
        "created_at": stamp(at),
        "author": {"type": "user", "client_type": "desktop_web"},
        "content": {"type": "text", "value": text},
    }
    if files:
        message["files"] = [{"id": f"file-{secrets.token_hex(4)}", "name": one} for one in files]
    about = {"id": chat, "title": "A chat", "mode": "chat", "is_temporary_chat": False}
    return _record(KINDS[0], person, at, message=message | more, conversation=about)


def answers(
    person: Somebody | None, chat: str, text: str, at: datetime, *tools: str
) -> dict[str, Any]:
    """Return an answer of the model."""
    author = {"type": "assistant", "model": "gpt-5-2-pro", "tools_used": list(tools)}
    return says(person, chat, text, at, author=author)


def app(
    person: Somebody | None, chat: str | None, name: str, at: datetime, **more: Any
) -> dict[str, Any]:
    """Return a request to an app (input=...) or its answer (output=...)."""
    about = {"app_id": f"conn-{name}", "app_name": name, "app_type": "SERVICE"}
    kind = "request" if "input" in more else "response"
    about |= {"conversation_id": chat, "log_type": kind}
    return _record(KINDS[1], person, at, **about, **more)


def codex(person: Somebody | None, kind: str, at: datetime, **details: Any) -> dict[str, Any]:
    """Return something that Codex did."""
    about = {"event_type": kind, "client_id": "CODEX_WEB", "workspace_id": WORKSPACE}
    return _record(KINDS[2], person, at, **about, event_details={"detail_type": kind} | details)


class LogCloud:
    """The list of files, and the host where they are."""

    def __init__(self, key: str) -> None:
        self.key = key
        self.files: list[dict[str, Any]] = []
        self.data: dict[str, bytes] = {}
        self.problems: list[Wrong] = []  # the next requests get these
        self.broken: set[str] = set()  # files that come with something missing
        self.asked: list[tuple[str, dict[str, list[str]]]] = []
        self.most = 100  # files on one page, whatever was asked for
        self.files_at = "https://files.example.net"
        self.now = lambda: datetime.now(UTC)
        self._signed: dict[str, str] = {}
        self._turn = threading.Lock()

    def add(self, *records: dict[str, Any], end: datetime | None = None) -> str:
        """Write one file with records of one kind, and return its ID."""
        kind = records[0]["type"]
        data = b"".join(json.dumps(one).encode() + b"\n" for one in records)
        return self.add_data(kind, data, end)

    def add_data(self, kind: str, data: bytes, end: datetime | None = None) -> str:
        """Write one file with any content, and return its ID."""
        name = "log_" + secrets.token_hex(12)
        self.data[name] = data
        self.files.append(
            {
                "id": name,
                "event_type": kind,
                "end_time": stamp(end or self.now()),
                "file_name": f"{kind}-{name}.jsonl",
                "file_size": len(data),
                "file_sha256": hashlib.sha256(data).hexdigest(),
            }
        )
        return name

    def answer(self, target: str, headers: dict[str, str]) -> tuple[int, dict[str, str], bytes]:
        """Answer one GET: the status, the headers and the body."""
        parts = urlsplit(target)
        query = parse_qs(parts.query, keep_blank_values=True)
        with self._turn:
            self.asked.append((parts.path, query))
            try:
                if parts.path.startswith("/signed/"):
                    return 200, {}, self._file(parts.path.removeprefix("/signed/"), headers)
                if self.problems:
                    raise self.problems.pop(0)
                if headers.get("authorization") != f"Bearer {self.key}":
                    raise Wrong(401)
                return self._find(parts.path, query)
            except Wrong as problem:
                return problem.status, problem.headers, b'{"detail": "This is a pretend error."}'

    def _file(self, token: str, headers: dict[str, str]) -> bytes:
        name = self._signed.pop(token, None)
        if name is None or "authorization" in headers:  # the key may not go to this host
            raise Wrong(403)
        data = self.data[name]
        return data[:-1] if name in self.broken else data

    def _find(self, path: str, query: dict[str, list[str]]) -> tuple[int, dict[str, str], bytes]:
        place = re.fullmatch(f"/v1/compliance/workspaces/{WORKSPACE}/logs(?:/([^/]+))?", path)
        if not place:
            raise Wrong(404)
        kept = stamp(self.now() - KEPT)
        there = [one for one in self.files if one["end_time"] > kept]
        if name := place[1]:
            if name not in [one["id"] for one in there]:
                raise Wrong(404)
            token = secrets.token_urlsafe(24)
            self._signed[token] = name
            return 307, {"Location": f"{self.files_at}/signed/{token}"}, b""
        try:
            kinds, after = query["event_type"], datetime.fromisoformat(query["after"][0])
            limit = min(int(query.get("limit", ["100"])[0]), self.most)
        except (KeyError, ValueError):
            raise Wrong(400) from None
        found = [one for one in there if one["event_type"] in kinds]
        found = [one for one in found if datetime.fromisoformat(one["end_time"]) > after]
        found.sort(key=lambda one: one["end_time"])
        page = found[:limit]
        last = page[-1]["end_time"] if page else None
        body = {"data": page, "has_more": len(found) > limit, "last_end_time": last}
        return 200, {"Content-Type": "application/json"}, json.dumps(body).encode()

    @contextmanager
    def serve(self) -> Iterator[str]:
        """Answer on this machine, and give the address."""
        cloud = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self) -> None:  # noqa: N802 - the name is given
                status, headers, body = cloud.answer(
                    self.path, {name.lower(): value for name, value in self.headers.items()}
                )
                self.send_response(status)
                for name, value in headers.items():
                    self.send_header(name, value)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *_: Any) -> None:
                pass

        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.files_at = f"http://127.0.0.1:{server.server_address[1]}"
        try:
            yield self.files_at
        finally:
            server.shutdown()
            server.server_close()
