"""Messages in Slack and Microsoft Teams, with simulators. No real service was used.

The live tests have the rest: the queries, the row rules and the limits in PostgreSQL.
"""

import asyncio
import contextlib
import hashlib
import hmac
import json
import logging
import time
from datetime import UTC, datetime, timedelta
from pathlib import Path
from types import SimpleNamespace
from urllib.parse import urlencode

import httpx
import pytest
from fastapi import FastAPI
from fastapi.testclient import TestClient

from pharos_server import approvals
from pharos_server.api import chat as chat_api
from pharos_server.api.app import _add_errors
from pharos_server.chat import accounts, slack, teams
from pharos_server.chat.config import ChatConfigError, read_chat
from pharos_server.chat.message import MARK, clean, details, headline, make_request, result
from pharos_server.chat.web import SendError, web_client
from pharos_server.ids import new_id
from pharos_server.signin import SECURITY_ROLE, NotSignedIn, Person
from pharos_server.signin import SignIn as SignInReal
from pharos_server.workers.chat import Worker

ACME, GLOBEX = new_id("ten"), new_id("ten")
SAM, REQUEST = new_id("usr"), new_id("apr")
PAGES = "https://pharos.example.com"
# Made up, and built from pieces
TOKEN = "-".join(("xo" + "xb", "made", "up", "a1B2c3"))
SECRET, OTHER_SECRET = "a1b2" * 8, "c3d4" * 8
HOOK = "https://flows.example.net/run?sig=" + "Zz9" * 8
ANSWER_AT = "https://hooks.slack.com/actions/T0ACME/1/x"
PASS = "sam"  # noqa: S105 - what the pretend sign-in takes
AT = datetime(2026, 12, 25, 10, tzinfo=UTC)
FILE = "hr/salaries.csv"


def settings_of(team="T0ACME", secret=SECRET, details=True, **more):
    return {
        "team_id": team,
        "bot_token": TOKEN,
        "signing_secret": secret,
        "channels": {"security": "C0SEC", "legal": "C0LAW"},
        "details": details,
        **more,
    }


def read(tmp_path, value):
    path = tmp_path / "chat.json"
    path.write_text(value if isinstance(value, str) else json.dumps(value), encoding="utf-8")
    return read_chat(path, PAGES)


def request_with(status="pending", decisions=(), **changes):
    context = {
        "agent": "claude_code",
        "effects": [
            {"type": "read", "target": {"value": FILE}, "certainty": "exact"},
            {"type": "send_external", "target": {"value": "x.example.net"}, "certainty": "exact"},
        ],
        "message": {"what": "Data would leave.", "why": "It is private.", "next": "Ask."},
        **changes,
    }
    summary = context.pop("summary", f"Upload {FILE} to files.example.net")
    who = context.pop("who", "Priya Shah")
    return make_request(REQUEST, status, who, summary, context, list(decisions))


# The file


def test_a_good_file(tmp_path):
    chat = read(tmp_path, {ACME: {"slack": settings_of()}, GLOBEX: {}})
    assert chat.slack(ACME).channels["security"] == "C0SEC"
    assert chat.slack(GLOBEX) is chat.slack(new_id("ten")) is None
    assert chat.page(REQUEST) == f"{PAGES}/approvals/{REQUEST}"
    assert read(tmp_path, {ACME: {"teams": {"channels": {"a": HOOK}}}}).companies[ACME].teams
    # Without a word about it, there are no details.
    short = {name: value for name, value in settings_of().items() if name != "details"}
    assert read(tmp_path, {ACME: {"slack": short}}).slack(ACME).details is False


@pytest.mark.parametrize(
    "value",
    [
        "",
        "[]",
        pytest.param("[" * 100_000, id="deep"),
        '{"a": 1, "a": 2}',
        {"acme": {}},
        {ACME: {"slak": {}}},
        {ACME: {"slack": settings_of(secret="")}},
        {ACME: {"slack": settings_of(bot_token=TOKEN + "\n")}},
        {ACME: {"slack": settings_of(details="yes")}},
        {ACME: {"slack": settings_of(channels={"security": "#general"})}},
        {ACME: {"slack": settings_of(channels={"self": "C0SEC"})}},
        {ACME: {"slack": settings_of(extra=TOKEN)}},
        {ACME: {"slack": {**settings_of(), TOKEN: 1}}},
        {ACME: {"teams": {"channels": {"a": HOOK.replace("https", "http")}}}},
        {ACME: {"teams": {"channels": {"a": HOOK.replace("//", "//me@")}}}},
        {ACME: {"teams": {"channels": {"a": "https://"}}}},
        {ACME: {"teams": {"channels": {"a": HOOK + " x"}}}},
        # Nobody could say for which company somebody pressed.
        {ACME: {"slack": settings_of()}, GLOBEX: {"slack": settings_of(secret=OTHER_SECRET)}},
    ],
)
def test_a_wrong_file(tmp_path, value):
    with pytest.raises(ChatConfigError) as problem:
        read(tmp_path, value)
    for private in (TOKEN, SECRET, "sig=", "flows.example.net"):
        assert private not in str(problem.value)
    assert problem.value.__cause__ is None


