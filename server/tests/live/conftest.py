"""Tests with the real services. Start them first: py -3.11 scripts/dev.py up

Run the tests with: py -3.11 -m pytest server/tests/live -m live
They use new devices and sessions each time, so old data does not matter.
"""

import importlib.util
import json
import os
import secrets
import socket
import subprocess
import sys
import time
from datetime import UTC, datetime, timedelta
from pathlib import Path

import httpx
import jwt
import pytest
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

from pharos_server.envelopes import ENROLLMENT, EVENT_BATCH, raw_public, seal, to_base64
from pharos_server.ids import new_id

ROOT = Path(__file__).parents[3]


def _dev():
    spec = importlib.util.spec_from_file_location("dev", ROOT / "scripts/dev.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


dev = _dev()


def now(seconds: float = 0) -> str:
    moment = datetime.now(UTC) + timedelta(seconds=seconds)
    return moment.strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"


def wait_for(check, seconds: float = 30):
    """Return the first answer that is not empty."""
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        found = check()
        if found:
            return found
        time.sleep(0.1)
    raise AssertionError("it did not happen in time")


class Program:
    """A part of the server that can be stopped and started again."""

    def __init__(
        self, part: str, command: list[str], ready: str | None = None, **more: str
    ) -> None:
        self.part, self.command, self.ready, self.more = part, command, ready, more
        self.process: subprocess.Popen | None = None

    def start(self) -> None:
        self.process = subprocess.Popen(  # noqa: S603
            self.command, env={**os.environ, **dev.environment(self.part), **self.more}
        )
        if self.ready:
            wait_for(self._answers)

    def _answers(self) -> bool:
        assert self.process.poll() is None, f"{self.part} ended"
        try:
            return httpx.get(self.ready, timeout=2).status_code == 200
        except httpx.HTTPError:
            return False

    def stop(self) -> None:
        self.process.kill()
        self.process.wait(30)


def free_port() -> int:
    with socket.create_server(("127.0.0.1", 0)) as found:
        return found.getsockname()[1]


class Server:
    """The API and the worker, as real programs."""

    def __init__(self) -> None:
        port = free_port()
        self.url = f"http://127.0.0.1:{port}"
        web = ["--factory", "--host", "127.0.0.1", "--port", str(port), "--log-level", "warning"]
        self.api = Program(
            "api",
            [sys.executable, "-m", "uvicorn", "pharos_server.api.app:create_app", *web],
            self.url + "/health/live",
        )
        self.worker = Program("worker", [sys.executable, "-m", "pharos_server.workers.store"])
        self.companies = {}
        for name in ("acme", "globex"):
            issuer = f"http://127.0.0.1:{dev.values()['PHAROS_KEYCLOAK_PORT']}/realms/{name}"
            self.companies[name] = (dev.admin("add-company", name, issuer), issuer)

    def person(self, name: str, company: str = "acme") -> "Person":
        return Person(self, company, name)


class Person:
    """Somebody who signed in at the login service of a company."""

    def __init__(self, server: Server, company: str, name: str) -> None:
        self.server = server
        self.tenant_id, self.issuer = server.companies[company]
        self.name = name
        self._sign_in()

    def _sign_in(self) -> None:
        answer = httpx.post(
            self.issuer + "/protocol/openid-connect/token",
            data={
                "client_id": "pharos-test",
                "grant_type": "password",
                "username": self.name,
                "password": dev.values()["PHAROS_DEV_PEOPLE_PASSWORD"],
                "scope": "openid",
            },
            timeout=20,
        )
        self.tokens = answer.raise_for_status().json()
        self._renew = time.monotonic() + self.tokens["expires_in"] / 2

    @property
    def token(self) -> str:
        """The tests take longer than a sign-in counts, so there is a new one in time."""
        if time.monotonic() > self._renew:
            self._sign_in()
        return self.tokens["access_token"]

    def get(self, path: str, reason: str | None = None, **query) -> httpx.Response:
        headers = {"Authorization": f"Bearer {self.token}"}
        if reason:
            headers["Pharos-Reason"] = reason
        return httpx.get(self.server.url + path, headers=headers, params=query, timeout=30)

    def enroll(self) -> "Device":
        return Device(self)


class Device:
    """A device that signs like the edge does."""

    def __init__(self, person: Person) -> None:
        self.server, self.tenant_id = person.server, person.tenant_id
        self.key = Ed25519PrivateKey.generate()
        answer = self.ask_to_enroll(person)
        assert answer.status_code == 200, answer.text
        self.enrolled = answer.json()
        self.id, self.user_id = self.enrolled["device_id"], self.enrolled["user_id"]
        self.sequence = 0

    def ask_to_enroll(self, person: Person, signer=None, **changes) -> httpx.Response:
        wanted = {
            "tenant_id": person.tenant_id,
            "public_key": to_base64(raw_public(self.key)),
            "requested_at": now(),
            **changes,
        }
        body = seal(ENROLLMENT, json.dumps(wanted).encode(), [("", signer or self.key)])
        headers = {"Authorization": f"Bearer {person.token}"}
        url = self.server.url + "/api/v1/devices/enroll"
        return httpx.post(url, content=body, headers=headers, timeout=20)

    def event(self, kind: str, session: str | None = None, **parts) -> dict:
        self.sequence += 1
        event = {
            "schema_version": "1.0",
            "event_id": new_id("evt"),
            "event_type": kind,
            "occurred_at": now(),
            "received_at": None,
            "device_sequence": self.sequence,
            "tenant_id": self.tenant_id,
            "session": None,
            "actor": {
                "user_id": self.user_id,
                "device_id": self.id,
                "groups": self.enrolled["groups"],
                "identity_source": "enrolled",
            },
            "agent": None,
            "checkpoint": None,
            "action_id": None,
            "tool": None,
            "content": None,
            "effects": [],
            "findings": [],
            "labels": [],
            "labels_added": [],
            "verdict": None,
            "enforcement": None,
            "outcome": None,
            "details": None,
        }
        if session:
            event["session"] = {
                "id": session,
                "vendor_session_id": "v",
                "parent_session_id": None,
                "sub_agent_id": None,
            }
            event["agent"] = {
                "vendor": "openai",
                "product": "codex",
                "version": None,
                "connector": "codex",
            }
        return {**event, **parts}

    def heartbeat(self) -> dict:
        return self.event("edge_health", details={"kind": "heartbeat", "events_dropped": 0})

    def action(self, session: str, preview: str = "git status", decision: str = "allow") -> dict:
        return self.event(
            "action_decided",
            session,
            checkpoint="pre_tool_call",
            action_id=new_id("act"),
            tool={"kind": "shell", "name": "Bash", "mcp_server": None},
            content={
                "fingerprint": "hmac-sha256:" + secrets.token_hex(32),
                "length": len(preview),
                "preview": preview,
                "evidence_id": None,
            },
            verdict={
                "verdict_id": new_id("ver"),
                "decision": decision,
                "reason_code": "policy",
                "policy_ids": ["base.allow"],
                "silent_policy_ids": [],
                "approval_id": None,
                "degraded": False,
                "bundle_version": 1,
                "decision_ms": 1.5,
            },
            enforcement="enforced",
            outcome={"status": "not_run", "duration_ms": None} if decision == "deny" else None,
        )

    def send(
        self,
        events: list,
        signer=None,
        keyid: str | None = None,
        token: str | None = None,
        **changes,
    ) -> httpx.Response:
        batch = {"tenant_id": self.tenant_id, "device_id": self.id, "events": events, **changes}
        name = keyid if keyid is not None else f"{self.tenant_id}/{self.id}"
        body = seal(EVENT_BATCH, json.dumps(batch).encode(), [(name, signer or self.key)])
        headers = {"Authorization": f"Bearer {token or self.token()}"}
        url = self.server.url + "/api/v1/event-batches"
        return httpx.post(url, content=body, headers=headers, timeout=30)

    def token(self, signer=None, seconds: int = 60, **changes) -> str:
        made = int(time.time())
        claims = {
            "iss": f"{self.tenant_id}/{self.id}",
            "aud": "pharos-api",
            "iat": made,
            "exp": made + seconds,
            **changes,
        }
        return jwt.encode(claims, signer or self.key, algorithm="EdDSA")

    def bundle(self, token: str | None = None) -> httpx.Response:
        headers = {"Authorization": f"Bearer {token or self.token()}"}
        url = self.server.url + "/api/v1/bundles/latest"
        return httpx.get(url, headers=headers, timeout=20)


@pytest.fixture(scope="session")
def server():
    made = Server()
    made.api.start()
    made.worker.start()
    yield made
    made.worker.stop()
    made.api.stop()


@pytest.fixture(scope="session")
def people(server):
    return {
        name: server.person(name, company)
        for name, company in {
            "priya": "acme",
            "leo": "acme",
            "sam": "acme",
            "ada": "acme",
            "mira": "acme",
            "omar": "acme",
            "gita": "globex",
            "noor": "globex",
            "noel": "globex",
        }.items()
    }


@pytest.fixture(scope="session")
def built_decision(tmp_path_factory):
    program = tmp_path_factory.mktemp("decision") / "decision.exe"  # any system runs this name
    command = ["go", "build", "-o", str(program), "./cmd/pharos-decision"]
    subprocess.run(command, cwd=ROOT / "guard", check=True, timeout=300)  # noqa: S603
    return program


@pytest.fixture
def decision_program(built_decision):
    """Run pharos-decision, which the operator commands ask."""
    program = built_decision
    made = Program("decision", [str(program)], "http://127.0.0.1:47616/health/live")
    made.start()
    yield made
    made.stop()
