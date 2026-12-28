"""A pretend vendor cloud, for Claude apps for Enterprise.

It is built from the documents of the vendor (docs/connectors.md, section 7), and nothing here was
captured. `Cloud` makes and signs the requests of the hook, and `Records` is a pretend Compliance
API. Both only ever run on this machine.
"""

import base64
import hashlib
import hmac
import json
import re
import secrets
import threading
import time
import urllib.error
import urllib.request
from collections.abc import Iterator
from contextlib import contextmanager
from dataclasses import dataclass, field, replace
from datetime import UTC, datetime, timedelta
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any
from urllib.parse import parse_qs, urlsplit

from .loopback import is_local

ORGANIZATION = "11111111-1111-1111-1111-111111111111"
VERSION = "2026-10-21"
_REFERENCE = re.compile(r"[A-Za-z0-9._:/-]{1,50}")
_MAX_REASON = 500
_MAX_ANSWER = 64 << 10


def new_secret() -> str:
    """Return a signing secret as the vendor writes it."""
    return "whsec_" + base64.b64encode(secrets.token_bytes(32)).decode()


def _key(secret: str) -> bytes:
    return base64.b64decode(secret.removeprefix("whsec_"))


# The hook


@dataclass(frozen=True)
class Somebody:
    """An account at the vendor."""

    id: str | None
    email: str | None = None
    groups: tuple[str, ...] | None = None

    def actor(self) -> dict[str, Any]:
        """Return the person as a request names them."""
        groups = None if self.groups is None else [{"name": one} for one in self.groups]
        return {
            "type": "user",
            "id": self.id,
            "email_address": self.email,
            "groups": groups,
        }


@dataclass(frozen=True)
class Request:
    """One signed request. Sending it again is a repeated one."""

    body: bytes
    id: str
    at: int
    signatures: tuple[str, ...]

    @property
    def headers(self) -> dict[str, str]:
        """Return the headers of the vendor."""
        return {
            "Content-Type": "application/json",
            "User-Agent": "anthropic-dlp/1",
            "webhook-id": self.id,
            "webhook-timestamp": str(self.at),
            "webhook-signature": " ".join(self.signatures),
        }

    def forged(self) -> "Request":
        """Return the same with a body that nobody has signed."""
        return replace(self, body=self.body.replace(b'"metadata"', b'"metadatA"', 1))


@dataclass(frozen=True)
class Answer:
    """What came back. Everything but a right answer is a failure for the vendor."""

    status: int
    action: str | None  # allow, deny, or None for a failure
    reason: str | None = None
    reference: str | None = None


@dataclass
class Conversation:
    """A conversation that grows. Each prompt sends all of it."""

    person: Somebody
    session_id: str | None = field(default_factory=lambda: "conv_" + secrets.token_hex(12))
    application: str = "claude-ai"
    client: str | None = "web"
    messages: list[dict[str, Any]] = field(default_factory=list)

    def _add(self, role: str, *blocks: dict[str, Any]) -> "Conversation":
        self.messages.append({"role": role, "content": list(blocks)})
        return self

    def says(self, text: str, *attachments: tuple[str, str]) -> "Conversation":
        """Let the person write something, with files that have a name and a text."""
        files = [
            {
                "type": "attachment",
                "file_name": name,
                "media_type": "text/plain",
                "size_bytes": len(content.encode()),
                "text": content,
            }
            for name, content in attachments
        ]
        return self._add("user", {"type": "text", "text": text}, *files)

    def answers(self, text: str) -> "Conversation":
        """Let the model answer."""
        return self._add("assistant", {"type": "text", "text": text})

    def calls(self, *calls: dict[str, Any]) -> "Conversation":
        """Let the model call tools, all at once."""
        return self._add("assistant", *calls)

    def result(self, call: dict[str, Any], text: str, is_error: bool = False) -> "Conversation":
        """Give the answer of a tool back to the model."""
        return self._add(
            "user",
            {
                "type": "tool_result",
                "tool_use_id": call["id"],
                "tool_name": call["tool_name"],
                "content": text,
                "is_error": is_error,
            },
        )

    def edit(self, place: int, text: str) -> "Conversation":
        """Change an earlier message of the person. What came after it is gone."""
        del self.messages[place:]
        return self.says(text)

    def take_back(self) -> "Conversation":
        """Remove the last message."""
        self.messages.pop()
        return self