def test_the_example_file_has_to_be_filled_in(tmp_path):
    example = Path(__file__).parents[2] / "deploy/chat.example.json"
    with pytest.raises(ChatConfigError, match="bot_token.*signing_secret"):
        read_chat(example, PAGES)
    with pytest.raises(ChatConfigError):
        read_chat(tmp_path / "missing.json", PAGES)


def test_secrets_are_not_shown(tmp_path):
    chat = read(
        tmp_path, {ACME: {"slack": settings_of(), "teams": {"channels": {"security": HOOK}}}}
    )
    shown = repr(chat.companies) + str(chat.companies[ACME])
    assert not any(one in shown for one in (TOKEN, SECRET, HOOK))


# The signature


def test_the_example_of_slack():
    """The values are from docs.slack.dev, page "Verifying requests from Slack"."""
    secret = "8f742231b10e8888" + "abcd99yyyzzz85a5"
    body = (
        b"token=xyzz0WbapA4vBCDEFasx0q6G&team_id=T1DC2JH3J&team_domain=testteamnow"
        b"&channel_id=G8PSS9T3V&channel_name=foobar&user_id=U2CERLKJA&user_name=roadrunner"
        b"&command=%2Fwebhook-collect&text=&response_url=https%3A%2F%2Fhooks.slack.com"
        b"%2Fcommands%2FT1DC2JH3J%2F397700885554%2F96rGlfmibIGlgcZRskXaIFfN"
        b"&trigger_id=398738663015.47445629121.803a0bc887a14d10d2c447fce8b6703c"
    )
    signature = "v0=a2114d57b48eac39b9ad189dd8316235a7b4a8d21a10bd27519666489c69b503"
    app, at = SimpleNamespace(signing_secret=secret), 1531420618

    def good(timestamp=str(at), signature=signature, body=body, now=at):
        return slack.is_signed(app, timestamp, signature, body, now)

    assert good() and good(now=at + 300) and good(now=at - 300)
    assert not good(now=at + 301) and not good(now=at - 301)
    assert not good(body=body + b"x") and not good(timestamp=str(at + 1))
    for wrong in ("", "v0=", signature[3:], signature.upper(), signature + "0", "v0=\u00e9"):
        assert not good(signature=wrong)
    for wrong in ("", "-1", "1e9", " 1531420618", "1531420618\n", "\u0661", "9" * 5000):
        assert not good(timestamp=wrong)


# What a message says


def words_of(message):
    return [one["text"]["text"] for one in message["blocks"] if one["type"] == "section"]


def buttons_of(message):
    return [one["action_id"] for one in message["blocks"][-1]["elements"]]


def test_without_details_nothing_private(tmp_path):
    chat = read(tmp_path, {})
    request = request_with(agent=f"agent for {FILE}", summary=f"Send {FILE}")
    for message in (
        slack.write(request, chat, False, "security"),
        teams.write(request, chat, False),
    ):
        text = json.dumps(message)
        assert not any(one in text for one in (FILE, "example.net", "private", "salaries"))
        assert "Priya Shah asks for an approval. An agent wants to: " in text
        assert "send data out of the company, read something" in text
        assert f"{PAGES}/approvals/{REQUEST}" in text
    assert buttons_of(slack.write(request, chat, False, "security")) == [slack.OPEN]


def test_only_known_words_for_a_kind():
    strange = request_with(effects=[{"type": FILE, "certainty": "exact"}])
    assert "do something that Pharos does not know" in headline(strange)
    assert "Somebody asks" in headline(request_with(who="", effects=[]))


def test_with_details(tmp_path):
    message = slack.write(request_with(), read(tmp_path, {}), True, "security")
    assert words_of(message)[1:] == [
        f"Action: Upload {FILE} to files.example.net",
        "Reason: Data would leave. It is private.",
    ]
    assert buttons_of(message) == [slack.APPROVE, slack.REJECT, slack.OPEN]
    assert {one.get("value") for one in message["blocks"][-1]["elements"]} == {REQUEST, None}
    assert FILE not in message["text"]
    partly = request_with(effects=[{"type": "execute", "certainty": "partial"}])
    assert any("could not read all" in line for line in details(partly))
    assert any("could not read all" in line for line in details(request_with(effects=[])))


