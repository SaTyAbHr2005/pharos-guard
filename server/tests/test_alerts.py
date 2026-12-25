"""Alerts about incidents, with a small mail server and a pretend receiver.

The live test has the rest: the queries in PostgreSQL.
"""

import asyncio
import base64
import contextlib
import email
import email.policy
import json
import re
import socket
import ssl
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from datetime import UTC, datetime, timedelta
from email.utils import format_datetime
from ipaddress import ip_address
from pathlib import Path
from types import SimpleNamespace

import httpx
import pytest
from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec

from pharos_server.alerts import mail, webhook
from pharos_server.alerts.config import EmailSettings, read_alerts
from pharos_server.alerts.message import make_alert, make_more, read_titles, subject, text
from pharos_server.chat.config import ChatConfigError
from pharos_server.chat.web import SendError
from pharos_server.ids import new_id
from pharos_server.workers import alerts as worker
from pharos_server.workers.alerts import Worker

ROOT = Path(__file__).parents[2]
ACME, GLOBEX, INCIDENT = new_id("ten"), new_id("ten"), new_id("inc")
PAGES = "https://pharos.example.com"
# Made up, and built from pieces
SECRET, PASSWORD = "a1b2" * 8, "-".join(("made", "up", "7f3a"))
HOOK, SECOND_HOOK = "https://hooks.example.com/pharos?key=Zz9", "https://hooks.example.net/two"
TO, SECOND = "security@example.com", "second@example.com"
AT = datetime(2026, 12, 25, 17, 41, 9, 120000, tzinfo=UTC)
TITLES = read_titles()
PACKED = "Private data was packed and then something was sent outside"
OTHER = "Private data was read with one agent, and another one sent something outside"


def email_of(**changes):
    return {
        "host": "127.0.0.1", "port": 465, "user": "pharos", "password": PASSWORD,
        "from": "pharos@example.com", "to": [TO], **changes,
    }  # fmt: skip


def company(**changes):
    return {
        "min_severity": "medium",
        "webhooks": [{"url": HOOK, "secret": SECRET}],
        **changes,
    }


def read(tmp_path, value):
    path = tmp_path / "alerts.json"
    path.write_text(value if isinstance(value, str) else json.dumps(value), encoding="utf-8")
    return read_alerts(path)


def found(**changes):
    return {
        "rules": ["leak.other_agent@1", "leak.packed@1"], "severity": "high", "sessions": 2,
        "events": 5, "first_at": AT, "last_at": AT + timedelta(minutes=5), "name": "Priya",
        "agents": ["codex", "claude_code"], **changes,
    }  # fmt: skip


def alert_of(kind="opened", details=False, **changes):
    return make_alert(kind, INCIDENT, found(**changes), TITLES, PAGES, details)


# The file


def test_a_good_file(tmp_path):
    made = read(tmp_path, {ACME: company(email=email_of(to=[TO, SECOND]), details=True)})[ACME]
    assert made.severities == ["critical", "high", "medium"]
    places = made.destinations(ACME)
    assert [one.place for one in places] == ["email 1", "email 2", "webhook 1"]
    assert places == made.destinations(ACME) and places != made.destinations(GLOBEX)
    for one in places:
        assert re.fullmatch(r"(email|webhook):[0-9a-f]{32}", one.name)
    for private in (PASSWORD, SECRET, HOOK):
        assert private not in repr(made)