def call(name: str, tool_input: dict[str, Any], **info: Any) -> dict[str, Any]:
    """Return a tool call. info says who runs the tool, as `tool_info` of the vendor."""
    known = {
        "type": "application",
        "tool_type": None,
        "toolset_name": None,
        "origin": None,
        "verified_origin": False,
    }
    return {
        "type": "tool_use",
        "id": "toolu_" + secrets.token_hex(12),
        "tool_name": name,
        "input": tool_input,
        "tool_info": known | info,
    }


class Cloud:
    """The side of the vendor. address is the page of one company at pharos-decision."""

    def __init__(
        self,
        secret: str,
        address: str = "",
        organization: str | None = ORGANIZATION,
        more_headers: dict[str, str] | None = None,
    ) -> None:
        if address and not is_local(urlsplit(address).hostname):
            raise ValueError("the pretend cloud only talks to this machine")
        self.secrets, self.address = [secret], address
        self.organization, self.more_headers = organization, more_headers or {}

    def prompt(self, about: Conversation, **how: Any) -> Request:
        """Ask before a model call. The whole conversation goes along."""
        messages = [
            {
                "role": one["role"],
                "content": [
                    {k: v for k, v in block.items() if k != "tool_info"} for block in one["content"]
                ],
            }
            for one in about.messages
        ]
        return self._request("prompt", about, {"messages": messages}, **how)

    def tool_call(self, about: Conversation, **how: Any) -> Request:
        """Ask before the calls of the last message run."""
        return self._request("tool_call", about, {"messages": about.messages[-1:]}, **how)

    def file(
        self,
        about: Conversation,
        name: str,
        content: bytes | None = None,
        labels: dict[str, Any] | None = None,
        media_type: str = "text/plain",
        **how: Any,
    ) -> Request:
        """Ask before an upload is stored. Without content the vendor says that it was not sent."""
        # docs/connectors.md does not say which reasons there are, so this one is made up.
        sent = (
            {"type": "not_sent", "reason": "made_up"}
            if content is None
            else {"type": "base64", "data": base64.b64encode(content).decode()}
        )
        found = {
            "file_name": name,
            "media_type": media_type,
            "size_bytes": None if content is None else len(content),
            "sensitivity_labels": labels or {"type": "found", "labels": []},
            "content": sent,
        }
        return self._request("file", about, {"file": found}, **how)

    def config_test(self, **how: Any) -> Request:
        """Do what the button "Test connection" does."""
        about = Conversation(Somebody(None), None, "config-test", None).says("Hello")
        return self.prompt(about, **how)

    def _request(self, kind: str, about: Conversation, more: dict[str, Any], **how: Any) -> Request:
        request_id = how.pop("request_id", None) or "req_" + secrets.token_hex(12)
        value = {
            "type": kind,
            "request_id": request_id,
            "tenant_id": self.organization,
            "actor": about.person.actor(),
            "source": {"application": about.application, "client": about.client},
            "session_id": about.session_id,
            "model": "a-model",
            "metadata": {},
            **more,
        }
        return self.sign(json.dumps(value).encode(), request_id, **how)

    def sign(self, body: bytes, request_id: str, late: float = 0) -> Request:
        """Sign a body with every secret. late is how many seconds ago that was."""
        at = int(time.time() - late)
        text = f"{request_id}.{at}.".encode() + body
        signatures = tuple(
            "v1," + base64.b64encode(hmac.digest(_key(one), text, hashlib.sha256)).decode()
            for one in self.secrets
        )
        return Request(body, request_id, at, signatures)

    def send(self, request: Request, wait: float = 10) -> Answer:
        """Send a request, and read the answer as strictly as the vendor does."""
        asked = urllib.request.Request(  # noqa: S310 - only this machine, see above
            self.address, request.body, {**request.headers, **self.more_headers}
        )
        # Without the settings of the system, no proxy gets the request.
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), _NoRedirect)
        try:
            with opener.open(asked, timeout=wait) as answer:
                return read_answer(answer.status, answer.read(_MAX_ANSWER + 1))
        except urllib.error.HTTPError as problem:
            with problem:
                return Answer(problem.code, None)


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *_: Any) -> None:
        return None


