"""Approvals in Slack and Teams with the real database, and simulators of both services.

It needs migration 0006 with the approvals, and their endpoints.
"""

import asyncio
import hashlib
import hmac
import json
import re
import secrets
import time
from datetime import UTC, datetime, timedelta
from pathlib import Path
from types import SimpleNamespace
from urllib.parse import urlencode

import httpx
import pytest
from conftest import dev
from fastapi.testclient import TestClient
from test_live import sql

from pharos_server.api.app import create_app
from pharos_server.chat import slack
from pharos_server.chat.config import read_chat
from pharos_server.database import Database
from pharos_server.ids import new_id
from pharos_server.settings import Settings
from pharos_server.workers.chat import Worker

pytestmark = pytest.mark.live
PAGES = "https://pharos.example.com"
TOKEN = "-".join(("xo" + "xb", "made", "up", "a1B2c3"))
KEYS = {"acme": "a1b2" * 8, "globex": "c3d4" * 8}
HOOK = "https://flows.example.net/run?sig=" + "Zz9" * 8


@pytest.fixture(autouse=True)
def clean(server):
    """Start without requests and accounts. The people are the same in every run."""
    tables = ("chat_codes", "chat_accounts", "approval_news", "approval_decisions", "approvals")
    for table in tables:
        sql(f"DELETE FROM {table}")  # noqa: S608 - fixed names
    yield
    for table in tables:
        sql(f"DELETE FROM {table}")  # noqa: S608 - fixed names


@pytest.fixture
def chat(server, tmp_path):
    """The API with a chat file, and the worker, both with the simulator."""
    path, asked = tmp_path / "chat.json", []
    value = {
        server.companies[name][0]: {
            "slack": {
                "team_id": f"T0{name.upper()}",
                "bot_token": TOKEN,
                "signing_secret": key,
                "channels": {"security": "C0SEC"},
                "details": True,
            },
            "teams": {"channels": {"security": HOOK}},
        }
        for name, key in KEYS.items()
    }
    path.write_text(json.dumps(value), encoding="utf-8")

    def answer(request):
        name = request.url.path.rsplit("/", 1)[-1]
        asked.append((name, json.loads(request.content)))
        if request.url.host == "slack.com":
            return httpx.Response(200, json={"ok": True, "channel": "C0SEC", "ts": "17.01"})
        return httpx.Response(202)

    def client():
        return httpx.AsyncClient(transport=httpx.MockTransport(answer))

    given = {
        name.removeprefix("PHAROS_").lower(): one
        for name, one in dev.environment("api").items()
        if name.startswith("PHAROS_")
    }
    settings = Settings(**{**given, "chat_file": str(path), "dashboard_url": PAGES})
    app = create_app(settings)
    app.state.services.slack = slack.Slack(client())

    async def work(tenant_id, times=1):
        database = Database(settings.database_url)
        await database.open()
        try:
            worker = Worker(database, read_chat(path, PAGES), client())
            for _ in range(times):
                await worker.once(tenant_id)
        finally:
            await database.close()

    with TestClient(app, raise_server_exceptions=False) as api:
        yield SimpleNamespace(
            api=api, asked=asked, work=lambda *one: asyncio.run(work(*one)), settings=settings
        )


def ask(chat, person, method, path):
    headers = {"Authorization": f"Bearer {person.token}"}
    return chat.api.request(method, f"/api/v1/chat-account{path}", headers=headers)


def send(chat, payload, company="acme"):
    payload = {"team": {"id": f"T0{company.upper()}"}, **payload}
    body, at = urlencode({"payload": json.dumps(payload)}).encode(), str(int(time.time()))
    made = hmac.new(KEYS[company].encode(), b"v0:" + at.encode() + b":" + body, hashlib.sha256)
    headers = {"x-slack-request-timestamp": at, "x-slack-signature": f"v0={made.hexdigest()}"}
    return chat.api.post("/api/v1/slack/actions", content=body, headers=headers)


