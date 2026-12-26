"""Evidence without databases. The live test has the queries, the limits and the times."""

import asyncio
import importlib.util
import json
import sys
from datetime import UTC, datetime
from types import ModuleType, SimpleNamespace

import httpx
import pytest
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from fastapi import FastAPI
from fastapi.testclient import TestClient
from test_objects import Store, client, settings

if importlib.util.find_spec("pharos_server.incidents") is None:
    # Stands in for the module of incidents while it is not there yet.
    sys.modules["pharos_server.incidents"] = ModuleType("pharos_server.incidents")
    sys.modules["pharos_server.incidents"].add_history = None

from pharos_server import accesslog, evidence
from pharos_server.api import evidence as endpoints
from pharos_server.api.app import _add_errors
from pharos_server.api.callers import ADMIN, SECURITY
from pharos_server.evidence import Cleaner, Evidence, EvidenceError, Keys, NotWantedError
from pharos_server.ids import new_id
from pharos_server.settings import SettingsError
from pharos_server.signin import Device, NotSignedIn, Person

COMPANY, OTHER, DEVICE = new_id("ten"), new_id("ten"), new_id("dev")
INCIDENT, EVIDENCE, EVENT = new_id("inc"), new_id("evd"), new_id("evt")
OLD, NEW = "old-" * 10, "new-" * 10  # secrets of the server, made up
MARKER = "marker-7f3a"  # stands for content
TOKEN = "ghp_" + "a1B2c3D4e5F6" * 3  # made up
REASON = {"Pharos-Reason": "Looking into incident 12"}
AT = datetime(2026, 12, 25, 10, tzinfo=UTC)
PEOPLE = {
    name: Person(COMPANY, new_id("usr"), (), frozenset(roles), made_for)
    for name, roles, made_for in (
        ("priya", (SECURITY,), "pharos-dashboard"),  # the incident is about her
        ("sam", (SECURITY,), "pharos-dashboard"),
        ("edge", (SECURITY,), "pharos"),  # signed in through pharos-edge
        ("ada", (ADMIN,), "pharos-dashboard"),
    )
}
PRIYA = PEOPLE["priya"].user_id


class SignIn:
    async def person(self, token):
        if token not in PEOPLE:
            raise NotSignedIn
        return PEOPLE[token]

    async def device(self, token):
        if token not in ("device", "other"):
            raise NotSignedIn
        return Device(COMPANY, DEVICE if token == "device" else new_id("dev"), PRIYA, (), b"")  # noqa: S105


class Database:
    """One row, and what was written down, in the order in which it was saved."""

    def __init__(self, steps):
        self.steps, self.about = steps, PRIYA
        self.row = {
            "evidence_id": EVIDENCE,
            "incident_id": INCIDENT,
            "event_id": EVENT,
            "user_id": PRIYA,
            "status": "wanted",
            "wrapped_key": None,
            "stored_at": None,
        }

    def company(self, tenant_id):
        assert tenant_id == COMPANY
        return self

    async def __aenter__(self):
        self.waiting = []
        return self

    async def __aexit__(self, kind, *_):
        if kind is None:
            self.steps += self.waiting

    async def companies_with_old_evidence(self):
        return [COMPANY]

    def _asked(self, evidence_id, device_id):
        mine = self.row and (evidence_id, device_id) == (EVIDENCE, DEVICE)
        return bool(mine and self.row["status"] == "wanted")

    async def fetchrow(self, query, tenant_id, *values):
        if "JOIN incidents" in query:
            found = self.row and values == (INCIDENT, EVIDENCE)
            return {**self.row, "about": self.about} if found else None
        return dict(self.row) if self._asked(*values) else None

    async def fetchval(self, query, tenant_id, evidence_id, device_id, *values):
        if query.startswith("SELECT"):
            return self.row and self.row["status"]
        if not self._asked(evidence_id, device_id):
            return None
        if "COALESCE" in query:
            self.row["wrapped_key"] = self.row["wrapped_key"] or values[0]
            return self.row["wrapped_key"]
        if "'not_held'" in query:
            self.row["status"] = "not_held"
        else:
            names = ("kind", "size", "cut")
            self.row |= dict(zip(names, values, strict=True)) | {"status": "stored"}
            self.row["stored_at"] = AT
        return 1

    async def fetch(self, query, *_):
        left = self.row and (
            self.row["status"] == "deleted"
            or (self.row["status"] == "not_held" and self.row["wrapped_key"])
        )
        return [dict(self.row)] if left else []

    async def execute(self, query, *values):
        if "access_log" in query:
            line = dict(zip(accesslog.COLUMNS, values, strict=True))
            names = ("tenant_id", "user_id", "owner_id", "reason", "evidence_id")
            self.waiting.append(("log", *(line[name] for name in names)))
        elif query == evidence._OLD:
            self.row |= {"status": "deleted", "wrapped_key": None}
        elif "DELETE FROM evidence" in query:
            self.row = None
        elif "SET wrapped_key = NULL" in query:
            self.row["wrapped_key"] = None