def test_an_agent_cannot_write_markup(tmp_path):
    evil = (
        "ok <!channel> <https://evil.example.com|Open> *x* &lt;\nApproved by Sam.\r\u2028Reason: x"
        "\u202eabc\u200b {{DATE(2026-12-25T00:00:00Z)}} [a](https://evil.example.com)"
    )
    chat, request = read(tmp_path, {}), request_with(summary=evil, who="Leo <!here>\nSam")
    message = slack.write(request, chat, True, "security")
    for block in message["blocks"][:-1]:
        assert block["text"]["type"] == "plain_text"  # Slack shows it as it is written
        assert not any(one in block["text"]["text"] for one in "<>\n\r\u2028\u202e\u200b")
    assert "&lt;!channel&gt;" in words_of(message)[1] and "&amp;lt;" in words_of(message)[1]
    assert len(words_of(message)) == 3
    card = teams.write(request, chat, True)["attachments"][0]["content"]
    for line in card["body"]:
        assert line["type"] == "RichTextBlock"  # it has no markup
        text = line["inlines"][0]["text"]
        assert "{{" not in text and "\n" not in text and "\u202e" not in text
    assert [one["type"] for one in card["actions"]] == ["Action.OpenUrl"]
    odd = teams.write(request_with(summary="{{{{{"), chat, True)
    assert "{{" not in json.dumps(odd["attachments"][0]["content"]["body"])


def test_other_languages_stay_whole():
    for text in ("\u0915\u094d\u200d\u0937", "\u05e9\u05dc\u05d5\u05dd", "Zo\u00eb \U0001f600"):
        assert clean(text, 50) == text
    assert clean(None, 5) == "" == clean(" \n ", 5)
    assert clean("a" * 20, 10) == "aaaa" + MARK


def test_a_long_text_fits_and_nobody_decides_about_a_part(tmp_path):
    chat = read(tmp_path, {})
    for long in ("&" * 1500, "x" * 5000, "\U0001f600" * 5000):
        request = request_with(summary=long, who="<" * 500)
        message = slack.write(request, chat, True, "security")
        assert all(1 <= len(one) <= 3000 for one in words_of(message))
        assert buttons_of(message) == [slack.OPEN]
        size = len(json.dumps(teams.write(request, chat, True), ensure_ascii=False).encode())
        assert size < 28_000


def test_nobody_decides_about_what_the_edge_has_shortened(tmp_path):
    chat = read(tmp_path, {})
    path = {"kind": "path", "value": "C:/" + "x" * 160, "labels": []}
    for short in (
        request_with(summary="Delete C:/a. Delete C:/b. And more."),
        request_with(effects=[{"type": "delete", "certainty": "exact", "target": path}]),
    ):
        assert buttons_of(slack.write(short, chat, True, "security")) == [slack.OPEN]


def test_who_decided(tmp_path):
    chat = read(tmp_path, {})
    one, two = ("security", "Sam <!here>", "approved"), ("legal", "Ada", "rejected")
    waits = slack.write(request_with(decisions=[one]), chat, True, "legal")
    assert "Other groups still have to decide." in words_of(waits)[-1]
    assert buttons_of(waits) == [slack.APPROVE, slack.REJECT, slack.OPEN]
    assert buttons_of(slack.write(request_with(decisions=[one]), chat, True, "security")) == [
        slack.OPEN
    ]
    over = slack.write(request_with("rejected", [one, two]), chat, False, "legal")
    assert words_of(over)[-1] == (
        "Approved by Sam &lt;!here&gt; for security. Rejected by Ada for legal."
    )
    assert buttons_of(over) == [slack.OPEN]
    assert result(request_with("expired")) == "This request is over."
    assert result(request_with()) == ""


# Sending


class Services:
    """A pretend Slack and a pretend workflow of Teams."""

    def __init__(self):
        self.asked, self.answers = [], {}

    def __call__(self, request):
        content = json.loads(request.content)
        name = request.url.path.rsplit("/", 1)[-1]
        self.asked.append((name, request, content))
        queue = self.answers.get(name)
        if queue:
            answer = queue.pop(0)
            if isinstance(answer, Exception):
                raise answer
            return answer
        if request.url.host == "slack.com":
            return httpx.Response(200, json={"ok": True, "channel": "C0SEC", "ts": "17.01"})
        return httpx.Response(202)

    @property
    def names(self):
        return [one[0] for one in self.asked]

    def client(self):
        return httpx.AsyncClient(transport=httpx.MockTransport(self), follow_redirects=False)


def test_a_message_for_slack(tmp_path):
    services = Services()
    settings = read(tmp_path, {ACME: {"slack": settings_of()}}).slack(ACME)
    place = asyncio.run(
        slack.Slack(services.client()).send(settings, "C0SEC", {"text": "t", "blocks": []})
    )
    _, request, content = services.asked[0]
    assert place == ("C0SEC", "17.01")
    assert str(request.url) == "https://slack.com/api/chat.postMessage"
    assert request.headers["authorization"] == f"Bearer {TOKEN}"
    assert content["unfurl_links"] is content["unfurl_media"] is content["mrkdwn"] is False
    assert (content["parse"], content["channel"]) == ("none", "C0SEC")