@pytest.mark.parametrize(
    ("value", "place"),
    [
        ("{", "not JSON"),
        ('{"a": 1, "a": 2}', "twice"),
        ([], "wrong at"),
        ({"acme": company()}, "?"),
        ({ACME: {"min_severity": "medium"}}, ACME),  # no address at all
        ({ACME: company(webhooks=[])}, ACME),
        ({ACME: company(min_severity="huge")}, "min_severity"),
        ({ACME: {"webhooks": company()["webhooks"]}}, "min_severity"),
        ({ACME: company(details="yes")}, "details"),
        ({ACME: company(**{PASSWORD: 1})}, "?"),
        ({ACME: company(webhooks=[{"url": HOOK, "secret": "short"}])}, "secret"),
        ({ACME: company(webhooks=[{"url": HOOK, "secret": SECRET + "\n"}])}, "secret"),
        ({ACME: company(webhooks=[{"url": HOOK, "secret": SECRET}] * 2)}, ACME),
        *(
            ({ACME: company(webhooks=[{"url": one, "secret": SECRET}])}, "url")
            for one in (
                "", "http://hooks.example.com/x", "http://127.0.0.1/x", "ftp://example.com",
                f"https://me:{PASSWORD}@example.com/x", "https://me@example.com/x",
                "https://:@example.com/x", "https://example.com/a b", "https://[::1/x",
                "https://example.com:x/", "https://", "https://example.com/\r\nX: 1",
            )
        ),
        *(
            ({ACME: company(email=email_of(to=[one]))}, "to")
            for one in (
                "", "security", "a@b@example.com", f"{TO}, {SECOND}", f"Sam <{TO}>",
                f"{TO}\r\nBcc: {SECOND}", f"{TO}\n", "a b@example.com", ".a@example.com",
                "a@-example.com", "ä@example.com",
            )
        ),
        ({ACME: company(email=email_of(to=[]))}, "to"),
        ({ACME: company(email=email_of(to=[TO, TO.upper()]))}, ACME),
        ({ACME: company(email=email_of(to=[f"a{n}@example.com" for n in range(21)]))}, "to"),
        ({ACME: company(email=email_of(port=0))}, "port"),
        ({ACME: company(email=email_of(port="465"))}, "port"),
        ({ACME: company(email=email_of(host="smtp.example.com/x"))}, "host"),
        ({ACME: company(email=email_of(user=""))}, "user"),
        ({ACME: company(email=email_of(password=""))}, "password"),
        ({ACME: company(email=email_of(password=PASSWORD + "\r\n"))}, "password"),
        ({ACME: company(email={**email_of(), "tls": False})}, "?"),
        ({ACME: company(email={**email_of(), "sender": TO})}, "?"),
    ],
)  # fmt: skip
def test_a_wrong_file(tmp_path, value, place):
    with pytest.raises(ChatConfigError) as problem:
        read(tmp_path, value)
    said = str(problem.value)
    assert place in said and "alerts file" in said
    for private in (PASSWORD, SECRET, "example.com", "example.net"):
        assert private not in said


def test_no_file(tmp_path):
    with pytest.raises(ChatConfigError, match="no alerts file: FileNotFoundError"):
        read_alerts(tmp_path / "none.json")


def test_the_example_file_has_to_be_filled_in(tmp_path):
    value = json.loads((ROOT / "deploy/alerts.example.json").read_text(encoding="utf-8"))
    with pytest.raises(ChatConfigError, match="password.*user.*secret.*url"):
        read(tmp_path, value)
    (one,) = value.values()
    one["email"] |= {"user": "pharos", "password": PASSWORD}
    one["webhooks"] = [{"url": HOOK, "secret": SECRET}]
    assert len(read(tmp_path, value)) == 1


# The message


def test_an_alert_holds_only_what_the_contract_names():
    alert = alert_of()
    assert alert == {
        "type": "opened",
        "incident_id": INCIDENT,
        "severity": "high",
        "title": PACKED,  # the most severe rule, and not the first one
        "rules": [
            {"id": "leak.other_agent", "version": 1, "title": OTHER},
            {"id": "leak.packed", "version": 1, "title": PACKED},
        ],
        "sessions": 2,
        "events": 5,
        "first_at": "2026-12-25T17:41:09.120Z",
        "last_at": "2026-12-25T17:46:09.120Z",
        "url": f"{PAGES}/incidents/{INCIDENT}",
    }
    assert subject(alert) == f"High: {PACKED}"
    for part in (PACKED, OTHER, "Sessions: 2", "2026-12-25 17:41 UTC", alert["url"]):
        assert part in text(alert)
    assert "Priya" not in str(alert) + text(alert) and "Codex" not in str(alert) + text(alert)


def test_with_details():
    alert = alert_of("worse", details=True)
    assert (alert["person"], alert["agents"]) == ("Priya", ["Claude Code", "OpenAI Codex"])
    assert "Person: Priya\nAgents: Claude Code, OpenAI Codex\n" in text(alert)
    # An incident of a device has no person. An agent that is not known is not repeated.
    alert = alert_of(details=True, name=None, agents=["my\r\nagent"])
    assert (alert["person"], alert["agents"]) == (None, ["An agent"])
    assert "Person" not in text(alert)