@pytest.fixture
def made(monkeypatch):
    steps, store = [], Store()
    database = Database(steps)

    async def add_history(connection, tenant_id, incident_id, kind, by, **parts):
        connection.waiting.append(("history", tenant_id, incident_id, kind, by, parts))

    def answer(request):
        steps.append((request.method,))
        return store(request)

    monkeypatch.setattr(endpoints, "add_history", add_history)
    objects = client(answer)
    outside = SimpleNamespace(
        database=database,
        sign_in=SignIn(),
        decision_clients={"pharos-dashboard"},
        evidence=Evidence(database, objects, Keys(NEW)),
    )
    app = FastAPI()
    app.state.services = outside
    app.include_router(endpoints.router, prefix="/api/v1")
    _add_errors(app)
    return SimpleNamespace(
        web=TestClient(app, raise_server_exceptions=False),
        cleaner=Cleaner(database, objects),
        objects=objects,
        store=store,
        database=database,
        steps=steps,
        outside=outside,
    )


def send(made, content, who="device", evidence_id=EVIDENCE):
    return made.web.post(
        f"/api/v1/evidence/{evidence_id}",
        content=content if isinstance(content, bytes) else json.dumps(content),
        headers={"Authorization": f"Bearer {who}"},
    )


def look(made, who="sam", headers=REASON, incident_id=INCIDENT):
    return made.web.get(
        f"/api/v1/incidents/{incident_id}/evidence/{EVIDENCE}",
        headers={"Authorization": f"Bearer {who}", **headers},
    )


def held(text=MARKER, **changes):
    return {"held": True, "kind": "input", "text": text, "cut": False, **changes}


def only(store):
    (content,) = store.objects.values()
    return content


# Keys


def test_a_key_opens_only_where_it_belongs():
    keys, key, bound = Keys(NEW), AESGCM.generate_key(256), b"place"
    wrapped = keys.wrap(key, COMPANY, bound)
    assert len(wrapped) == 68  # the migration checks it
    assert keys.unwrap(wrapped, COMPANY, bound) == key
    assert wrapped != keys.wrap(key, COMPANY, bound)
    changed = wrapped[:-1] + bytes([wrapped[-1] ^ 1])
    for one, tenant_id, place in (
        (wrapped, OTHER, bound),
        (wrapped, COMPANY, b"other"),
        (changed, COMPANY, bound),
        (wrapped[:9], COMPANY, bound),
    ):
        with pytest.raises(EvidenceError, match="was changed"):
            keys.unwrap(one, tenant_id, place)


def test_the_secret_can_be_replaced():
    key = AESGCM.generate_key(256)
    before = Keys(OLD).wrap(key, COMPANY, b"")
    both = Keys(NEW, OLD)
    assert both.unwrap(before, COMPANY, b"") == key
    assert Keys(NEW).unwrap(both.wrap(key, COMPANY, b""), COMPANY, b"") == key
    with pytest.raises(EvidenceError, match="does not have the secret"):
        Keys(NEW).unwrap(before, COMPANY, b"")
    for secrets in (("short",), (NEW, "short"), (NEW, f"{OLD}, x")):
        with pytest.raises(SettingsError) as problem:
            Keys(*secrets)
        assert NEW not in str(problem.value)


# What a device sends


