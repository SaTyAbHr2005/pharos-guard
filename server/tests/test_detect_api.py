import contextlib
import json
import logging
import time
from types import SimpleNamespace

import jwt
import pytest
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from fastapi import FastAPI
from fastapi.testclient import TestClient

from pharos_server.api import detect
from pharos_server.api.app import _add_errors
from pharos_server.contracts import DetectAnswer
from pharos_server.detect.service import BusyError
from pharos_server.envelopes import raw_public
from pharos_server.ids import new_id
from pharos_server.signin import SignIn

KEY = Ed25519PrivateKey.generate()
COMPANY, OTHER, DEVICE = new_id("ten"), new_id("ten"), new_id("dev")


class Database:
    """One company with one device."""

    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        self.tenant_id = tenant_id
        yield self

    async def fetchrow(self, _, tenant_id, device_id):
        if (self.tenant_id, tenant_id, device_id) == (COMPANY, COMPANY, DEVICE):
            return {"user_id": new_id("usr"), "public_key": raw_public(KEY), "groups": []}
        return None


class Detectors:
    def __init__(self):
        self.asked, self.busy = [], False

    async def look(self, device_id, parts):
        if self.busy:
            raise BusyError
        self.asked.append((device_id, parts))
        return DetectAnswer(findings=[], effects=[], complete=False)


class Files:
    async def compare(self, tenant_id, parts):
        return [], True


@pytest.fixture
def api():
    app = FastAPI()
    app.state.services = SimpleNamespace(
        sign_in=SignIn(Database(), None), detectors=Detectors(), files=Files()
    )
    app.include_router(detect.router, prefix="/api/v1")
    _add_errors(app)
    with TestClient(app, raise_server_exceptions=False) as client:
        client.detectors = app.state.services.detectors
        yield client


def token(company=COMPANY, device=DEVICE, key=KEY, **changes):
    now = int(time.time())
    claims = {"iss": f"{company}/{device}", "aud": "pharos-api", "iat": now, "exp": now + 60}
    return jwt.encode(claims | changes, key, algorithm="EdDSA")


def body(*parts, **changes):
    parts = parts or ({"field": "/content/text", "kind": "text", "text": "hunter2"},)
    return json.dumps({"schema_version": "1.0", "parts": parts} | changes)


def ask(api, data, bearer=None):
    headers = {"Authorization": f"Bearer {bearer or token()}"}
    return api.post("/api/v1/detect", content=data, headers=headers)


def test_the_answer_has_the_form_of_the_contract(api):
    answer = ask(api, body())
    assert answer.status_code == 200
    assert answer.json() == {"findings": [], "effects": [], "complete": False}
    ((device, parts),) = api.detectors.asked
    assert (device, parts[0].text) == (DEVICE, "hunter2")


@pytest.mark.parametrize(
    "bearer",
    [
        token(company=OTHER),
        token(device=new_id("dev")),
        token(key=Ed25519PrivateKey.generate()),
        token(exp=int(time.time()) - 300),
        token(aud="somebody else"),
        "x",
    ],
)
def test_only_an_enrolled_device_may_ask(api, bearer):
    answer = ask(api, body(), bearer)
    assert answer.status_code == 401
    assert api.post("/api/v1/detect", content=body()).status_code == 401
    assert not api.detectors.asked


def test_bad_requests(api, caplog):
    caplog.set_level(logging.DEBUG)
    part = {"field": "/content/text", "kind": "text", "text": "hunter2"}
    for data, status in (
        ("", 422),
        ("hunter2", 422),
        (body(schema_version="0.1"), 422),
        (body(parts=[]), 422),
        (body(*[part] * 51), 422),
        (body(part | {"kind": "hunter2"}), 422),
        (body(part | {"field": "hunter2"}), 422),
        (body(part | {"text": None}), 422),
        ("[" * 100_000, 422),
        (body(part | {"text": "x" * (1 << 20)}), 413),
    ):
        answer = ask(api, data)
        assert (answer.status_code, answer.json()["status"]) == (status, status)
        assert "hunter2" not in answer.text
    assert not api.detectors.asked
    assert "hunter2" not in caplog.text
    api.detectors.busy = True
    assert ask(api, body()).status_code == 429