@pytest.mark.parametrize(
    "name",
    ["Priya\r\nBcc: x@example.net", "Priya\u2028Severity: low", "Pri\u202eya\x00", "P" * 5000],
)
def test_a_name_can_hold_anything(name):
    alert = alert_of(details=True, name=name)
    settings = EmailSettings(**email_of())
    message = mail.write(settings, TO, "1.a", alert)
    back = email.message_from_bytes(message.as_bytes(), policy=email.policy.default)
    assert back["Subject"] == f"High: {PACKED}" and back["Bcc"] is None
    (line,) = [one for one in back.get_content().splitlines() if one.startswith("Person: ")]
    assert len(line) <= 110 and "\u202e" not in line and "\x00" not in line
    assert back.get_content().count("Severity: ") == 1 + ("Severity" in name)
    assert max(map(len, message.as_bytes().split(b"\r\n"))) <= 998


def test_a_rule_that_is_not_known():
    alert = alert_of(rules=["gap.new_one@x"], details=True)
    assert alert["title"] == "Something happened that somebody should look at"
    assert alert["rules"][0]["version"] is None
    assert alert_of(rules=[])["title"] == alert["title"]


def test_one_message_for_many():
    alert = make_more({"high": 10, "critical": 2}, PAGES)
    assert alert.keys() - {"more"} == alert_of().keys()
    assert (alert["severity"], alert["more"]) == ("critical", {"critical": 2, "high": 10})
    assert subject(alert) == "Critical: 12 more incidents"
    assert "- critical: 2\n- high: 10\n" in text(alert) and f"{PAGES}/incidents\n" in text(alert)
    assert subject(make_more({"low": 1}, PAGES)) == "Low: 1 more incident"


# Web requests


class Receiver:
    """A pretend receiver. Each address has its own answers."""

    def __init__(self):
        self.asked, self.answers = [], {}

    def __call__(self, request):
        address = str(request.url)
        self.asked.append((address, request.headers, request.content))
        queue = self.answers.get(address)
        answer = queue.pop(0) if queue else httpx.Response(204)
        if isinstance(answer, Exception):
            raise answer
        return answer

    @property
    def alerts(self):
        return [json.loads(body) for _, _, body in self.asked]

    def client(self):
        return httpx.AsyncClient(transport=httpx.MockTransport(self), follow_redirects=True)


def hook(tmp_path):
    return read(tmp_path, {ACME: company()})[ACME].webhooks[0]


def test_the_signature_with_the_example_of_the_documents(tmp_path, monkeypatch):
    page = (ROOT / "docs/alerts.md").read_text(encoding="utf-8")
    (code,) = re.findall(r"```python\n(.*?)```", page, re.S)
    example = {}
    exec(code, example)  # noqa: S102 - our own document
    check = example["is_from_pharos"]
    receiver = Receiver()
    alert = alert_of(details=True, name="Zoë")
    asyncio.run(webhook.send(receiver.client(), hook(tmp_path), alert))
    ((address, headers, body),) = receiver.asked
    signature = headers["pharos-signature"]
    assert address == HOOK and headers["content-type"] == "application/json"
    assert json.loads(body) == alert and "Zoë".encode() in body
    assert check(SECRET, signature, body)
    assert not check(SECRET, signature, body + b" ")
    assert not check(SECRET[::-1], signature, body)
    moved = re.sub(r"t=(\d+)", lambda one: f"t={int(one[1]) + 1}", signature)
    for wrong in ("", "t=,v1=", moved, signature + "0", signature.replace("v1", "v0")):
        assert not check(SECRET, wrong, body)
    later = time.time() + 301
    monkeypatch.setattr(time, "time", lambda: later)
    assert not check(SECRET, signature, body)


def test_a_known_signature():
    # Made with: printf '1766685600.{}' | openssl dgst -sha256 -hmac <the secret>
    made = "a3737d016a5be5f49caedf2956ae864a422ca47c29c41cd4efb4d9892995ffeb"
    assert webhook.sign(SECRET, b"{}", 1766685600) == f"t=1766685600,v1={made}"


@pytest.mark.parametrize(
    ("answer", "says", "hopeless"),
    [
        (httpx.Response(302, headers={"location": SECOND_HOOK}), "status 302", False),
        (httpx.Response(307, headers={"location": SECOND_HOOK}), "status 307", False),
        (httpx.Response(400, text=SECRET), "status 400", False),
        (httpx.Response(410), "status 410", True),
        (httpx.Response(500), "status 500", False),
        (httpx.ConnectError(HOOK + SECRET), "no answer: ConnectError", False),
        (httpx.ReadTimeout(HOOK), "no answer: ReadTimeout", False),
        (httpx.InvalidURL(HOOK), "no answer: InvalidURL", False),
    ],
)
def test_an_answer_that_is_no_success(tmp_path, answer, says, hopeless):
    receiver = Receiver()
    receiver.answers[HOOK] = [answer]
    with pytest.raises(SendError) as problem:
        asyncio.run(webhook.send(receiver.client(), hook(tmp_path), alert_of()))
    assert (str(problem.value), problem.value.hopeless) == (says, hopeless)
    assert problem.value.__suppress_context__ or problem.value.__context__ is None
    assert len(receiver.asked) == 1  # nobody followed the redirect