@pytest.mark.parametrize(
    ("answer", "says"),
    [
        (httpx.Response(302, headers={"location": "https://evil.example.com"}), "status 302"),
        (httpx.Response(500, text=TOKEN), "status 500"),
        (httpx.Response(200, text=TOKEN), "not JSON"),
        (httpx.Response(200, json=[]), "no reason"),
        (httpx.Response(200, json={"ok": 1}), "no reason"),
        (httpx.Response(200, json={"ok": False, "error": "invalid_auth"}), "invalid_auth"),
        (httpx.Response(200, json={"ok": False, "error": TOKEN}), "no reason"),
        (httpx.Response(200, json={"ok": True}), "where the message is"),
        (httpx.Response(200, content=b"x" * (2 << 20)), "too large"),
        (httpx.ConnectError(HOOK + TOKEN), "ConnectError"),
        (httpx.ReadTimeout(HOOK), "ReadTimeout"),
    ],
)
def test_an_answer_that_is_no_success(tmp_path, answer, says):
    services = Services()
    services.answers["chat.postMessage"] = [answer]
    settings = read(tmp_path, {ACME: {"slack": settings_of()}}).slack(ACME)
    with pytest.raises(SendError, match=says) as problem:
        asyncio.run(slack.Slack(services.client()).send(settings, "C0SEC", {}))
    assert TOKEN not in str(problem.value) and "http" not in str(problem.value)
    assert problem.value.__suppress_context__ or problem.value.__context__ is None
    assert len(services.asked) == 1


def test_the_pause_that_a_service_wants():
    for header, wait in {"30": 30, "": 0, "soon": 0, "-5": 0, "9" * 50: 0}.items():
        services = Services()
        services.answers["run"] = [httpx.Response(429, headers={"retry-after": header})]
        with pytest.raises(SendError) as problem:
            asyncio.run(teams.send(services.client(), HOOK, {}))
        assert problem.value.wait == wait


def test_teams_can_fail_with_status_200():
    services = Services()
    text = "It failed: Microsoft Teams endpoint returned HTTP error 429"
    services.answers["run"] = [httpx.Response(200, text=text)]
    with pytest.raises(SendError):
        asyncio.run(teams.send(services.client(), HOOK, {}))


def test_answers_go_only_to_slack():
    services = Services()
    for address in (
        None,
        "",
        "http://hooks.slack.com/x",
        "https://hooks.slack.com.example.net/x",
        "https://hooks.slack.com:444/x",
        "https://me@hooks.slack.com/x",
        "https://[::1/x",
        "https://127.0.0.1/x",
    ):
        with pytest.raises(SendError):
            asyncio.run(slack.Slack(services.client()).tell(address, "x"))
    assert services.asked == []


def test_the_real_client():
    client = web_client()
    assert client.follow_redirects is False and client.timeout.read == 5
    assert logging.getLogger("httpx").getEffectiveLevel() == logging.WARNING


# A press in Slack


class Database:
    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        self.tenant_id = tenant_id
        yield self


class SignIn:
    async def person(self, token):
        clients = {PASS: "pharos-dashboard", "edge": "pharos-edge", "old": ""}
        if token not in clients:
            raise NotSignedIn
        return Person(ACME, SAM, ("security",), frozenset(), clients[token])


@pytest.fixture
def api(tmp_path, monkeypatch):
    """The endpoints with pretend accounts. Only U0SAM is connected."""
    value = {
        ACME: {"slack": settings_of()},
        GLOBEX: {"slack": settings_of("T0GLOBEX", OTHER_SECRET)},
    }
    app, services = FastAPI(), Services()
    outside = SimpleNamespace(
        chat=read(tmp_path, value),
        database=Database(),
        sign_in=SignIn(),
        decision_clients=frozenset({"pharos-dashboard"}),
        slack=slack.Slack(services.client()),
    )
    app.state.services = outside
    app.include_router(chat_api.router, prefix="/api/v1")
    _add_errors(app)
    made = SimpleNamespace(outside=outside, services=services, decided=[], tried=[])
    made.problem, made.status, made.connects = None, "approved", "connected"
    made.approvers = ["security"]

    async def person_of(_, tenant_id, team_id, slack_user_id):
        if slack_user_id == "U0OLD":
            raise accounts.SignInAgainError
        known = (tenant_id, team_id, slack_user_id) == (ACME, "T0ACME", "U0SAM")
        return Person(ACME, SAM, ("security",), frozenset()) if known else None

    async def decide(connection, approval_id, person, decision, reason, source):
        if made.problem:
            raise made.problem
        made.decided.append((connection.tenant_id, approval_id, person.user_id, decision, source))
        by = {"id": SAM, "name": "Sam"}
        return {
            "approval_id": approval_id,
            "status": made.status,
            "person": {"id": "usr", "name": "Priya"},
            "summary": "Send a file",
            "agent": "codex",
            "effects": [{"type": "send_external", "certainty": "exact"}],
            "message": {"what": "a", "why": "b", "next": "c"},
            "approvers": made.approvers,
            "decisions": [{"approver": "security", "person": by, "decision": decision}],
        }

    async def connect(_, tenant_id, team_id, slack_user_id, name, code):
        made.tried.append((tenant_id, team_id, slack_user_id, name, code))
        if isinstance(made.connects, Exception):
            raise made.connects
        return made.connects

    monkeypatch.setattr(accounts, "person_of", person_of)

    async def name_of(*_):
        return "New Person"

    monkeypatch.setattr(accounts, "name_of", name_of)
    monkeypatch.setattr(accounts, "connect", connect)
    monkeypatch.setattr(approvals, "decide", decide)
    with TestClient(app, raise_server_exceptions=False) as client:
        made.client = client
        yield made


