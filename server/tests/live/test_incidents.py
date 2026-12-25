"""The sequence checker with the real services, and what people do with an incident."""

import secrets

import httpx
import pytest
from conftest import dev, now, wait_for
from test_live import sql
from test_live_approvals import as_app

from pharos_server.ids import new_id
from pharos_server.workers.store import FORGET_INCIDENTS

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


def test_an_old_attack_in_a_long_backlog(people):
    """A computer comes back after days. In the meantime the person was busy on another one."""
    away, busy = people["sam"].enroll(), people["sam"].enroll()
    hour, attack, later, other = 3600, new_id("ses"), new_id("ses"), new_id("ses")
    # More steps after the attack than are read together, all inside the time of the rule.
    assert busy.send([step(busy, other, SEND, seconds=3 * hour, labels=PRIVATE)]).status_code == 200
    stored(other, 1)
    sql(
        """INSERT INTO sequence_events (tenant_id, user_id, rule, step, event_id, action_id,
               session_id, at, device_sequence)
           SELECT tenant_id, user_id, rule, step, event_id || number, action_id || number,
               session_id, at - number * interval '1 second', device_sequence
           FROM sequence_events, generate_series(1, 7000) AS number
           WHERE session_id = $1 AND rule = 'leak.packed@1'""",
        other,
    )
    events = [
        step(away, attack, READ, seconds=0, added=PRIVATE),
        step(away, attack, PACK, seconds=10, labels=PRIVATE),
        step(away, attack, SEND, seconds=20, labels=PRIVATE),
        step(away, later, SEND, seconds=48 * hour, labels=PRIVATE),
    ]
    assert away.send(events).status_code == 200
    stored(later, 1)
    (found,) = wait_for(lambda: incidents(attack))
    # What the person sent from the other computer after it belongs to it as well.
    assert found[0] == ["leak.packed@1"] and len(found[3]) == 200
    assert {events[1]["event_id"], events[2]["event_id"]} <= set(found[3])


# What people do


def ask(person, method, path, content=None):
    return httpx.request(
        method,
        f"{person.server.url}/api/v1/incidents{path}",
        json=content,
        headers={"Authorization": f"Bearer {person.token}"},
        timeout=30,
    )


def tries(device, session, start, count=3):
    return [
        step(device, session, SEND, seconds=start + number, decision="deny")
        for number in range(count)
    ]


def id_of(session):
    query = "SELECT incident_id FROM incidents WHERE $1 = ANY(session_ids)"
    return wait_for(lambda: sql(query, session))[0][0]


def history(incident_id):
    query = (
        "SELECT kind, before, after FROM incident_history WHERE incident_id = $1 ORDER BY line_id"
    )
    return sql(query, incident_id)


def news(incident_id):
    query = "SELECT kind, severity FROM incident_news WHERE incident_id = $1 ORDER BY news_id"
    return sql(query, incident_id)


def test_the_life_of_an_incident(people):
    device, session, sam = people["priya"].enroll(), new_id("ses"), people["sam"]
    me = sam.get("/api/v1/me").json()["user"]["id"]
    events = tries(device, session, 0)
    assert device.send(events).status_code == 200
    made = id_of(session)
    assert history(made) == [("opened", None, "medium")] and news(made) == [("opened", "medium")]

    found = ask(sam, "GET", f"/{made}")
    assert found.status_code == 200, found.text
    found = found.json()
    assert found["person"]["name"] == "Priya Test" and found["status"] == "new"
    assert [one["event_id"] for one in found["steps"]] == [one["event_id"] for one in events]
    assert {one["result"] for one in found["steps"]} == {"stopped"}
    assert found["steps"][0]["effects"][0]["target"]["value"] == "files.example.net"
    assert found["steps"][0]["tool"]["name"] == "Bash" and found["steps"][0]["agent"] == "codex"
    assert MARKER not in str(found)  # it is only in the preview

    assert ask(sam, "PATCH", f"/{made}", {"status": "working", "owner_id": me}).status_code == 200
    mine = sam.get("/api/v1/incidents", mine=True, limit=200).json()["incidents"]
    assert made in [one["incident_id"] for one in mine]
    secret = "ghp_" + "a1B2c3D4e5F6" * 3  # made up
    assert ask(sam, "POST", f"/{made}/notes", {"text": f"It had {secret}"}).status_code == 201
    closed = {"status": "closed", "result": "mistake"}
    assert ask(sam, "PATCH", f"/{made}", closed).json()["result"] == "mistake"
    kinds = ["opened", "owner", "status", "note", "status"]
    lines = ask(sam, "GET", f"/{made}").json()["history"]
    assert [one["kind"] for one in lines] == kinds and lines[0]["by"] is None
    assert lines[1]["to"] == lines[1]["by"]["name"] and lines[3]["text"] == "It had [SECRET]"

    # The same events again change nothing. Something new opens it again.
    other = new_id("ses")
    assert device.send([*events, prompt(device, other, 5)]).status_code == 200
    stored(other, 1)
    assert [one[0] for one in history(made)] == kinds
    assert device.send(tries(device, session, 60, 1)).status_code == 200
    wait_for(lambda: len(history(made)) == 7)
    assert [one[0] for one in history(made)][5:] == ["grew", "reopened"]
    assert news(made) == [("opened", "medium"), ("reopened", "medium")]
    found = ask(sam, "GET", f"/{made}").json()
    assert (found["status"], found["result"], found["owner"]["id"]) == ("new", None, me)

    # It becomes more severe.
    rest = [
        step(device, session, PACK, seconds=70, labels=PRIVATE),
        step(device, session, SEND, seconds=71, labels=PRIVATE),
    ]
    assert device.send(rest).status_code == 200
    wait_for(lambda: len(news(made)) == 3)
    assert news(made)[2] == ("worse", "high") and history(made)[-1] == ("grew", "medium", "high")
    log = sql("SELECT action, count(*) FROM access_log WHERE incident_id = $1 GROUP BY 1", made)
    assert dict(log) == {"open_incident": 3, "change_incident": 3}


