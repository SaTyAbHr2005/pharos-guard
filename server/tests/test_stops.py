"""The stop switch and the orders for a device, without databases."""

import json
import logging
import time
from datetime import UTC, datetime, timedelta
from types import SimpleNamespace

import pytest
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from fastapi import FastAPI
from fastapi.testclient import TestClient
from incident_tables import COMPANY, DEVICE, MIA, PRIYA, SAM, START, SignIn, Tables
from test_incident_api import ask, put

from pharos_server import evidence, stops
from pharos_server.api import devices
from pharos_server.api import incidents as incident_endpoints
from pharos_server.api import stops as endpoints
from pharos_server.api.app import _add_errors
from pharos_server.envelopes import (
    BUNDLE,
    DEVICE_ORDERS,
    EVENT_BATCH,
    EnvelopeError,
    ServerKeys,
    open_envelope,
    raw_public,
    seal,
)
from pharos_server.ids import new_id
from pharos_server.signin import Device

SESSION = new_id("ses")
REASON = "It sends files to a strange place"
KEY = "ghp_" + "a1B2c3D4e5F6" * 3  # made up
WRONG = {"title": "The request does not have the right form.", "status": 422}
SERVER_KEY, DEVICE_KEY = Ed25519PrivateKey.generate(), Ed25519PrivateKey.generate()
THIS = {"kind": "session", "session_id": SESSION, "user_id": PRIYA, "reason": REASON}
AGENT = {"kind": "agent", "agent": "claude_code", "reason": REASON}


class ThisDevice(SignIn):
    async def device(self, token):
        return Device(COMPANY, DEVICE, PRIYA, ("finance",), raw_public(DEVICE_KEY))


@pytest.fixture
def api(monkeypatch):
    tables = Tables()
    tables.sessions = {(SESSION, PRIYA, "codex"), (new_id("ses"), PRIYA, "my own agent")}
    for name, does in (("listed", tables.listed), ("wanted", tables.evidence_wanted)):
        monkeypatch.setattr(evidence, name, does, raising=False)

    class Events:
        async def steps(self, *_):
            return []

    app = FastAPI()
    app.state.services = SimpleNamespace(
        database=tables, sign_in=ThisDevice(), history=Events(),
        keys=ServerKeys((SERVER_KEY,), b"k" * 32), queue=None,
        decision_clients=frozenset({"pharos-dashboard"}),
    )  # fmt: skip
    for one in (endpoints, devices, incident_endpoints):
        app.include_router(one.router, prefix="/api/v1")
    _add_errors(app)
    client = TestClient(app, raise_server_exceptions=False)
    client.tables = tables
    return client


def stop(api, person="sam", **what):
    return ask(api, "POST", "/stops", person, what)


def lift(api, stop_id, person="sam", reason="It was a mistake"):
    return ask(api, "POST", f"/stops/{stop_id}/lift", person, {"reason": reason})


def test_stop_a_session_and_let_it_go_on(api):
    made = stop(api, **THIS)
    assert made.status_code == 201
    found = made.json()
    assert found == {
        "stop_id": found["stop_id"], "kind": "session", "session_id": SESSION,
        "user": {"id": PRIYA, "name": "Priya"}, "agent": None, "reason": REASON,
        "by": {"id": SAM, "name": "Sam"}, "at": "2026-12-25T10:00:00.000Z",
        "lifted_by": None, "lifted_at": None,
    }  # fmt: skip
    again = stop(api, "mia", **THIS | {"reason": "Another reason for it"})
    assert (again.status_code, again.json()) == (200, found)
    assert api.tables.log == [
        ("Sam", "make_stop", None, found["stop_id"], SESSION, PRIYA, REASON, []),
        # Nothing was made, but Mia saw it.
        ("Mia", "list_stops", None, found["stop_id"], SESSION, PRIYA, None, []),
    ]
    done = lift(api, found["stop_id"], "mia")
    assert done.status_code == 200 and done.json()["lifted_by"] == {"id": MIA, "name": "Mia"}
    assert api.tables.log[2][:2] == ("Mia", "lift_stop") and len(api.tables.log) == 3
    assert lift(api, found["stop_id"]).json() == done.json()  # nothing left to do
    assert [one[:2] for one in api.tables.log[3:]] == [("Sam", "list_stops")]
    # Later it can be stopped again, and that is another stop.
    assert stop(api, **THIS).json()["stop_id"] != found["stop_id"]


