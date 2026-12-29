"""A pretend Copilot Studio with a pretend Microsoft Entra, made from docs/connectors.md, section 8.

Nobody has captured a real request. The keys are made when it starts and are worth nothing.
"""

import json
import secrets
import threading
import time
import urllib.error
import urllib.request
from base64 import urlsafe_b64encode
from collections.abc import Iterator
from contextlib import contextmanager
from dataclasses import dataclass, field
from datetime import UTC, datetime
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any
from urllib.parse import urlsplit
from uuid import uuid4

from cryptography.hazmat.primitives.asymmetric.padding import PKCS1v15
from cryptography.hazmat.primitives.asymmetric.rsa import generate_private_key
from cryptography.hazmat.primitives.hashes import SHA256

from .loopback import is_local

TENANT = "11111111-1111-1111-1111-111111111111"
APP = "22222222-2222-2222-2222-222222222222"
ENVIRONMENT = "33333333-3333-3333-3333-333333333333"
AGENT = "44444444-4444-4444-4444-444444444444"
AUDIENCE = "https://pharos.example.com"
LOGIN = "https://login.microsoftonline.com"


def _encode(data: bytes) -> str:
    return urlsafe_b64encode(data).rstrip(b"=").decode()


class Entra:
    """Gives keys like the real service, and tokens for whatever a test wants."""

    def __init__(self) -> None:
        self._key = generate_private_key(65537, 2048)
        self.name = secrets.token_hex(8)

    def keys(self) -> bytes:
        """Return the document with the public key."""
        public = self._key.public_key().public_numbers()
        size = (public.n.bit_length() + 7) // 8
        one = {
            "kty": "RSA", "use": "sig", "kid": self.name, "issuer": LOGIN + "/{tenantid}/v2.0",
            "n": _encode(public.n.to_bytes(size, "big")), "e": _encode(public.e.to_bytes(3, "big")),
        }  # fmt: skip
        return json.dumps({"keys": [one]}).encode()

    def token(self, **changes: Any) -> str:
        """Return a signed token of version 2.0. None takes a claim away."""
        now = int(time.time())
        claims = {
            "iss": f"{LOGIN}/{TENANT}/v2.0", "tid": TENANT, "aud": AUDIENCE, "azp": APP,
            "ver": "2.0", "nbf": now - 5, "exp": now + 3600, "oid": APP, "sub": APP,
        } | changes  # fmt: skip
        claims = {name: value for name, value in claims.items() if value is not None}
        head = {"typ": "JWT", "alg": "RS256", "kid": self.name}
        text = ".".join(_encode(json.dumps(one).encode()) for one in (head, claims))
        return f"{text}.{_encode(self._key.sign(text.encode(), PKCS1v15(), SHA256()))}"

    @contextmanager
    def serve(self) -> Iterator[str]:
        """Answer on this computer, and return the address."""
        keys = self.keys()

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self) -> None:  # noqa: N802 - the name is given
                good = self.path.endswith("/discovery/v2.0/keys")
                self.send_response(200 if good else 404)
                self.end_headers()
                self.wfile.write(keys if good else b"{}")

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


def tool(name: str, identity: str = "") -> dict[str, Any]:
    """Return what an agent says about one of its tools."""
    return {
        "id": identity or name.lower().replace(" ", "-"),
        "type": "PrebuiltToolDefinition",
        "name": name,
        "description": f"The tool {name}",
        "inputParameters": [],
        "outputParameters": [],
    }


@dataclass
class Talk:
    """One conversation with an agent. It sends only what is recent, like the real one."""

    user: str | None = field(default_factory=lambda: str(uuid4()))
    conversation: str = field(default_factory=lambda: str(uuid4()))
    history: list[dict[str, Any]] = field(default_factory=list)
    outputs: list[dict[str, Any]] = field(default_factory=list)
    recent: int = 10

    def _add(self, role: str, words: str) -> "Talk":
        self.history.append(
            {"id": str(uuid4()), "role": role, "content": words, "timestamp": _now()}
        )
        return self

    def says(self, words: str) -> "Talk":
        """Add a message of the person."""
        return self._add("user", words)

    def answers(self, words: str) -> "Talk":
        """Add a message of the agent."""
        return self._add("assistant", words)

    def got(self, used: dict[str, Any], *values: Any) -> "Talk":
        """Add what a tool gave back."""
        outputs = [
            {"name": f"out{n}", "type": {"$kind": "String"}, "value": value}
            for n, value in enumerate(values)
        ]
        self.outputs.append(
            {
                "toolId": used["id"], "toolName": used["name"], "outputs": outputs,
                "timestamp": _now(),
            }
        )  # fmt: skip
        return self

    def wants(self, wanted: dict[str, Any], values: dict[str, Any], **agent: Any) -> dict[str, Any]:
        """Return the request before a tool runs."""
        asked = [one["content"] for one in self.history if one["role"] == "user"]
        about: dict[str, Any] = {
            "agent": {
                "id": AGENT, "tenantId": TENANT, "environmentId": ENVIRONMENT, "isPublished": True,
            } | agent,
            "conversationId": self.conversation,
            "planId": str(uuid4()),
            "planStepId": "step-1",
        }  # fmt: skip
        if self.user:
            about["user"] = {"id": self.user, "tenantId": TENANT}
        return {
            "plannerContext": {
                "userMessage": asked[-1] if asked else "",
                "thought": "The agent thinks that this helps",
                "chatHistory": self.history[-self.recent :],
                "previousToolOutputs": self.outputs[-self.recent :],
            },
            "toolDefinition": wanted,
            "inputValues": values,
            "conversationMetadata": about,
        }


def _now() -> str:
    return datetime.now(UTC).isoformat(timespec="milliseconds").replace("+00:00", "Z")


@dataclass
class Answer:
    """What came back. blocked is None when it was no answer that the vendor takes."""

    status: int
    blocked: bool | None
    body: dict[str, Any]
    seconds: float

    @property
    def reason(self) -> str:
        """Return what a person could read."""
        return str(self.body.get("reason", ""))


class Studio:
    """Sends what agents ask to one address, which can only be on this computer."""

    def __init__(self, entra: Entra, address: str) -> None:
        if not is_local(urlsplit(address).hostname):
            raise ValueError("the pretend cloud only talks to this computer")
        self.entra, self.address = entra, address

    def send(
        self, content: dict[str, Any] | bytes, path: str = "analyze-tool-execution", token: str = ""
    ) -> Answer:
        """Ask once. After one second the real one would go on without the answer."""
        data = content if isinstance(content, bytes) else json.dumps(content).encode()
        request = urllib.request.Request(  # noqa: S310 - only this computer
            f"{self.address}/{path}?api-version=2025-05-01",
            data,
            {
                "Authorization": f"Bearer {token or self.entra.token()}",
                "Content-Type": "application/json",
                "x-ms-correlation-id": str(uuid4()),
            },
        )
        begin = time.perf_counter()
        try:
            with urllib.request.urlopen(request, timeout=5) as answer:  # noqa: S310
                status, body = answer.status, answer.read()
        except urllib.error.HTTPError as problem:
            with problem:
                status, body = problem.code, problem.read()
        found = json.loads(body)
        blocked = found.get("blockAction") if status == 200 else None
        return Answer(status, blocked, found, time.perf_counter() - begin)