def test_the_pause_that_a_receiver_wants(tmp_path):
    soon = format_datetime(datetime.now(UTC) + timedelta(seconds=90), usegmt=True)
    past = format_datetime(datetime.now(UTC) - timedelta(days=9), usegmt=True)
    waits = {"30": 30, soon: 90, past: 0, "": 0, "soon": 0, "-5": 0, "9" * 50: 0}
    for status in (429, 503):
        for header, wait in waits.items():
            receiver = Receiver()
            answer = httpx.Response(status, headers={"retry-after": header})
            receiver.answers[HOOK] = [answer]
            with pytest.raises(SendError) as problem:
                asyncio.run(webhook.send(receiver.client(), hook(tmp_path), alert_of()))
            assert abs(problem.value.wait - wait) < 3


def test_a_huge_or_slow_answer(tmp_path, monkeypatch):
    read_parts = []

    class Endless(httpx.AsyncByteStream):
        async def __aiter__(self):
            while True:
                read_parts.append(1)
                yield b"x" * 1000

    receiver = Receiver()
    receiver.answers[HOOK] = [httpx.Response(200, stream=Endless())]
    asyncio.run(webhook.send(receiver.client(), hook(tmp_path), alert_of()))
    assert read_parts == []

    async def slow(_):
        await asyncio.sleep(30)

    monkeypatch.setattr(webhook, "_TIME", 0.05)
    client = httpx.AsyncClient(transport=httpx.MockTransport(slow))
    with pytest.raises(SendError, match="TimeoutError"):
        asyncio.run(webhook.send(client, hook(tmp_path), alert_of()))


# Email


@pytest.fixture(scope="module")
def certificates(tmp_path_factory):
    """A certificate for 127.0.0.1 that is its own issuer, made for this run."""
    folder, key = tmp_path_factory.mktemp("tls"), ec.generate_private_key(ec.SECP256R1())
    name = x509.Name([x509.NameAttribute(x509.NameOID.COMMON_NAME, "mail.test")])
    now = datetime.now(UTC)

    def make(host):
        made = (
            x509.CertificateBuilder()
            .subject_name(name)
            .issuer_name(name)
            .public_key(key.public_key())
            .serial_number(x509.random_serial_number())
            .not_valid_before(now - timedelta(hours=1))
            .not_valid_after(now + timedelta(hours=1))
            .add_extension(x509.SubjectAlternativeName([host]), critical=False)
            .add_extension(x509.BasicConstraints(ca=True, path_length=None), critical=True)
            .sign(key, hashes.SHA256())
        )
        return made.public_bytes(serialization.Encoding.PEM)

    secret = key.private_bytes(
        serialization.Encoding.PEM,
        serialization.PrivateFormat.PKCS8,
        serialization.NoEncryption(),
    )
    made = SimpleNamespace(good=folder / "good.txt", other=folder / "other.txt")
    made.good.write_bytes(make(x509.IPAddress(ip_address("127.0.0.1"))) + secret)
    made.other.write_bytes(make(x509.DNSName("other.test")) + secret)
    return made