def test_stop_an_agent(api):
    for_all, for_one = stop(api, **AGENT), stop(api, **AGENT, user_id=PRIYA)
    assert for_all.status_code == for_one.status_code == 201
    assert for_all.json()["user"] is None and for_one.json()["user"]["name"] == "Priya"
    assert stop(api, **AGENT | {"agent": "my own agent"}).status_code == 201
    unknown = stop(api, **AGENT | {"agent": "claude code"})
    assert unknown.status_code == 422 and "claude" not in unknown.text


def test_what_pharos_only_watches_cannot_be_stopped(api):
    """A stop that does nothing would be worse than none."""
    watched = new_id("ses")
    api.tables.sessions.add((watched, PRIYA, "chatgpt"))
    api.tables.watched.add("chatgpt")
    for what in (THIS | {"session_id": watched}, AGENT | {"agent": "chatgpt"}):
        answer = stop(api, **what)
        assert answer.status_code == 422 and "cannot stop it" in answer.text
    assert api.tables.stops == {} and api.tables.log == []


def test_what_is_not_there(api):
    for change in ({"session_id": new_id("ses")}, {"user_id": SAM}, {"incident_id": new_id("inc")}):
        assert stop(api, **THIS | change).status_code == 404, change
    assert stop(api, **AGENT, user_id=new_id("usr")).status_code == 404
    assert lift(api, new_id("stp")).status_code == 404
    assert api.tables.stops == {} and api.tables.log == []


@pytest.mark.parametrize(
    "what",
    [
        {}, {"kind": "agent", "reason": REASON}, {"kind": "session", "reason": REASON},
        {**THIS, "user_id": None}, {**THIS, "agent": "codex"}, {**AGENT, "session_id": SESSION},
        {**THIS, "reason": "short"}, {**THIS, "reason": "x" * 301}, {**THIS, "reason": " " * 20},
        {**THIS, "reason": "a        " + " " * 9}, {**AGENT, "agent": "private\0"},
        {**THIS, "kind": "all"}, {**THIS, "incident_id": "private"}, {**AGENT, "agent": "x" * 257},
    ],
)  # fmt: skip
def test_wrong_stops(api, what):
    assert stop(api, **what).json() == WRONG
    assert api.tables.stops == {}


def test_nobody_lifts_a_stop_about_themself(api):
    mine = stop(api, "mia", **AGENT, user_id=SAM).json()["stop_id"]
    assert lift(api, mine).status_code == 403
    assert api.tables.stops[mine]["lifted_at"] is None
    assert lift(api, mine, "mia").status_code == 200
    # One for the whole company is about everybody. Otherwise nobody could ever lift it.
    everybody = stop(api, **AGENT).json()["stop_id"]
    assert lift(api, everybody).status_code == 200


def test_who_may_ask(api):
    made = stop(api, **THIS).json()["stop_id"]
    for method, path in (("GET", ""), ("POST", ""), ("POST", f"/{made}/lift")):
        for person, status in (("priya", 403), ("ada", 403), ("stranger", 401), (None, 401)):
            answer = ask(api, method, f"/stops{path}", person, b"x")
            assert answer.status_code == status, (method, path, person)
        edge = ask(api, method, f"/stops{path}", "sam at the edge", b"x")
        assert edge.status_code == (200 if method == "GET" else 403)
    assert api.tables.stops[made]["lifted_at"] is None