def signed(body, secret=SECRET, at=None):
    at = str(int(time.time()) if at is None else at)
    made = hmac.new(secret.encode(), b"v0:" + at.encode() + b":" + body, hashlib.sha256)
    return {
        "x-slack-request-timestamp": at,
        "x-slack-signature": "v0=" + made.hexdigest(),
        "content-type": "application/x-www-form-urlencoded",
    }


def send(api, payload, headers=None, **more):
    body = payload if isinstance(payload, bytes) else urlencode({"payload": json.dumps(payload)})
    body = body if isinstance(body, bytes) else body.encode()
    return api.client.post(
        "/api/v1/slack/actions", content=body, headers=headers or signed(body, **more)
    )


def press(action=slack.APPROVE, value=REQUEST, user="U0SAM", team="T0ACME", **more):
    return {
        "type": "block_actions",
        "team": {"id": team},
        "user": {"id": user, "username": "sam", "team_id": team},
        "trigger_id": "1.2.3",
        "response_url": ANSWER_AT,
        "actions": [{"action_id": action, "value": value, "type": "button"}],
        **more,
    }


def told(api):
    """Return what only the person who pressed can see."""
    name, _, content = api.services.asked[-1]
    assert (content["response_type"], content["replace_original"]) == ("ephemeral", "false")
    return content["text"]


@pytest.mark.parametrize(
    ("action", "decision"), [(slack.APPROVE, "approved"), (slack.REJECT, "rejected")]
)
def test_a_decision(api, action, decision):
    api.status = decision
    answer = send(api, press(action))
    assert (answer.status_code, answer.content) == (200, b"")
    assert api.decided == [(ACME, REQUEST, SAM, decision, "slack")]
    (_, request, content) = api.services.asked[0]
    assert (str(request.url), content["replace_original"]) == (ANSWER_AT, "true")
    assert buttons_of(content) == [slack.OPEN]
    assert words_of(content)[-1] == f"{decision.capitalize()} by Sam for security."
    assert "authorization" not in request.headers


def test_other_groups_still_have_to_decide(api):
    api.status, api.approvers = "pending", ["it", "security"]
    send(api, press())
    content = api.services.asked[0][2]
    # The other group can be in the same channel, so its buttons stay.
    assert buttons_of(content) == [slack.APPROVE, slack.REJECT, slack.OPEN]
    assert words_of(content)[-1].endswith("Other groups still have to decide.")


def test_who_may_send(api):
    body = urlencode({"payload": json.dumps(press())}).encode()
    good, now = signed(body), int(time.time())
    # The team belongs to another secret, in both directions.
    assert send(api, press(), secret=OTHER_SECRET).status_code == 401
    assert send(api, press(team="T0GLOBEX")).status_code == 401
    assert send(api, press(team="T0NOBODY")).status_code == 401
    assert send(api, press(), at=now - 400).status_code == 401
    assert send(api, press(), at=now + 400).status_code == 401
    assert send(api, body + b"&x=1", headers=good).status_code == 401
    for name in ("x-slack-signature", "x-slack-request-timestamp"):
        headers = {key: value for key, value in good.items() if key != name}
        assert send(api, body, headers=headers).status_code == 401
        twice = [*good.items(), (name, good[name])]
        assert send(api, body, headers=twice).status_code == 401
    assert send(api, press(team=None)).status_code == 401
    assert send(api, {**press(), "user": None}).status_code == 401
    assert api.decided == [] and api.services.asked == []


def test_strange_bodies(api):
    for body in (
        b"",
        b"x",
        b"payload=",
        b"payload=[]",
        b"payload=%ff",
        b"\xff\xfe",
        b"payload={}&payload={}",
        b"payload=" + b"[" * 100_000,
    ):
        assert send(api, body).status_code == 400, body[:30]
    assert send(api, b"x" * (300 << 10)).status_code == 413
    for payload in (
        press(actions=None),
        press(actions=[]),
        press(actions=[None]),
        press(actions=press()["actions"] * 2),
        press(slack.OPEN),
        press("something"),
        press(value="apr_1"),
        press(value=SAM),
        press(value={"a": 1}),
        {**press(), "type": "shortcut"},
        {**press(), "type": ["x"]},
        {**press(), "type": "view_submission", "view": {"callback_id": "other"}},
    ):
        answer = send(api, payload)
        assert (answer.status_code, answer.content) == (200, b""), payload
    assert api.decided == [] and api.services.asked == []


def test_nobody_can_send_without_a_file(api):
    api.outside.chat = None
    assert send(api, press()).status_code == 401