def submit(chat, code, user="U0SAM", company="acme"):
    values = {slack.CODE_BLOCK: {slack.CODE: {"value": code}}}
    view = {"callback_id": slack.CONNECT, "state": {"values": values}}
    user = {"id": user, "username": "sam.test"}
    payload = {"type": "view_submission", "user": user, "view": view}
    return send(chat, payload, company).json()


def press(chat, approval_id, user="U0SAM", action=slack.APPROVE):
    payload = {
        "type": "block_actions",
        "user": {"id": user, "team_id": "T0ACME"},
        "trigger_id": "1.2.3",
        "response_url": "https://hooks.slack.com/actions/T0ACME/1/x",
        "actions": [{"action_id": action, "value": approval_id}],
    }
    assert send(chat, payload).status_code == 200
    return chat.asked[-1]


def code_for(chat, person):
    answer = ask(chat, person, "POST", "/code")
    assert answer.status_code == 200, answer.text
    return answer.json()["code"]


def request(chat, device):
    """Ask for an approval like the edge does."""
    at = datetime.now(UTC)
    approval = {
        "schema_version": "1.0",
        "approval_id": new_id("apr"),
        "status": "pending",
        "tenant_id": device.tenant_id,
        "requested_by": device.user_id,
        "session_id": new_id("ses"),
        "action_id": new_id("act"),
        "action_hash": "sha256:" + secrets.token_hex(32),
        "summary": "Upload hr/salaries.csv to files.example.net",
        "policy_ids": ["flow.private_data_out"],
        "approvers": ["security"],
        "decisions": [],
        "requested_at": write(at),
        "expires_at": write(at + timedelta(hours=24)),
        "used_at": None,
    }
    target = {"kind": "domain", "value": "files.example.net", "labels": []}
    context = {
        "agent": "codex",
        "tool": {"kind": "shell", "name": "Bash", "mcp_server": None},
        "effects": [{"type": "send_external", "target": target, "certainty": "exact"}],
        "labels": ["confidential"],
        "message": {"what": "Data would leave.", "why": "It is private.", "next": "Ask."},
    }
    answer = chat.api.post(
        "/api/v1/approvals",
        json={"approval": approval, "context": context},
        headers={"Authorization": f"Bearer {device.token()}"},
    )
    assert answer.status_code in (200, 201), answer.text
    return answer.json()["approval_id"]


def write(moment):
    return moment.strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"


def test_a_code_works_once_and_in_one_company(chat, people):
    sam = people["sam"]
    assert ask(chat, sam, "GET", "").json() == {"available": True, "slack": None}
    old, code = code_for(chat, sam), code_for(chat, sam)
    assert old not in str(sql("SELECT code_hash::text FROM chat_codes"))
    assert submit(chat, old)["response_action"] == "errors"  # the new one replaced it
    assert submit(chat, code, company="globex")["response_action"] == "errors"
    assert submit(chat, code.lower())["response_action"] == "update"
    assert ask(chat, sam, "GET", "").json()["slack"]["name"] == "sam.test"
    assert submit(chat, code, user="U0OTHER")["response_action"] == "errors"
    # This Slack account belongs to sam now.
    taken = submit(chat, code_for(chat, people["leo"]))
    assert "connected already" in str(taken)
    # Another account of sam takes the place of the first one.
    assert submit(chat, code_for(chat, sam), user="U0SAM2")["response_action"] == "update"
    owners = sql("SELECT slack_user_id FROM chat_accounts WHERE user_id IS NOT NULL")
    assert owners == [("U0SAM2",)]
    assert ask(chat, sam, "DELETE", "").status_code == 204
    assert ask(chat, sam, "GET", "").json()["slack"] is None
    log = sql(
        """SELECT action, reason FROM access_log WHERE action LIKE '%connect_chat'
           ORDER BY access_id DESC LIMIT 3"""
    )
    assert log == [
        ("disconnect_chat", "Slack account U0SAM2 of T0ACME"),
        ("connect_chat", "Slack account U0SAM2 of T0ACME"),
        ("connect_chat", "Slack account U0SAM of T0ACME"),
    ]