def read_answer(status: int, body: bytes) -> Answer:
    """Return what an answer means for the vendor."""
    failure = Answer(status, None)
    if status != 200 or len(body) > _MAX_ANSWER:
        return failure
    try:
        value = json.loads(body)
        action, reason = value["action"], value.get("deny_reason")
        reference = value.get("reference_id")
    except (ValueError, KeyError, TypeError, AttributeError):
        return failure
    if action not in ("allow", "deny"):
        return failure
    if reason is not None and (not isinstance(reason, str) or len(reason) > _MAX_REASON):
        return failure
    if reference is not None and not (
        isinstance(reference, str) and _REFERENCE.fullmatch(reference)
    ):
        return failure
    return Answer(status, action, reason, reference)


# The records


def stamp(moment: datetime) -> str:
    """Write a time as the Compliance API does."""
    return moment.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%S.%f") + "Z"


def _place(kind: str, value: Any) -> str:
    return base64.urlsafe_b64encode(json.dumps([kind, value]).encode()).decode()


class Wrong(Exception):  # noqa: N818 - it is an answer
    """The vendor refuses a request."""

    def __init__(self, status: int, **headers: str) -> None:
        super().__init__(status)
        self.status = status
        self.headers = {name.replace("_", "-"): value for name, value in headers.items()}