class MailServer:
    """A mail server that knows as much as these tests need."""

    def __init__(self, certificate, implicit):
        self.implicit, self.offers, self.starts = implicit, True, "220 go"
        self.refused, self.after_data, self.hangs = {}, "250 ok", False
        self.seen, self.plain, self.messages, self.connections = [], [], [], 0
        self.context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        self.context.load_cert_chain(certificate)
        self.socket = socket.create_server(("127.0.0.1", 0))
        self.port = self.socket.getsockname()[1]
        self.end = threading.Event()
        threading.Thread(target=self._accept, daemon=True).start()

    def close(self):
        self.end.set()
        self.socket.close()

    def _accept(self):
        while True:
            try:
                connection, _ = self.socket.accept()
            except OSError:
                return
            self.connections += 1
            connection.settimeout(10)
            threading.Thread(target=self._serve, args=(connection,), daemon=True).start()

    def _serve(self, connection):
        with contextlib.suppress(OSError):
            if self.implicit:
                connection = self.context.wrap_socket(connection, server_side=True)
            self._talk(connection, self.implicit)
        connection.close()

    def _talk(self, connection, safe):
        file = connection.makefile("rb")

        def say(line):
            connection.sendall(line.encode() + b"\r\n")

        if self.hangs:
            self.end.wait(10)
            return
        say("220 mail.test")
        to = None
        while line := file.readline():
            words = line.decode().strip()
            (self.seen if safe else self.plain).append(words)
            word = words.split()[0].upper()
            if word == "EHLO":
                starts = ["250-STARTTLS"] if self.offers and not safe else []
                say("\r\n".join(["250-mail.test", *starts, "250 AUTH PLAIN"]))
            elif word == "STARTTLS":
                say(self.starts)
                if self.starts.startswith("220"):
                    connection = self.context.wrap_socket(connection, server_side=True)
                    file, safe = connection.makefile("rb"), True
            elif word == "AUTH":
                right = base64.b64decode(words.split()[2]) == f"\0pharos\0{PASSWORD}".encode()
                say("235 ok" if right else f"535 wrong {words}")
            elif word == "RCPT":
                to = words.partition("<")[2].partition(">")[0]
                say(self.refused.get(to, "250 ok"))
            elif word == "DATA":
                say("354 go")
                data = b""
                while (part := file.readline()) != b".\r\n":
                    data += part
                if self.after_data.startswith("250"):
                    self.messages.append((to, data))
                say(self.after_data)
            else:
                say("221 bye" if word == "QUIT" else "250 ok")
                if word == "QUIT":
                    return


@pytest.fixture
def mails(certificates, monkeypatch):
    """Start mail servers. The certificate is trusted for this test only."""
    started = []

    def start(implicit=True, certificate="good", trusted=True):
        path = getattr(certificates, certificate)
        server = MailServer(path, implicit)
        started.append(server)
        if implicit:
            monkeypatch.setattr(mail, "_IMPLICIT", server.port)
        if trusted:
            real = ssl.create_default_context
            monkeypatch.setattr(mail, "_context", lambda: real(cafile=path))
        return server

    yield start
    for one in started:
        one.close()


def deliver(server, to=(TO,), **changes):
    settings = EmailSettings(**email_of(port=server.port, to=list(to), **changes))
    letters = {one: f"7.{number}" for number, one in enumerate(to)}

    async def run():
        with ThreadPoolExecutor(1) as pool:
            return await mail.send(pool, settings, letters, alert_of())

    return {one: problem and str(problem) for one, problem in asyncio.run(run()).items()}


@pytest.mark.parametrize("implicit", [True, False])
def test_an_email_over_tls(mails, implicit):
    server = mails(implicit)
    assert deliver(server, (TO, SECOND)) == {TO: None, SECOND: None}
    assert [one for one, _ in server.messages] == [TO, SECOND] and server.connections == 1
    # Without TLS, nothing but the wish for TLS was said, and not the name of this computer.
    assert server.plain == ([] if implicit else ["ehlo example.com", "STARTTLS"])
    message = email.message_from_bytes(server.messages[0][1], policy=email.policy.default)
    assert (message["From"], message["To"]) == ("pharos@example.com", TO)
    assert message["Subject"] == f"High: {PACKED}"
    assert message["Message-ID"] == "<7.0@example.com>"
    assert message["Auto-Submitted"] == "auto-generated"
    assert abs(message["Date"].datetime.timestamp() - time.time()) < 60
    assert message.get_content_type() == "text/plain" and not message.is_multipart()
    assert message.get_content().replace("\r\n", "\n") == text(alert_of())
    assert SECOND.encode() not in server.messages[0][1]


def test_never_without_tls(mails):
    server = mails(implicit=False)
    server.offers = False
    assert deliver(server) == {TO: "SMTPNotSupportedError"}
    server.offers, server.starts = True, "454 not now"
    assert deliver(server) == {TO: "SMTPResponseException, status 454"}
    assert server.messages == [] and "AUTH" not in str(server.plain) + str(server.seen)


@pytest.mark.parametrize("implicit", [True, False])
def test_a_certificate_that_nobody_trusts(mails, implicit):
    server = mails(implicit, trusted=False)
    assert deliver(server) == {TO: "SSLCertVerificationError"}
    server = mails(implicit, certificate="other")  # trusted, but for another name
    assert deliver(server) == {TO: "SSLCertVerificationError"}
    assert server.seen == server.messages == []