def test_old_and_wrong_codes(chat, people):
    code = code_for(chat, people["sam"])
    sql("UPDATE chat_codes SET expires_at = now() - interval '1 second'")
    assert "wrong or too old" in str(submit(chat, code))
    code = code_for(chat, people["sam"])
    for _ in range(4):
        assert "wrong or too old" in str(submit(chat, "0000-0000-0000"))
    assert "Too many" in str(submit(chat, code))  # the right one does not help any more
    assert submit(chat, code, user="U0OTHER")["response_action"] == "update"
    sql("UPDATE chat_accounts SET wrong_at = now() - interval '61 minutes'")
    assert "wrong or too old" in str(submit(chat, "0000-0000-0000"))


def test_from_the_request_to_the_decision(chat, people):
    device, sam = people["priya"].enroll(), people["sam"]
    approval_id = request(chat, device)
    chat.work(device.tenant_id, 2)
    assert sorted(name for name, _ in chat.asked) == ["chat.postMessage", "run"]
    assert "salaries" in str(chat.asked[0]) and "salaries" not in str(chat.asked[1])
    assert press(chat, approval_id)[0] == "views.open"
    assert submit(chat, code_for(chat, sam))["response_action"] == "update"
    # The groups are from a sign-in that is too long ago.
    sql("UPDATE users SET groups_seen_at = now() - interval '8 days'")
    assert "Sign in" in str(press(chat, approval_id))
    ask(chat, sam, "GET", "")  # signs in
    _, content = press(chat, approval_id)
    assert content["replace_original"] == "true"
    assert re.search(r"Approved by Sam Test for security", str(content))
    chat.work(device.tenant_id, 2)
    name, content = chat.asked[-1]
    assert (name, content["ts"]) == ("chat.update", "17.01")
    assert slack.APPROVE not in str(content)
    assert "nothing left" in str(press(chat, approval_id, action=slack.REJECT))
    kept = sql("SELECT status FROM approvals WHERE approval_id = $1", approval_id)
    assert kept == [("approved",)]
    assert sql("SELECT count(*) FROM approval_news WHERE sent_at IS NULL") == [(0,)]


def test_nobody_decides_about_the_own_request(chat, people):
    device = people["sam"].enroll()
    approval_id = request(chat, device)
    submit(chat, code_for(chat, people["sam"]))
    assert "cannot decide" in str(press(chat, approval_id))
    submit(chat, code_for(chat, people["leo"]), user="U0LEO")  # not in this group
    assert "cannot decide" in str(press(chat, approval_id, user="U0LEO"))
    kept = sql("SELECT status FROM approvals WHERE approval_id = $1", approval_id)
    assert kept == [("pending",)]


def test_two_workers_send_one_line_once(chat, people):
    device = people["priya"].enroll()
    for _ in range(3):
        request(chat, device)

    async def both():
        databases = [Database(chat.settings.database_url) for _ in range(2)]
        for one in databases:
            await one.open()
        path = chat.settings.chat_file
        workers = [Worker(one, read_chat(Path(path), PAGES), None) for one in databases]
        taken = await asyncio.gather(*(one._take(device.tenant_id) for one in workers * 3))
        for one in databases:
            await one.close()
        return [one.news_id for one in taken if one]

    found = asyncio.run(both())
    assert len(found) == len(set(found)) and found


def test_the_time_of_the_groups_is_not_written_each_time(chat, people):
    sam = people["sam"]
    query = "SELECT groups_seen_at, security_role FROM users WHERE name = 'Sam Test'"
    ask(chat, sam, "GET", "")
    first = sql(query)
    ask(chat, sam, "GET", "")
    assert sql(query) == first and first[0][1] is True
    sql("UPDATE users SET groups_seen_at = groups_seen_at - interval '2 hours'")
    ask(chat, sam, "GET", "")
    assert sql(query)[0][0] > first[0][0]