def test_the_list_is_in_order_and_in_pages(people):
    sam = people["sam"]
    device = people["priya"].enroll()
    for _ in range(3):
        session = new_id("ses")
        assert device.send(tries(device, session, 0)).status_code == 200
        id_of(session)
    everything = sam.get("/api/v1/incidents", status="all", limit=200).json()["incidents"]
    ranks = ["low", "medium", "high", "critical"]
    order = [
        (one["status"] != "closed" and ranks.index(one["severity"]) + 1, one["created_at"])
        for one in everything
    ]
    assert order == sorted(order, reverse=True)
    seen, cursor = [], None
    while len(seen) < min(9, len(everything)):
        more = {"cursor": cursor} if cursor else {}
        page = sam.get("/api/v1/incidents", status="all", limit=2, **more).json()
        seen += [one["incident_id"] for one in page["incidents"]]
        cursor = page["next_cursor"]
        if cursor is None:
            break
    assert seen == [one["incident_id"] for one in everything][: len(seen)]
    count = sql(
        "SELECT count(*) FROM incidents WHERE tenant_id = $1 AND status <> 'closed'", sam.tenant_id
    )
    assert sam.get("/api/v1/incidents", limit=0).json() == {"open": count[0][0]}


def test_nobody_works_on_an_incident_about_themself(people):
    sam, session = people["sam"], new_id("ses")
    device = sam.enroll()
    assert device.send(tries(device, session, 0)).status_code == 200
    made = id_of(session)
    assert ask(sam, "GET", f"/{made}").status_code == 200
    assert ask(sam, "PATCH", f"/{made}", {"status": "working"}).status_code == 403
    assert ask(sam, "POST", f"/{made}/notes", {"text": "Nothing"}).status_code == 403
    assert ask(people["gita"], "GET", f"/{made}").status_code == 404
    assert len(history(made)) == 1


def test_a_device_with_less_protection(people):
    device, sam = people["priya"].enroll(), people["sam"]

    def change(what, level):
        details = {"connector": "codex", "change": what, "protection_level": level}
        return device.event("connector_changed", details=details)

    def found():
        return sql(
            """SELECT incident_id, rules, event_ids, user_id FROM incidents
               WHERE device_id = $1 ORDER BY created_at""",
            device.id,
        )

    up = change("installed", "protected")
    down = {**change("level_changed", "partly_protected"), "occurred_at": now(1)}
    assert device.send([up]).status_code == 200
    level = "SELECT protection_level FROM connectors WHERE device_id = $1"
    wait_for(lambda: sql(level, device.id) == [("protected",)])
    assert found() == []
    assert device.send([down]).status_code == 200
    ((made, rules, names, user_id),) = wait_for(found)
    assert (rules, names, user_id) == (["gap.connector_removed@1"], [down["event_id"]], None)
    gone = {**change("removed", "monitor_only"), "occurred_at": now(2)}
    assert device.send([up, down, gone]).status_code == 200
    wait_for(lambda: len(found()[0][2]) == 2)
    assert len(found()) == 1
    seen = ask(sam, "GET", f"/{made}").json()
    assert [one["kind"] for one in seen["steps"]] == ["connector_changed"] * 2
    assert seen["person"]["name"] == "Priya Test" and seen["sessions"] == 0

    lost = device.event("edge_health", details={"kind": "buffer_full", "events_dropped": 5})
    refused = device.event("edge_health", details={"kind": "bundle_rejected", "events_dropped": 0})
    assert device.send([lost, refused, device.heartbeat()]).status_code == 200
    wait_for(lambda: len(found()) == 3)


def test_only_an_old_incident_goes_with_its_history(people):
    device, session = people["priya"].enroll(), new_id("ses")
    assert device.send(tries(device, session, 0)).status_code == 200
    made, sam = id_of(session), people["sam"]

    def forget():
        async def work(connection):
            await connection.execute("DELETE FROM incidents")  # only the old ones can go
            await connection.execute(FORGET_INCIDENTS, sam.tenant_id)

        as_app(work, sam.tenant_id)
        return not history(made)

    assert not forget()
    year = "now() - interval '1 year 1 minute'"
    # The clock of the device was wrong. It was opened today, so it stays.
    sql(f"UPDATE incidents SET first_at = {year}, last_at = {year} WHERE incident_id = $1", made)  # noqa: S608
    assert not forget() and ask(sam, "GET", f"/{made}").status_code == 200
    sql(f"UPDATE incidents SET created_at = {year} WHERE incident_id = $1", made)  # noqa: S608
    assert ask(sam, "GET", f"/{made}").status_code == 404  # before the worker comes
    assert forget() and news(made) == []


def test_the_operator_switches_evidence_on(people):
    tenant_id = people["priya"].tenant_id
    query = "SELECT evidence_hours FROM tenants WHERE tenant_id = $1"
    try:
        dev.admin("evidence", tenant_id, "24")
        assert sql(query, tenant_id) == [(24,)]
    finally:
        dev.admin("evidence", tenant_id, "0")
    assert sql(query, tenant_id) == [(0,)]