def test_a_wrong_address_does_not_stop_the_others(mails):
    server = mails()
    server.refused[TO] = f"550 no {TO} here"
    assert deliver(server, (TO, SECOND)) == {TO: "SMTPRecipientsRefused, status 550", SECOND: None}
    server.refused, server.after_data = {}, "554 no"
    assert deliver(server) == {TO: "SMTPDataError, status 554"}


def test_a_wrong_password(mails):
    server = mails()
    wrong = PASSWORD[::-1]
    assert deliver(server, password=wrong) == {TO: "SMTPAuthenticationError, status 535"}


def test_a_mail_server_that_is_away_or_hangs(mails, monkeypatch):
    server = mails()
    monkeypatch.setattr(mail, "_STEP", 0.2)
    server.hangs = True
    assert deliver(server) == {TO: "SMTPServerDisconnected"}
    # The limit for everything together
    monkeypatch.setattr(mail, "_STEP", 1.0)
    monkeypatch.setattr(mail, "_TIME", 0.1)
    assert deliver(server) == {TO: "no answer: TimeoutError"}
    server.close()
    monkeypatch.setattr(mail, "_TIME", 60.0)
    assert deliver(server)[TO]


# The worker


class Table:
    """incident_news in the memory, with the questions of the worker."""

    def __init__(self):
        self.rows, self.now, self.broken, self.found = [], 0.0, set(), {INCIDENT: found()}

    def add(self, kind="opened", severity="high", tenant_id=ACME, **more):
        row = {
            "tenant_id": tenant_id, "news_id": len(self.rows) + 1, "incident_id": INCIDENT,
            "kind": kind, "severity": severity, "made": self.now, "sent": None, "tries": 0,
            "next": self.now, "done": [], **more,
        }  # fmt: skip
        self.rows.append(row)
        return row

    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        if tenant_id in self.broken:
            raise OSError(HOOK)
        yield self

    def of(self, tenant_id):
        return [one for one in self.rows if one["tenant_id"] == tenant_id]

    @staticmethod
    def leads(row):
        return f"more:{row['news_id']}" in row["done"]

    async def execute(self, query, tenant_id, *values):
        rows, never = self.of(tenant_id), float("inf")
        if query is worker._SKIP:
            for one in rows:
                if one["sent"] is None and one["severity"] not in values[0]:
                    one["next"] = never
        elif query is worker._GATHER:
            waiting = [one for one in rows if one["sent"] is None and one["next"] <= self.now]
            for number, one in enumerate(waiting):
                one["done"] = [*one["done"], f"more:{waiting[0]['news_id']}"]
                one["next"] = never if number else self.now
        else:
            assert query is worker._FINISH
            news_id, done, sent, pause = values
            (row,) = [one for one in rows if one["news_id"] == news_id]
            row["done"] = list(done)
            if sent and row["sent"] is None:
                row["sent"] = self.now
            row["next"] = never if pause is None else self.now + pause

    async def fetchval(self, query, tenant_id):
        assert query is worker._GIVE_UP
        old = [
            one
            for one in self.of(tenant_id)
            if one["next"] < float("inf") and one["made"] < self.now - 86400
        ]
        for one in old:
            one["next"] = float("inf")
        return len(old)

    async def fetchrow(self, query, tenant_id, *values):
        rows = self.of(tenant_id)
        if query is worker._STATE:
            near = [
                one
                for one in rows
                if (one["sent"] is None and one["next"] < float("inf"))
                or (one["sent"] is not None and one["sent"] > self.now - 600)
            ]
            sent = sum(one["sent"] is not None for one in near)
            return {"sent": sent, "quiet": any(map(self.leads, near))}
        if query is worker._INCIDENT:
            return self.found.get(values[0])
        assert query is worker._TAKE
        ready = [
            one
            for one in rows
            if one["next"] <= self.now and (values[0] or one["sent"] is not None or self.leads(one))
        ]
        rank = ["critical", "high", "medium", "low"].index
        if not ready:
            return None
        row = min(ready, key=lambda one: (rank(one["severity"]), one["news_id"]))
        row["tries"] += 1
        row["next"] = self.now + 180
        return dict(row)

    async def fetch(self, query, tenant_id, mark):
        assert query is worker._MORE
        severities = [one["severity"] for one in self.of(tenant_id) if mark in one["done"]]
        return [{"severity": s, "incidents": severities.count(s)} for s in set(severities)]