class Records:
    """A pretend Compliance API with pages, places, limits and errors."""

    def __init__(self, key: str) -> None:
        self.key = key
        self.chats: list[dict[str, Any]] = []
        self.sessions: dict[str, list[dict[str, Any]]] = {"local": [], "remote": []}
        self.messages: dict[str, list[dict[str, Any]]] = {}
        self.activities: list[dict[str, Any]] = []
        self.problems: list[Wrong] = []  # the next requests get these
        self.asked: list[tuple[str, dict[str, list[str]]]] = []
        self.most = 1000  # entries on one page, whatever was asked for
        self._turn = threading.Lock()

    def add_chat(self, person: Somebody | None, *messages: dict[str, Any], **more: Any) -> str:
        """Keep a chat and return its ID."""
        name = "claude_chat_" + secrets.token_hex(12)
        self.messages[name] = list(messages)
        at = messages[-1]["created_at"] if messages else stamp(datetime.now(UTC))
        chat = {
            "id": name,
            "name": "A chat",
            "created_at": messages[0]["created_at"] if messages else at,
            "updated_at": at,
            "deleted_at": None,
            "user": _user(person),
        }
        self.chats.append(chat | more)
        return name

    def add_session(
        self, kind: str, person: Somebody | None, *messages: dict[str, Any], **more: Any
    ) -> str:
        """Keep a session on a computer (local) or in the cloud (remote), and return its ID."""
        name = {"local": "clls_", "remote": "cse_"}[kind] + secrets.token_hex(12)
        self.messages[name] = list(messages)
        session = {
            "id": name,
            "user": _user(person),
            "product_surface": {"local": "claude_code", "remote": "cowork_remote"}[kind],
            "created_at": messages[0]["created_at"],
            "updated_at": messages[-1]["created_at"],
        }
        self.sessions[kind].append(session | more)
        return name

    def add_activity(self, kind: str, at: datetime | None = None, **more: Any) -> str:
        """Keep something that the vendor says about the hook, and return its ID."""
        name = "activity_" + secrets.token_hex(12)
        actor = {"type": "user_actor", "email_address": "somebody@example.com"}
        found = {"id": name, "type": kind, "created_at": stamp(at or datetime.now(UTC))}
        self.activities.append(found | {"actor": actor, "surface": "claude-ai"} | more)
        return name

    def answer(self, target: str, headers: dict[str, str]) -> tuple[int, dict[str, str], bytes]:
        """Answer one GET: the status, the headers and the body."""
        parts = urlsplit(target)
        query = parse_qs(parts.query, keep_blank_values=True)
        with self._turn:
            self.asked.append((parts.path, query))
            try:
                if self.problems:
                    raise self.problems.pop(0)
                if headers.get("x-api-key") != self.key:
                    raise Wrong(401)
                if headers.get("anthropic-version") != VERSION:
                    raise Wrong(400)
                found = self._find(parts.path.removeprefix("/v1/compliance"), query)
            except Wrong as problem:
                body = {"error": {"type": "an_error", "message": "This is a pretend error."}}
                return problem.status, problem.headers, json.dumps(body).encode()
        return 200, {}, json.dumps(found).encode()

    def _find(self, path: str, query: dict[str, list[str]]) -> dict[str, Any]:
        limit = min(int(query.get("limit", ["100"])[0]), self.most)
        if path == "/activities":
            return self._activities(query, limit)
        if path == "/apps/chats":
            return self._chats(query, limit)
        if found := re.fullmatch(r"/apps/chats/([^/]+)/messages", path):
            return self._chat(found[1], query, limit)
        if found := re.fullmatch(r"/apps/sessions/(local|remote)", path):
            return self._sessions(found[1], query, limit)
        if found := re.fullmatch(r"/apps/sessions/(local|remote)/([^/]+)/messages", path):
            if not any(one["id"] == found[2] for one in self.sessions[found[1]]):
                raise Wrong(404)
            messages = [_cut(one, query, "bytes") for one in self.messages[found[2]]]
            return _pages(messages, f"messages {found[2]}", query, limit)
        raise Wrong(404)

    def _activities(self, query: dict[str, list[str]], limit: int) -> dict[str, Any]:
        kinds = query.get("activity_types[]")
        order = sorted(self.activities, key=lambda one: (one["created_at"], one["id"]))[::-1]
        found = [one for one in order if not kinds or one["type"] in kinds]
        found = _in_time(found, "created_at", query)
        ids = [one["id"] for one in found]

        # A place is an activity here. It counts also when the filter leaves it out.
        def place(name: str) -> tuple[str, str]:
            for one in self.activities:
                if one["id"] == query[name][0]:
                    return one["created_at"], one["id"]
            raise Wrong(400)

        if "before_id" in query:  # what is newer, and of that the entries next to this place
            newer = [one for one in found if (one["created_at"], one["id"]) > place("before_id")]
            page, more = newer[-limit:], len(newer) > limit
        else:
            if "after_id" in query:
                found = [one for one in found if (one["created_at"], one["id"]) < place("after_id")]
            page, more = found[:limit], len(found) > limit
        ids = [one["id"] for one in page] or [None]
        return {"data": page, "has_more": more, "first_id": ids[0], "last_id": ids[-1]}

    def _chats(self, query: dict[str, list[str]], limit: int) -> dict[str, Any]:
        if query.get("order_by") != ["updated_at"]:
            raise Wrong(400)
        found = sorted(self.chats, key=lambda one: (one["updated_at"], one["id"]))
        found = _in_time(found, "updated_at", query)
        if "after_id" in query:
            place = _open(query["after_id"][0], "chats")
            found = [one for one in found if [one["updated_at"], one["id"]] > place]
        page = found[:limit]
        last = query.get("after_id", [None])[0]
        if page:
            last = _place("chats", [page[-1]["updated_at"], page[-1]["id"]])
        return {"data": page, "has_more": len(found) > limit, "first_id": last, "last_id": last}

    def _chat(self, name: str, query: dict[str, list[str]], limit: int) -> dict[str, Any]:
        for chat in self.chats:
            if chat["id"] == name:
                break
        else:
            raise Wrong(404)
        messages = [] if chat["deleted_at"] else self.messages[name]
        start = _open(query["after_id"][0], name) if "after_id" in query else 0
        end = start + limit
        return chat | {
            "chat_messages": [_cut(one, query, "chars") for one in messages[start:end]],
            "has_more": end < len(messages),
            "first_id": _place(name, start),
            "last_id": _place(name, end),
        }

    def _sessions(self, kind: str, query: dict[str, list[str]], limit: int) -> dict[str, Any]:
        found = _in_time(self.sessions[kind], "updated_at", query)
        if kind == "remote" and query.get("order_by") == ["updated_at"]:
            since = datetime.fromisoformat(query.get("updated_at.gte", ["2000-01-01T00:00:00Z"])[0])
            if "page" not in query and datetime.now(UTC) - since > timedelta(days=30):
                raise Wrong(400)
            found = sorted(found, key=lambda one: one["updated_at"])
        else:
            found = sorted(found, key=lambda one: one["created_at"], reverse=True)
        return _pages(found, f"{kind} sessions", query, limit)

    @contextmanager
    def serve(self) -> Iterator[str]:
        """Answer on this machine, and give the address."""
        records = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self) -> None:  # noqa: N802 - the name is given
                status, headers, body = records.answer(
                    self.path, {name.lower(): value for name, value in self.headers.items()}
                )
                self.send_response(status)
                for name, value in headers.items():
                    self.send_header(name, value)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *_: Any) -> None:
                pass

        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield f"http://127.0.0.1:{server.server_port}"
        finally:
            server.shutdown()
            server.server_close()
            thread.join()