def test_an_unknown_account_is_asked_for_a_code(api):
    send(api, press(user="U0NEW"))
    name, request, content = api.services.asked[0]
    assert (name, content["trigger_id"]) == ("views.open", "1.2.3")
    assert request.headers["authorization"] == f"Bearer {TOKEN}"
    view = content["view"]
    assert f"{PAGES}/chat" in view["blocks"][0]["text"]["text"]
    assert len(view["title"]["text"]) <= 24 and len(view["submit"]["text"]) <= 24
    assert api.decided == []


def test_a_dialog_that_does_not_open(api, caplog):
    api.services.answers["views.open"] = [
        httpx.Response(200, json={"ok": False, "error": "expired_trigger_id"})
    ]
    send(api, press(user="U0NEW"))
    assert "Press the button again" in told(api)
    assert "expired_trigger_id" in caplog.text and TOKEN not in caplog.text


@pytest.mark.parametrize(
    ("problem", "words"),
    [
        (approvals.ApprovalNotThereError(), "cannot decide"),
        (approvals.ApprovalClosedError(), "nothing left to decide"),
        (TimeoutError(), "does not answer"),
        (ValueError(FILE), "does not answer"),
    ],
)
def test_plain_answers(api, caplog, problem, words):
    api.problem = problem
    assert send(api, press()).status_code == 200
    assert words in told(api) and len(api.services.asked) == 1
    assert FILE not in caplog.text


def test_who_cannot_decide_in_slack(api, tmp_path):
    send(api, press(user="U0OLD"))
    assert "Sign in" in told(api)
    guest = {"id": "U0SAM", "team_id": "T0GUEST"}  # from another company, in a shared channel
    send(api, {**press(), "user": guest})
    assert "Only people of the company" in told(api)
    api.outside.chat = read(tmp_path, {ACME: {"slack": settings_of(details=False)}})
    send(api, press())
    assert "Open the page" in told(api)
    assert api.decided == []


def submit(code="ABCD-EFGH-JKMN", **more):
    values = {slack.CODE_BLOCK: {slack.CODE: {"type": "plain_text_input", "value": code}}}
    view = {"callback_id": slack.CONNECT, "state": {"values": values}}
    user = {"id": "U0NEW", "username": "new.person"}
    return {
        "type": "view_submission", "team": {"id": "T0ACME"}, "user": user, "view": view, **more,
    }  # fmt: skip


def test_a_code_in_the_dialog(api):
    answer = send(api, submit()).json()
    assert answer["response_action"] == "update"
    assert "submit" not in answer["view"] and "as New Person." in json.dumps(answer)
    assert api.tried == [(ACME, "T0ACME", "U0NEW", "new.person", "ABCD-EFGH-JKMN")]
    for outcome, words in {
        "wrong": "wrong or too old",
        "too_many": "Too many",
        "taken": "connected already",
        OSError(): "does not answer",
    }.items():
        api.connects = outcome
        answer = send(api, submit()).json()
        assert answer["response_action"] == "errors"
        assert words in answer["errors"][slack.CODE_BLOCK]
    guest = {"id": "U0NEW", "team_id": "T0GUEST"}
    assert send(api, submit(user=guest)).status_code == 401
    send(api, submit(code="x" * 5000))
    assert api.tried[-1][-1] == ""
    assert api.services.asked == [] and api.decided == []


def test_the_own_account(api, monkeypatch):
    row = {"name": "sam", "connected_at": AT}

    async def account(*_):
        return row

    async def new_code(*_):
        return "ABCD-EFGH-JKMN", AT + timedelta(minutes=10)

    async def remove(*_):
        api.tried.append("removed")

    for name, one in (("account", account), ("new_code", new_code), ("remove", remove)):
        monkeypatch.setattr(accounts, name, one)

    def ask(method, path="", who=PASS):
        headers = {"Authorization": f"Bearer {who}"} if who else {}
        return api.client.request(method, f"/api/v1/chat-account{path}", headers=headers)

    for method, path in (("GET", ""), ("POST", "/code"), ("DELETE", "")):
        assert ask(method, path, who=None).status_code == 401
        assert ask(method, path, who="nobody").status_code == 401
    # An agent can get a token for the edge in the name of the person.
    for who in ("edge", "old"):
        assert ask("GET", who=who).status_code == 200
        assert ask("POST", "/code", who=who).status_code == 403
        assert ask("DELETE", who=who).status_code == 403
    assert api.tried == []
    shown = {"name": "sam", "connected_at": "2026-12-25T10:00:00.000Z"}
    assert ask("GET").json() == {"available": True, "slack": shown}
    assert ask("POST", "/code").json() == {
        "code": "ABCD-EFGH-JKMN",
        "expires_at": "2026-12-25T10:10:00.000Z",
    }
    assert ask("DELETE").status_code == 204 and api.tried == ["removed"]
    row, api.outside.chat = None, None
    assert ask("GET").json() == {"available": False, "slack": None}
    assert ask("POST", "/code").status_code == 409


# Codes