@pytest.fixture
def work(tmp_path, monkeypatch):
    """The worker with the pretend table and receiver. The clock is the one of the table."""
    both = [{"url": HOOK, "secret": SECRET}, {"url": SECOND_HOOK, "secret": SECRET}]
    value = {ACME: company(webhooks=both), GLOBEX: company()}
    made = SimpleNamespace(table=Table(), receiver=Receiver())
    monkeypatch.setattr(worker, "time", SimpleNamespace(monotonic=lambda: made.table.now))

    def start(value=value):
        made.worker = Worker(made.table, read(tmp_path, value), PAGES, made.receiver.client())

    def once(tenant_id=ACME):
        return asyncio.run(made.worker.once(tenant_id))

    def drain(seconds=0):
        """Work like the loop does, until this much time is over."""
        end = made.table.now + seconds
        while (pause := once()) != worker._IDLE or made.table.now < end:
            made.table.now += pause

    made.start, made.once, made.drain = start, once, drain
    start()
    return made


def test_an_alert_goes_to_every_address_once(work):
    row = work.table.add()
    assert work.once() == worker._BETWEEN
    assert sorted(one[0] for one in work.receiver.asked) == sorted([HOOK, SECOND_HOOK])
    assert work.receiver.alerts[0]["title"] == PACKED
    assert row["sent"] == 0 and row["next"] == float("inf") and len(row["done"]) == 2
    assert "example" not in str(row["done"])
    assert work.once() == worker._IDLE and len(work.receiver.asked) == 2


def test_one_address_is_away(work, caplog):
    row = work.table.add()
    work.receiver.answers[HOOK] = [httpx.ConnectError(HOOK)] * 3
    pauses = []
    for number in range(3):
        if number == 1:
            work.start()  # the table knows who has it, also after a restart
        work.once()
        pauses.append(row["next"] - work.table.now)
        work.table.now = row["next"]
    assert pauses == [30, 60, 120]
    work.once()
    asked = [one[0] for one in work.receiver.asked]
    assert asked.count(SECOND_HOOK) == 1 and asked.count(HOOK) == 4
    assert row["next"] == float("inf") and len(row["done"]) == 2
    assert f"{ACME}: webhook 1 did not take an alert: no answer: ConnectError" in caplog.text
    for private in ("example", SECRET, PACKED, "Priya", INCIDENT):
        assert private not in caplog.text


def test_the_pauses_end_after_a_day(work, caplog):
    row = work.table.add()
    for one in (HOOK, SECOND_HOOK):
        work.receiver.answers[one] = [httpx.Response(500) for _ in range(500)]
    pauses = set()
    while row["next"] < float("inf"):
        work.once()
        if row["next"] < float("inf"):
            pauses.add(row["next"] - work.table.now)
            work.table.now = row["next"]
    assert max(pauses) == 1800 and 86400 <= work.table.now <= 86400 + 1801
    assert row["sent"] is None
    assert caplog.text.count(f"{ACME}: gave up 1 alerts that waited for 24 hours") == 1
    asked = len(work.receiver.asked)
    work.table.now += 9999
    assert work.once() == worker._IDLE and len(work.receiver.asked) == asked


def test_an_address_that_is_gone(work):
    row = work.table.add()
    work.receiver.answers[HOOK] = [httpx.Response(410)]
    work.once()
    assert row["next"] == float("inf") and row["sent"] is not None
    work.table.add()  # only that alert was stopped
    work.table.now += 1
    work.once()
    assert [one[0] for one in work.receiver.asked].count(HOOK) == 2


def test_the_wanted_pause_is_kept(work):
    first, second = work.table.add(), work.table.add()
    work.receiver.answers[HOOK] = [httpx.Response(503, headers={"retry-after": "300"})]
    work.once()
    work.once()
    # The second alert is for the same address, so nobody asks it.
    assert [one[0] for one in work.receiver.asked].count(HOOK) == 1
    assert first["next"] == second["next"] == 300
    work.table.now = 300
    work.once()
    assert [one[0] for one in work.receiver.asked].count(HOOK) == 2
    third = work.table.add()
    work.receiver.answers[HOOK] = [httpx.Response(503, headers={"retry-after": "90000"})]
    work.table.now = 301
    work.once()
    work.once()
    assert max(one["next"] - 301 for one in (second, third) if one["next"] < 9e9) == 3600