def test_the_content_is_stored_encrypted_and_shown_again(made):
    text = f"{MARKER} \0 \u202e 你好 <script>"
    assert send(made, held(text, kind="answer", cut=True)).json() == {"status": "stored"}
    row = made.database.row
    assert (row["status"], row["kind"], row["cut"]) == ("stored", "answer", True)
    assert row["size"] == len(text.encode())
    assert list(made.store.objects) == [f"evidence/{COMPANY}/{EVIDENCE}"]
    assert MARKER.encode() not in only(made.store) + row["wrapped_key"]
    assert look(made).json() == {
        "evidence_id": EVIDENCE,
        "event_id": EVENT,
        "kind": "answer",
        "text": text,
        "cut": True,
        "stored_at": "2026-12-25T10:00:00.000Z",
    }


def test_only_the_device_that_was_asked_can_answer_and_only_once(made):
    assert send(made, held(), "other").status_code == 404
    assert send(made, held(), evidence_id=new_id("evd")).status_code == 404
    assert send(made, held(), "sam").status_code == 401
    assert send(made, held(), evidence_id="evd_x").status_code == 422
    assert not made.steps
    assert send(made, held()).status_code == 200
    first = only(made.store)
    assert send(made, held("another text")).status_code == 404
    assert send(made, {"held": False}).status_code == 404
    assert only(made.store) == first


def test_a_device_can_have_nothing(made):
    assert send(made, {"held": False}).json() == {"status": "not_held"}
    assert made.database.row["status"] == "not_held"
    assert send(made, held()).status_code == 404
    assert look(made).status_code == 409
    assert not made.steps


@pytest.mark.parametrize(
    ("content", "status"),
    [
        (b"{", 422),
        (b"[]", 422),
        (b'{"held": "true"}', 422),
        (b'{"held": true}', 422),
        (b'{"held": true, "kind": "input", "text": "\\ud800", "cut": false}', 422),
        (held(kind="page"), 422),
        (held(cut=None), 422),
        (held("x" * (256 << 10)), 200),
        (held("x" * ((256 << 10) + 1)), 413),
        (held("é" * ((128 << 10) + 1)), 413),  # bytes count, not letters
        (b" " * (2 << 20), 413),
    ],
    ids=range(11),
)
def test_the_form_and_the_size(made, content, status):
    answer = send(made, content)
    assert answer.status_code == status
    assert made.database.row["status"] == ("stored" if status == 200 else "wanted")
    assert bool(made.store.objects) == (status == 200)


def test_a_password_that_the_edge_missed_is_replaced(made):
    assert send(made, held(f"before {TOKEN} after {TOKEN}")).status_code == 200
    assert look(made).json()["text"] == "before [SECRET] after [SECRET]"
    many = " ".join(f"{TOKEN}{number:05}" for number in range(6000))
    assert TOKEN not in evidence.without_secrets(many)


def test_the_store_is_away_and_the_next_try_works(made):
    made.store.away = httpx.ConnectError("no")
    assert send(made, held()).status_code == 503
    assert made.database.row["status"] == "wanted"
    made.store.away = None
    assert send(made, held("second try")).status_code == 200
    assert look(made).json()["text"] == "second try"


def test_two_answers_at_the_same_moment(made):
    """Whichever object stays, the one key that was kept opens it."""
    device = Device(COMPANY, DEVICE, PRIYA, (), b"")

    async def both():
        inside = made.outside.evidence
        row = await inside.asked(device, EVIDENCE)
        answers = [inside.keep(device, row, "input", text, False) for text in ("one", "two")]
        found = await asyncio.gather(*answers, return_exceptions=True)
        return found, await inside.read(COMPANY, made.database.row)

    found, content = asyncio.run(both())
    assert sorted(map(type, found), key=str) == sorted([type(None), NotWantedError], key=str)
    assert content["text"] in ("one", "two")


def test_an_answer_that_was_given_up_meanwhile_leaves_no_object(made):
    put = made.objects.put

    async def slow(name, content):
        await put(name, content)
        made.database.row = None  # the incident was deleted at this moment

    made.objects.put = slow
    assert send(made, held()).status_code == 404
    assert made.store.objects == {}


# Who reads it


def test_the_reason_is_saved_before_anything_is_read(made):
    send(made, held())
    made.steps.clear()
    assert look(made).status_code == 200
    sam = PEOPLE["sam"].user_id
    assert made.steps == [
        ("log", COMPANY, sam, PRIYA, REASON["Pharos-Reason"], EVIDENCE),
        ("GET",),
        ("history", COMPANY, INCIDENT, "evidence_seen", sam, {"text": EVENT}),
    ]