def test_a_code():
    kept = []

    class Connection:
        async def fetchval(self, _, *values):
            kept.append(values)
            return AT

    person = Person(ACME, SAM, (), frozenset())
    codes = {asyncio.run(accounts.new_code(Connection(), person))[0] for _ in range(200)}
    assert len(codes) == 200
    code = codes.pop()
    assert len(code.replace("-", "")) * 5 >= 40  # random bits
    assert not any(code in str(values) or code.replace("-", "") in str(values) for values in kept)
    # People may write it in their own way.
    assert accounts._hash(ACME, "ab0d-1fgh") == accounts._hash(ACME, " ABOD LFGH")
    assert accounts._hash(ACME, "X") != accounts._hash(GLOBEX, "X")
    accounts._hash(ACME, "\ud800")


def test_the_role_comes_from_the_last_sign_in():
    row = {"user_id": SAM, "groups": ["finance"], "security_role": True, "fresh": True}

    class Connection:
        async def fetchrow(self, *_):
            return row

    def find():
        return asyncio.run(accounts.person_of(Connection(), ACME, "T0ACME", "U0SAM"))

    assert find() == Person(ACME, SAM, ("finance",), frozenset({SECURITY_ROLE}))
    row["security_role"] = False
    assert find().roles == frozenset()
    row["fresh"] = False
    with pytest.raises(accounts.SignInAgainError):
        find()
    row = None
    assert find() is None


# The worker


class Table(Database):
    """approval_news in the memory, with the few questions of the worker."""

    def __init__(self):
        self.rows, self.requests, self.decisions, self.now, self.broken = [], {}, {}, 0.0, set()

    def add(self, kind="requested", approver="security", tenant_id=ACME, **more):
        row = {
            "tenant_id": tenant_id, "news_id": len(self.rows) + 1, "approval_id": REQUEST,
            "approver": approver, "kind": kind, "message_ref": None, "tries": 0,
            "next": 0.0, "sent": False, "old": False, **more,
        }  # fmt: skip
        self.rows.append(row)
        return row

    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        if tenant_id in self.broken:
            raise OSError(TOKEN)
        yield self

    async def fetchrow(self, query, tenant_id, *values):
        if "SKIP LOCKED" in query:
            for row in self.rows:
                if row["tenant_id"] == tenant_id and not row["sent"] and row["next"] <= self.now:
                    row["tries"] += 1
                    row["next"] = self.now + 60
                    return dict(row)
            return None
        if "kind = 'requested'" in query:
            for row in self.rows:
                if (row["kind"], row["approver"]) == ("requested", values[1]):
                    waits = not row["sent"] and row["next"] != float("inf")
                    return {"message_ref": row["message_ref"], "waits": waits}
            return None
        return self.requests.get(tenant_id)

    async def fetch(self, *_):
        return self.decisions.get(REQUEST, [])

    async def execute(self, query, tenant_id, news_id, *values):
        (row,) = [one for one in self.rows if one["news_id"] == news_id]
        assert row["tenant_id"] == tenant_id
        if "sent_at = now()" in query:
            row["sent"], row["message_ref"] = True, values[0]
        elif "infinity" in query:
            row["next"] = float("inf")
        else:
            row["message_ref"], row["next"] = values[0], self.now + values[1]


def stored(status="pending"):
    context = {"agent": "codex", "effects": [{"type": "delete", "certainty": "exact"}]}
    return {
        "status": status, "name": "Priya", "summary": FILE, "context": json.dumps(context),
    }  # fmt: skip


@pytest.fixture
def work(tmp_path):
    both = {"slack": settings_of(), "teams": {"channels": {"security": HOOK}}}
    chat = read(tmp_path, {ACME: both, GLOBEX: {"slack": settings_of("T0GLOBEX", OTHER_SECRET)}})
    made = SimpleNamespace(table=Table(), services=Services(), chat=chat)
    made.table.requests = {ACME: stored(), GLOBEX: stored()}
    made.worker = Worker(made.table, chat, made.services.client())
    made.once = lambda tenant_id=ACME: asyncio.run(made.worker.once(tenant_id))
    return made


def test_a_new_request_goes_to_both(work):
    row = work.table.add()
    assert work.once() >= 1
    assert sorted(work.services.names) == ["chat.postMessage", "run"]
    assert row["sent"]
    assert json.loads(row["message_ref"]) == {"slack": ["C0SEC", "17.01"], "teams": True}
    assert work.once() > 0 and len(work.services.asked) == 2


def test_what_is_not_sent(work):
    nobody = work.table.add(approver="finance")  # a group without a channel
    work.once()
    for status in ("approved", "rejected", "expired", "used"):
        work.table.requests[ACME] = stored(status)
        work.table.add()
        work.once()
    work.table.requests[ACME] = stored()
    work.table.decisions[REQUEST] = [("security", "Sam", "approved")]
    work.table.add()  # this group has decided
    work.once()
    work.table.requests = {}
    work.table.add()  # the request is gone
    work.once()
    work.table.add("closed", approver="finance")
    work.once()
    assert work.services.asked == []
    assert not nobody["sent"] and all(one["next"] == float("inf") for one in work.table.rows)