def test_the_incident_says_it(api):
    made, about_sam = put(api, session_ids=[SESSION]), put(api, user=SAM)
    other = stop(api, **THIS, incident_id=made).json()["stop_id"]
    lift(api, other)
    kinds = [(one[1], one[2], one[3], one[4], one[5]) for one in api.tables.history]
    assert kinds == [
        ("stop", SAM, REASON, None, SESSION), ("lift", SAM, "It was a mistake", SESSION, None)
    ]  # fmt: skip
    plain = stop(api, **THIS).json()["stop_id"]  # not made for the incident, but in its session
    found = ask(api, "GET", f"/incidents/{made}").json()["stops"]
    assert [one["stop_id"] for one in found] == [other, plain]
    # The incident is about Priya, and a stop because of it can be about somebody else.
    third = stop(api, **AGENT, user_id=MIA, incident_id=made).json()["stop_id"]
    ask(api, "GET", f"/incidents/{made}")
    assert (api.tables.log[-1][5], api.tables.log[-1][-1]) == (PRIYA, [MIA])
    del api.tables.stops[third]
    # It would be a change of an incident about oneself.
    assert stop(api, **AGENT, incident_id=about_sam).status_code == 403
    assert len(api.tables.stops) == 2
    # The incident can be gone when the stop is lifted.
    late = stop(api, **AGENT, incident_id=made).json()["stop_id"]
    del api.tables.incidents[made]
    lines = len(api.tables.history)
    assert lift(api, late).status_code == 200 and len(api.tables.history) == lines


def test_passwords_in_a_reason(api, caplog):
    caplog.set_level(logging.DEBUG)
    made = stop(api, **THIS | {"reason": f"It sent {KEY}"}).json()
    assert made["reason"] == "It sent [SECRET]"
    lift(api, made["stop_id"], reason=f"The key {KEY} is changed")
    assert KEY not in str(api.tables.log) + str(api.tables.stops) + caplog.text


def test_the_limit(api, monkeypatch):
    assert stops.MOST_OPEN == 1000
    monkeypatch.setattr(stops, "MOST_OPEN", 1)
    first = stop(api, **THIS)
    assert stop(api, **AGENT).status_code == 409
    assert stop(api, **THIS).status_code == 200  # it is there already
    lift(api, first.json()["stop_id"])
    assert stop(api, **AGENT).status_code == 201


def test_the_list(api):
    made = []
    for user in (None, PRIYA, SAM):
        api.tables.now += timedelta(minutes=1)
        made.append(stop(api, "mia", **AGENT, user_id=user).json()["stop_id"])
    lift(api, made[0])
    api.tables.log.clear()
    page = ask(api, "GET", "/stops?limit=1").json()
    assert set(page) == {"stops", "next_cursor"}
    assert [one["stop_id"] for one in page["stops"]] == [made[2]]
    rest = ask(api, "GET", "/stops", params={"cursor": page["next_cursor"]}).json()
    assert [one["stop_id"] for one in rest["stops"]] == [made[1]] and rest["next_cursor"] is None
    lifted = ask(api, "GET", "/stops?status=lifted").json()["stops"]
    assert [one["stop_id"] for one in lifted] == [made[0]]
    assert len(ask(api, "GET", "/stops?status=all").json()["stops"]) == 3
    # The first page has only the one about Sam. The lifted one is about the whole company.
    lines = [("Sam", "list_stops", one) for one in ([PRIYA], [], [PRIYA])]
    assert [(*one[:2], one[-1]) for one in api.tables.log] == lines
    for wrong in ("limit=0", "limit=201", "status=x", "cursor=x"):
        assert ask(api, "GET", f"/stops?{wrong}").status_code == 422


# The orders


def batch(api):
    body = {"tenant_id": COMPANY, "device_id": DEVICE, "events": []}
    data = seal(EVENT_BATCH, json.dumps(body).encode(), [("", DEVICE_KEY)])
    answer = ask(api, "POST", "/event-batches", "device", data)
    assert answer.status_code == 200, answer.text
    return answer.json()


def opened(answer):
    envelope = open_envelope(json.dumps(answer["orders"]).encode())
    return json.loads(envelope.verify(DEVICE_ORDERS, [raw_public(SERVER_KEY)]))