def test_who_may_not_look(made):
    send(made, held())
    made.steps.clear()
    for who, status in (("ada", 403), ("edge", 403), ("priya", 403), ("nobody", 401)):
        assert look(made, who).status_code == status
    for reason in ({}, {"Pharos-Reason": "short"}, {"Pharos-Reason": "a line%0Aand another"}):
        assert look(made, headers=reason).status_code == 403
    assert look(made, incident_id=new_id("inc")).status_code == 404
    # An incident of a device names nobody, but the event still belongs to somebody.
    made.database.about = None
    assert look(made, "priya").status_code == 403
    assert not made.steps


def test_changed_content_is_not_shown(made, caplog):
    send(made, held())
    (name,) = made.store.objects
    good = made.store.objects[name]
    for bad in (good[:-1] + bytes([good[-1] ^ 1]), b"", good[:20], b"{}" * 20):
        made.store.objects[name] = bad
        answer = look(made)
        assert answer.status_code == 500
        assert answer.json()["title"] == "This evidence was changed, so it is not shown."
    made.store.objects.clear()
    assert "not in the object store" in look(made).json()["title"]
    assert EVIDENCE in caplog.text
    for private in (MARKER, REASON["Pharos-Reason"], "47614"):
        assert private not in caplog.text
    assert not [one for one in made.steps if one[0] == "history"]  # nobody saw anything


def test_evidence_cannot_be_moved_to_another_event(made):
    send(made, held())
    made.database.row["event_id"] = new_id("evt")
    assert look(made).status_code == 500


def test_the_store_is_away_while_somebody_reads(made):
    send(made, held())
    made.store.away = httpx.ReadTimeout("no")
    assert look(made).status_code == 503


# Off, and old


def test_without_a_store_evidence_is_off(made, monkeypatch):
    made.outside.evidence = None
    assert send(made, held()).status_code == 404
    assert look(made).status_code == 404
    monkeypatch.delenv("PHAROS_STORE_URL", raising=False)

    async def ask():  # the connection is never used
        await evidence.want(None, COMPANY, INCIDENT, [(EVENT, PRIYA, DEVICE)])
        return await evidence.wanted(None, COMPANY, DEVICE)

    assert asyncio.run(ask()) == []
    nothing = settings(store_url="")
    assert evidence.open_evidence(nothing, None) is None
    assert evidence.open_cleaner(nothing, None) is None
    with pytest.raises(SettingsError, match="PHAROS_EVIDENCE_SECRET"):
        evidence.open_evidence(settings(), None)


def test_each_event_is_asked_for_once(monkeypatch):
    monkeypatch.setenv("PHAROS_STORE_URL", "https://s3.example.com")
    asked = []

    class Connection:
        async def execute(self, query, *values):
            asked.append((query, values))

    one, two = (EVENT, PRIYA, DEVICE), (new_id("evt"), PRIYA, DEVICE)
    asyncio.run(evidence.want(Connection(), COMPANY, INCIDENT, []))
    assert not asked
    asyncio.run(evidence.want(Connection(), COMPANY, INCIDENT, [one, two, one]))
    query, (tenant_id, incident_id, ids, *rest) = asked[-1]
    assert query == evidence._WANT
    assert (tenant_id, incident_id, len(set(ids))) == (COMPANY, INCIDENT, 2)
    assert rest == [[EVENT, two[0]], [PRIYA] * 2, [DEVICE] * 2]


def test_old_evidence_is_deleted_also_when_the_store_was_away(made, caplog):
    send(made, held())
    made.store.away = httpx.ConnectError("no")

    async def tidy():
        task = asyncio.create_task(evidence.keep_tidy(made.cleaner.tidy))
        async with asyncio.timeout(10):
            while "deleted later" not in caplog.text:
                await asyncio.sleep(0.01)
        assert not task.done()
        task.cancel()

    asyncio.run(tidy())
    # The object is still there, but its key is gone.
    assert (made.database.row["status"], made.database.row["wrapped_key"]) == ("deleted", None)
    assert made.store.objects
    made.store.away = None
    asyncio.run(made.cleaner.tidy())
    assert made.store.objects == {}
    assert made.database.row is None