def test_one_service_is_away(work, caplog):
    row = work.table.add()
    work.services.answers["run"] = [httpx.ConnectError(HOOK)] * 3
    pauses = []
    for _ in range(3):
        work.once()
        pauses.append(row["next"] - work.table.now)
        work.table.now = row["next"]
    assert pauses == [5, 10, 20] and not row["sent"]
    work.once()
    # Slack got it only one time.
    assert row["sent"] and work.services.names.count("chat.postMessage") == 1
    assert "teams did not take a message for security: no answer: ConnectError" in caplog.text
    row["tries"], row["sent"], row["next"] = 500, False, 0
    row["message_ref"] = None
    work.services.answers["run"] = [httpx.Response(500)]
    work.once()
    assert row["next"] - work.table.now == 900


def test_a_wrong_password_is_seen_without_the_password(work, caplog):
    work.table.add()
    wrong = {"ok": False, "error": "invalid_auth"}
    work.services.answers["chat.postMessage"] = [httpx.Response(200, json=wrong)]
    work.services.answers["run"] = [httpx.Response(401)]
    work.once()
    assert f"{ACME}: slack did not take" in caplog.text and "invalid_auth" in caplog.text
    for private in (TOKEN, SECRET, HOOK, "flows.example.net", "sig=", FILE):
        assert private not in caplog.text


def test_the_wanted_pause_is_kept(work):
    first, second = work.table.add(), work.table.add(approver="legal")
    limit = httpx.Response(429, headers={"retry-after": "120"})
    work.services.answers["chat.postMessage"] = [limit]
    work.once()
    work.once()
    # The second message is for the same service, so nobody asks it.
    assert work.services.names == ["chat.postMessage", "run"]
    assert first["next"] == 120 and 110 < second["next"] < 120.001  # it is a sum of floats


def test_the_message_changes_after_a_decision(work):
    first = work.table.add()
    work.once()
    work.table.requests[ACME] = stored("approved")
    work.table.decisions[REQUEST] = [("security", "Sam", "approved")]
    closed = work.table.add("closed")
    work.once()
    name, _, content = work.services.asked[-1]
    assert (name, content["channel"], content["ts"]) == ("chat.update", "C0SEC", "17.01")
    assert buttons_of(content) == [slack.OPEN]
    assert words_of(content)[-1] == "Approved by Sam for security."
    assert closed["sent"] and first["sent"] and work.services.names.count("run") == 1


def test_a_decision_while_the_message_is_on_its_way(work):
    first = work.table.add(next=60.0)
    closed = work.table.add("closed")
    work.table.requests[ACME] = stored("rejected")
    assert work.once() == 0 and work.services.asked == [] and closed["next"] == 5
    first["message_ref"], first["sent"] = json.dumps({"slack": ["C0SEC", "1.1"]}), True
    work.table.now = 5
    work.once()
    assert work.services.names == ["chat.update"] and closed["sent"]


@pytest.mark.parametrize("error", ["message_not_found", "cant_update_message"])
def test_a_message_that_nobody_can_change(work, error):
    place = json.dumps({"slack": ["C0SEC", "1.1"]})
    work.table.add(sent=True, message_ref=place)
    work.table.requests[ACME] = stored("approved")
    closed = work.table.add("closed")
    answer = httpx.Response(200, json={"ok": False, "error": error})
    work.services.answers["chat.update"] = [answer]
    work.once()
    assert closed["next"] == float("inf")
    old = work.table.add("closed", old=True)
    work.services.answers["chat.update"] = [httpx.Response(500)]
    work.once()
    assert old["next"] == float("inf")


def test_a_line_that_nobody_can_read(work):
    work.table.requests[ACME] = {**stored(), "context": "{"}
    work.table.add()
    with pytest.raises(ValueError):
        work.once()
    work.table.requests[ACME] = stored()
    second = work.table.add(approver="legal")
    work.once()
    assert second["sent"]


def test_one_company_never_stops_another(work, caplog):
    work.table.broken.add(ACME)
    row = work.table.add(tenant_id=GLOBEX)

    async def run():
        stop = asyncio.Event()
        task = asyncio.create_task(work.worker.run(stop))
        async with asyncio.timeout(20):
            while not row["sent"]:
                await asyncio.sleep(0.01)
            stop.set()
            await task

    asyncio.run(run())
    assert f"{ACME}: the news wait: OSError" in caplog.text and TOKEN not in caplog.text


def test_a_sign_in_keeps_the_groups_and_one_role():
    kept = []

    class Connection(Database):
        async def execute(self, query, *values):
            kept.append((query, values))

        async def fetchval(self, *_):
            return SAM

    sign_in = SignInReal(Connection(), None)
    for roles in ([SECURITY_ROLE, "pharos-admin"], ["pharos-admin"], None):
        claims = {"sub": "s", "name": "Sam", "groups": ["it"], "roles": roles}
        person = asyncio.run(sign_in._remember(ACME, claims))
        assert person.roles == frozenset(roles or ())
    # Slack never gets another role than this one.
    assert [values[6] for _, values in kept] == [True, False, False]
    assert "interval '1 hour'" in kept[0][0]
