"""Stops and the orders for a device with the real services."""

import json
from concurrent.futures import ThreadPoolExecutor

import httpx
import pytest
from test_live import sql, story

from pharos_server.envelopes import DEVICE_ORDERS, open_envelope, public_key
from pharos_server.ids import new_id

pytestmark = pytest.mark.live
REASON = "It sends files to a strange place"


@pytest.fixture(autouse=True)
def clean(server):
    """A stop has no end by itself, and one for an agent would stay for the other tests."""
    sql("DELETE FROM stops")
    yield
    sql("DELETE FROM stops")


def post(person, path="", **content):
    return httpx.post(
        f"{person.server.url}/api/v1/stops{path}",
        json=content,
        headers={"Authorization": f"Bearer {person.token}"},
        timeout=30,
    )


def lift(person, stop_id):
    return post(person, f"/{stop_id}/lift", reason="It was a mistake")


def orders(device):
    answer = device.send([])
    assert answer.status_code == 200, answer.text
    keys = [public_key(one) for one in device.enrolled["signing_keys"]]
    envelope = open_envelope(json.dumps(answer.json()["orders"]).encode())
    return json.loads(envelope.verify(DEVICE_ORDERS, keys))


def ids(device):
    return [one["stop_id"] for one in orders(device)["stops"]]


def test_a_stop_reaches_the_devices_of_one_person(people):
    sam, device, other = people["sam"], people["priya"].enroll(), people["leo"].enroll()
    second, stranger = people["priya"].enroll(), people["gita"].enroll()
    session = new_id("ses")
    this = {"kind": "session", "session_id": session, "user_id": device.user_id, "reason": REASON}
    assert post(sam, **this).status_code == 404  # nobody has seen this session
    device.send([device.action(session)])
    story(people["priya"], session, 1)
    assert post(sam, **this | {"user_id": other.user_id}).status_code == 404
    made = post(sam, **this)
    assert made.status_code == 201, made.text
    made = made.json()
    assert made["user"]["name"] == "Priya Test" and made["by"]["name"]
    again = post(sam, **this)
    assert (again.status_code, again.json()) == (200, made)
    stop_id = made["stop_id"]
    found = orders(device)
    assert (found["tenant_id"], found["device_id"]) == (device.tenant_id, device.id)
    assert found["stops"] == [
        {"stop_id": stop_id, "kind": "session", "session_id": session, "agent": None}
    ]
    assert found["evidence_hours"] == 0 and found["evidence_wanted"] == []
    assert ids(second) == [stop_id] and ids(other) == ids(stranger) == []
    assert lift(people["gita"], stop_id).status_code == 404
    assert lift(people["priya"], stop_id).status_code == 403
    assert lift(sam, stop_id).json()["lifted_by"]["id"]
    assert ids(device) == []
    log = sql("SELECT action, owner_id, reason FROM access_log WHERE stop_id = $1", stop_id)
    assert sorted(log) == [
        ("lift_stop", device.user_id, "It was a mistake"),
        ("list_stops", device.user_id, None),  # the same stop again only showed it
        ("make_stop", device.user_id, REASON),
    ]
    listed = sam.get("/api/v1/stops", status="lifted").json()["stops"]
    assert [one["stop_id"] for one in listed] == [stop_id]
    assert sam.get("/api/v1/stops").json() == {"stops": [], "next_cursor": None}


def test_a_stop_for_an_agent(people):
    sam, priya, leo = people["sam"], people["priya"].enroll(), people["leo"].enroll()
    mine = sam.enroll()
    everybody = post(sam, kind="agent", agent="claude_code", reason=REASON).json()["stop_id"]
    one = post(sam, kind="agent", agent="codex", user_id=leo.user_id, reason=REASON)
    assert one.status_code == 201, one.text
    assert ids(priya) == ids(mine) == [everybody] and {*ids(leo)} == {
        everybody,
        one.json()["stop_id"],
    }
    assert post(sam, kind="agent", agent="no such agent", reason=REASON).status_code == 422
    # One about oneself needs somebody else. One about everybody does not.
    own = post(sam, kind="agent", agent="codex", user_id=mine.user_id, reason=REASON).json()
    assert lift(sam, own["stop_id"]).status_code == 403
    assert lift(sam, everybody).status_code == 200


def test_two_people_press_at_once(people):
    sam = people["sam"]
    with ThreadPoolExecutor(8) as pool:
        answers = list(
            pool.map(
                lambda _: post(sam, kind="agent", agent="claude_code", reason=REASON), range(8)
            )
        )
    assert sorted(one.status_code for one in answers) == [200] * 7 + [201]
    assert len({one.json()["stop_id"] for one in answers}) == 1


def test_answers_at_the_same_time_have_different_times(people):
    device = people["priya"].enroll()
    with ThreadPoolExecutor(8) as pool:
        times = [one["issued_at"] for one in pool.map(lambda _: orders(device), range(40))]
    assert len(set(times)) == 40
    last = orders(device)["issued_at"]
    assert last > max(times)
    # The clock of the database goes back by an hour.
    sql(
        "UPDATE devices SET orders_at = orders_at + interval '1 hour' WHERE device_id = $1",
        device.id,
    )
    first, second = orders(device)["issued_at"], orders(device)["issued_at"]
    assert last < first < second


def test_not_more_than_a_thousand(people):
    sam, device = people["sam"], people["priya"].enroll()
    sql(
        """INSERT INTO stops (tenant_id, stop_id, kind, session_id, user_id, reason, made_by)
           SELECT $1, 'stp_0' || lpad(number::text, 25, '0'), 'session',
               'ses_0' || lpad(number::text, 25, '0'), $2, 'for a test', $2
           FROM generate_series(1, 1000) AS number""",
        sam.tenant_id,
        device.user_id,
    )
    assert post(sam, kind="agent", agent="claude_code", reason=REASON).status_code == 409
    assert len(ids(device)) == 1000
