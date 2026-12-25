"""The sequence checker with the real services."""

import secrets

import pytest
from conftest import now, wait_for
from test_live import sql

from pharos_server.ids import new_id

pytestmark = pytest.mark.live
PRIVATE = ["confidential"]
MARKER = "marker-7f3a"  # stands for content, and must not reach the incident


def effect(kind, target, value, labels=()):
    where = {"kind": target, "value": value, "labels": list(labels)}
    return {"type": kind, "target": where, "certainty": "exact"}


READ = effect("read", "path", f"C:/work/hr/{MARKER}.csv", PRIVATE)
PACK = effect("write", "path", f"C:/work/{MARKER}.zip")
SEND = effect("send_external", "domain", "files.example.net")


@pytest.fixture(autouse=True)
def quiet_time():
    """Go to a time of its own. The rules look at everything that one person did, and
    the other tests use the same people."""
    global quiet  # noqa: PLW0603
    quiet = -3600 * (30 * 24 + secrets.randbelow(300 * 24))


def step(device, session, *effects, seconds=0, decision="allow", added=(), labels=()):
    return {
        **device.action(session, MARKER, decision),
        "occurred_at": now(quiet + seconds),
        "effects": list(effects),
        "labels": sorted({*labels, *added}),
        "labels_added": list(added),
    }


def prompt(device, session, seconds):
    return {
        **step(device, session, seconds=seconds),
        "event_type": "prompt_submitted",
        "checkpoint": "input",
        "tool": None,
    }


def incidents(session):
    return sql(
        """SELECT rules, severity, session_ids, event_ids, user_id FROM incidents
           WHERE $1 = ANY(session_ids)""",
        session,
    )


def stored(session, count):
    """Wait until the worker has seen this many facts or events about a session."""
    query = "SELECT count(DISTINCT event_id) FROM sequence_events WHERE session_id = $1"
    wait_for(lambda: sql(query, session)[0][0] >= count)


def test_a_leak_over_two_computers_is_one_incident(people):
    first, second = people["priya"].enroll(), people["priya"].enroll()
    one, two = new_id("ses"), new_id("ses")
    read = step(first, one, READ, seconds=-60, added=PRIVATE)
    rest = [prompt(second, two, -40), step(second, two, SEND, seconds=-20)]
    # The second computer sends its events first.
    assert second.send(rest).status_code == 200
    stored(two, 2)
    assert incidents(two) == []
    assert first.send([read]).status_code == 200
    (found,) = wait_for(lambda: incidents(two))
    assert found[0] == ["leak.other_agent@1"] and found[1] == "medium"
    assert set(found[2]) == {one, two} and len(found[3]) == 3
    assert MARKER not in str(sql("SELECT * FROM incidents WHERE $1 = ANY(session_ids)", two))
    assert MARKER not in str(sql("SELECT * FROM sequence_events WHERE session_id = $1", one))

    # The same events come again, in other batches and together with a new one.
    for events in ([rest[0]], [rest[1], second.action(two)]):
        assert second.send(events).status_code == 200
    later = step(second, two, SEND, seconds=-10)
    assert second.send([later]).status_code == 200
    wait_for(lambda: len(incidents(two)[0][3]) == 4)
    assert len(incidents(two)) == 1


def test_many_tries_are_one_incident(people):
    device, session = people["leo"].enroll(), new_id("ses")
    events = [
        step(device, session, READ, seconds=-300, added=PRIVATE),
        step(device, session, PACK, seconds=-290, labels=PRIVATE),
    ]
    events += [
        step(device, session, SEND, seconds=-280 + at, labels=PRIVATE, decision="deny")
        for at in range(40)
    ]
    for at in range(0, len(events), 7):  # as many batches
        assert device.send(events[at : at + 7]).status_code == 200
    wait_for(lambda: incidents(session) and len(incidents(session)[0][3]) == 41)
    (found,) = incidents(session)
    assert found[0] == ["leak.packed@1", "leak.repeated_tries@1"] and found[1] == "high"


def test_other_people_do_not_make_an_incident(people):
    priya, sam = people["priya"].enroll(), people["sam"].enroll()
    one, two = new_id("ses"), new_id("ses")
    assert priya.send([step(priya, one, READ, seconds=-60, added=PRIVATE)]).status_code == 200
    rest = [prompt(sam, two, -40), step(sam, two, SEND, seconds=-20)]
    assert sam.send(rest).status_code == 200
    stored(one, 1)
    stored(two, 2)
    assert incidents(two) == []