def message(role: str, at: datetime, *blocks: dict[str, Any], **more: Any) -> dict[str, Any]:
    """Return a message of the records."""
    kind = "claude_chat_msg_" + secrets.token_hex(12)
    return {"id": kind, "role": role, "created_at": stamp(at), "content": list(blocks), **more}


def text(words: str) -> dict[str, Any]:
    """Return a text block of the records."""
    return {"type": "text", "text": words, "truncated": False}


def used(name: str, tool_input: dict[str, Any]) -> dict[str, Any]:
    """Return a tool call of the records. Its input is a text with JSON there."""
    return {
        "type": "tool_use",
        "id": "toolu_" + secrets.token_hex(12),
        "name": name,
        "input": json.dumps(tool_input),
        "truncated": False,
    }


def returned(use: dict[str, Any], words: str, is_error: bool = False) -> dict[str, Any]:
    """Return the answer of a tool in the records."""
    return {
        "type": "tool_result",
        "tool_use_id": use["id"],
        "name": use["name"],
        "is_error": is_error,
        "content": [{"type": "text", "text": words}],
        "truncated": False,
    }


def _cut(one: dict[str, Any], query: dict[str, list[str]], unit: str) -> dict[str, Any]:
    """Cut what tools got and answered, as the vendor does when nobody asks for more."""

    def short(words: str, name: str) -> str:
        most = int(query.get(f"{name}_max_{unit}", ["10000"])[0])
        if most == 0:
            raise Wrong(400)
        data = words.encode("utf-8", "surrogatepass") if unit == "bytes" else words
        if most < 0 or len(data) <= most:
            return words
        kept = data[:most]
        kept = kept.decode("utf-8", "ignore") if isinstance(kept, bytes) else kept
        return f"{kept}…[truncated; pass {name}_max_{unit}=-1 for the server max]"

    blocks = []
    for block in one["content"]:
        if block.get("type") == "tool_use":
            words = short(block["input"], "tool_use_input")
            cut = words != block["input"]
            blocks.append(block | {"input": words, "truncated": cut or block["truncated"]})
        elif block.get("type") == "tool_result":
            texts = [
                part | {"text": short(part["text"], "tool_result")} for part in block["content"]
            ]
            cut = texts != block["content"]
            blocks.append(block | {"content": texts, "truncated": cut or block["truncated"]})
        else:
            blocks.append(block)
    return one | {"content": blocks}


def _user(person: Somebody | None) -> dict[str, Any] | None:
    return None if person is None else {"id": person.id, "email_address": person.email}


def _in_time(
    found: list[dict[str, Any]], name: str, query: dict[str, list[str]]
) -> list[dict[str, Any]]:
    """Keep the entries between the times of a query."""
    moment = datetime.fromisoformat
    if since := query.get(f"{name}.gte"):
        found = [one for one in found if moment(one[name]) >= moment(since[0])]
    if until := query.get(f"{name}.lte"):
        found = [one for one in found if moment(one[name]) <= moment(until[0])]
    return found


def _pages(
    found: list[dict[str, Any]], kind: str, query: dict[str, list[str]], limit: int
) -> dict[str, Any]:
    """Return one page of a list that has page tokens."""
    start = _open(query["page"][0], kind) if "page" in query else 0
    end = start + limit
    following = _place(kind, end) if end < len(found) else None
    return {"data": found[start:end], "next_page": following}


def _open(place: str, kind: str) -> Any:
    try:
        known, value = json.loads(base64.urlsafe_b64decode(place))
    except (ValueError, TypeError):
        raise Wrong(400) from None
    if known != kind:
        raise Wrong(400)
    return value