def test_the_lowest_severity(work):
    below = [work.table.add(severity="low"), work.table.add("reopened", severity="low")]
    assert work.once() == worker._IDLE and work.receiver.asked == []
    assert all(one["next"] == float("inf") and one["sent"] is None for one in below)
    work.table.add("worse", severity="medium")
    work.once()
    assert {one["type"] for one in work.receiver.alerts} == {"worse"}


def test_an_incident_that_is_gone(work):
    row = work.table.add(incident_id=new_id("inc"))
    assert work.once() == 0
    assert work.receiver.asked == [] and row["next"] == float("inf")


def types(work, address=HOOK):
    return [json.loads(body)["type"] for one, _, body in work.receiver.asked if one == address]


def test_many_incidents_at_once(work):
    for number in range(100):
        work.table.add(severity="critical" if number in (50, 99) else "medium")
    work.table.found[INCIDENT] = found(severity="critical")
    work.drain()
    assert types(work) == types(work, SECOND_HOOK) == ["opened"] * 20 + ["more"]
    # The worst ones came first, so none of them is in the one for many.
    assert work.receiver.alerts[-1]["more"] == {"medium": 80}
    assert all(one["next"] == float("inf") for one in work.table.rows)
    # The next one waits, and then it is an alert of its own.
    more = work.table.now
    late = work.table.add()
    work.drain(1300)
    assert types(work)[21:] == ["opened"] and late["sent"] >= more + 599


def test_alerts_that_never_end(work):
    for _ in range(500):
        work.table.add()
        work.once()
        work.table.now += 6
    sent = [one["sent"] for one in work.table.rows if one["sent"] is not None]
    for start in range(0, 3000, 50):
        assert sum(start <= one < start + 600 for one in sent) <= 21
    assert types(work).count("more") >= 3


def test_the_one_for_many_is_tried_again(work):
    for _ in range(30):
        work.table.add()
    work.receiver.answers[HOOK] = [httpx.Response(204) for _ in range(20)] + [httpx.Response(500)]
    work.drain()
    work.table.add()
    work.table.now += 40
    work.start()  # after a restart too
    work.drain()
    assert types(work) == ["opened"] * 20 + ["more"] * 2
    assert types(work, SECOND_HOOK) == ["opened"] * 20 + ["more"]
    assert [one["more"] for one in work.receiver.alerts[-3:]] == [{"high": 10}] * 3


def test_an_address_that_comes_back_is_not_flooded(work):
    # For an hour it is away, and the other address gets everything.
    work.receiver.answers[HOOK] = [httpx.Response(500) for _ in range(10000)]
    for _ in range(30):
        work.table.add()
        work.drain(120)
    work.receiver.answers.clear()
    before = len(types(work))
    work.drain(500)
    assert len(types(work)) - before <= 21


def test_email_and_web_request(work, mails):
    server = mails()
    server.refused[TO] = "451 later"
    mail_settings = email_of(port=server.port, to=[TO, SECOND])
    work.start({ACME: company(email=mail_settings, details=True)})
    row = work.table.add()
    work.once()
    assert [one for one, _ in server.messages] == [SECOND] and len(row["done"]) == 2
    server.refused.clear()
    work.table.now = row["next"]
    work.once()
    assert [one for one, _ in server.messages] == [SECOND, TO] and len(work.receiver.asked) == 1
    ids = [re.search(rb"Message-ID: (\S+)", one)[1] for _, one in server.messages]
    assert ids[0] != ids[1] and b"Person: Priya" in server.messages[0][1]


def test_a_surprise_keeps_what_the_others_got(work, monkeypatch, caplog):
    async def broken(*_):
        raise ZeroDivisionError(PASSWORD)

    monkeypatch.setattr(mail, "send", broken)
    work.start({ACME: company(email=email_of())})
    row = work.table.add()
    work.once()
    assert len(row["done"]) == 1 and row["next"] == 30
    assert "email 1 did not take an alert: it broke" in caplog.text
    assert PASSWORD not in caplog.text


def test_one_company_never_stops_another(work, caplog):
    work.table.broken.add(ACME)
    row = work.table.add(tenant_id=GLOBEX)

    async def run():
        stop = asyncio.Event()
        task = asyncio.create_task(work.worker.run(stop))
        async with asyncio.timeout(20):
            while row["sent"] is None:
                await asyncio.sleep(0.01)
            stop.set()
            await task

    asyncio.run(run())
    assert f"{ACME}: the news wait: OSError" in caplog.text and "example" not in caplog.text