def test_the_orders_in_the_answer(api):
    session = stop(api, **THIS).json()["stop_id"]
    everybody = stop(api, **AGENT).json()["stop_id"]
    stop(api, "mia", **AGENT, user_id=SAM)  # not the person of this device
    answer = batch(api)
    assert set(answer) == {"accepted", "bundle_version", "groups", "orders"}
    assert set(answer["orders"]) == {"payload", "payloadType", "signatures"}
    found = opened(answer)
    assert found == {
        "tenant_id": COMPANY, "device_id": DEVICE, "issued_at": "2026-12-25T10:00:00.000Z",
        "stops": [
            {"stop_id": session, "kind": "session", "session_id": SESSION, "agent": None},
            {"stop_id": everybody, "kind": "agent", "session_id": None, "agent": "claude_code"},
        ],
        "evidence_hours": 0, "evidence_wanted": [],
    }  # fmt: skip
    lift(api, session)
    assert [one["stop_id"] for one in opened(batch(api))["stops"]] == [everybody]
    # They are not a bundle, and only the key of the server counts.
    envelope = open_envelope(json.dumps(answer["orders"]).encode())
    for kind, key in ((BUNDLE, SERVER_KEY), (DEVICE_ORDERS, DEVICE_KEY)):
        with pytest.raises(EnvelopeError):
            envelope.verify(kind, [raw_public(key)])


def test_each_answer_is_newer_than_the_last_one(api):
    times = [opened(batch(api))["issued_at"] for _ in range(3)]  # in the same millisecond
    api.tables.now = START - timedelta(hours=1)  # the clock of the database goes back
    times += [opened(batch(api))["issued_at"] for _ in range(3)]
    api.tables.now = START + timedelta(hours=1)
    times.append(opened(batch(api))["issued_at"])
    assert times == sorted(set(times)) and times[-1] == "2026-12-25T11:00:00.000Z"


def test_wanted_evidence(api, monkeypatch):
    monkeypatch.setenv("PHAROS_STORE_URL", "http://127.0.0.1:1")
    api.tables.held = [
        {"evidence_id": new_id("evd"), "event_id": new_id("evt"), "more": 1} for _ in range(60)
    ]
    assert opened(batch(api))["evidence_wanted"] == []  # it is off
    api.tables.hours = 24
    found = opened(batch(api))
    assert found["evidence_hours"] == 24 and len(found["evidence_wanted"]) == 50
    assert set(found["evidence_wanted"][0]) == {"evidence_id", "event_id"}


def test_the_answer_needs_few_questions(api):
    batch(api)
    asked = [one for one in api.tables.asked if "set_config" not in one]
    # The newest bundle and "last seen" were there before. Only the stops are new.
    assert len(asked) == 3
    assert ["UPDATE devices" in one for one in asked] == [False, True, False]
    api.tables.hours, api.tables.asked = 24, []
    batch(api)
    assert len(api.tables.asked) == 3  # and the evidence, which is not counted here


def test_a_thousand_stops_are_signed_fast(api, capsys):
    now = datetime.now(UTC)
    for _ in range(1000):
        stop_id = new_id("stp")
        api.tables.stops[stop_id] = {
            "stop_id": stop_id, "kind": "session", "session_id": new_id("ses"), "user_id": PRIYA,
            "agent": None, "lifted_at": None, "made_at": now,
        }  # fmt: skip
    from pharos_server import orders

    keys, found = ServerKeys((SERVER_KEY,), b"k" * 32), opened(batch(api))
    assert len(found["stops"]) == 1000

    def fastest(value):
        times = []
        for _ in range(20):
            start = time.perf_counter()
            orders.sign(keys, value)
            times.append(time.perf_counter() - start)
        return 1000 * min(times)

    empty, full = fastest(found | {"stops": []}), fastest(found)
    with capsys.disabled():
        print(f"\norders: {empty:.2f} ms without stops, {full:.2f} ms with 1,000")
    assert empty < 20 and full < 200  # far more than it needs, for a busy machine


@pytest.mark.parametrize("reason", ["\x01" * 9 + "a", "\u200b" * 10, " " * 9 + "a", "\u202e" * 12])
def test_a_reason_that_nobody_can_read(api, reason):
    assert stop(api, **THIS | {"reason": reason}).status_code == 422
    assert api.tables.stops == {}
