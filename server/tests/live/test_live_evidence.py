"""Evidence with the real database and the real object store."""

import asyncio
import json

import httpx
import pytest
from conftest import dev
from test_live import sql

from pharos_server import evidence
from pharos_server.database import Database
from pharos_server.evidence import MOST_EVENTS, Cleaner
from pharos_server.ids import new_id
from pharos_server.objects import Objects
from pharos_server.settings import Settings

pytestmark = pytest.mark.live
REASON = "Looking into incident 12"
MARKER = "marker-7f3a"  # stands for content


@pytest.fixture(autouse=True)
def switched_on(server, monkeypatch):
    """Switch evidence on for acme, and off again."""
    acme = server.companies["acme"][0]
    monkeypatch.setenv("PHAROS_STORE_URL", dev.environment("worker")["PHAROS_STORE_URL"])
    sql("UPDATE tenants SET evidence_hours = 24 WHERE tenant_id = $1", acme)
    yield
    sql("UPDATE tenants SET evidence_hours = 0 WHERE tenant_id = $1", acme)


def settings():
    values = dev.environment("worker")
    names = ("database_url", "store_url", "store_key", "store_secret")
    return Settings(**{name: values["PHAROS_" + name.upper()] for name in names})


def inside(work, company=None):
    """Do something as the worker does, in one transaction or without one."""

    async def run():
        database, objects = Database(settings().database_url), Objects(settings())
        await database.open()
        try:
            if company is None:
                return await work(Cleaner(database, objects), objects)
            async with database.company(company) as connection:
                return await work(connection)
        finally:
            await objects.close()
            await database.close()

    return asyncio.run(run())


def incident(device, events, last="now()"):
    """Make an incident about the person of a device, and ask for these events."""
    made = new_id("inc")
    sql(
        f"""INSERT INTO incidents (tenant_id, incident_id, user_id, rules, severity, session_ids,
                event_ids, first_at, last_at)
            VALUES ($1, $2, $3, $4, 'high', $5, $6, {last}, {last})""",  # noqa: S608
        device.tenant_id,
        made,
        device.user_id,
        ["leak.packed@1"],
        [new_id("ses")],
        events,
    )
    want(device, made, events)
    return made


def want(device, incident_id, events):
    rows = [(one, device.user_id, device.id) for one in events]
    inside(
        lambda connection: evidence.want(connection, device.tenant_id, incident_id, rows),
        device.tenant_id,
    )


def wanted(device):
    return inside(
        lambda connection: evidence.wanted(connection, device.tenant_id, device.id),
        device.tenant_id,
    )


def listed(device, incident_id):
    return inside(
        lambda connection: evidence.listed(connection, device.tenant_id, incident_id),
        device.tenant_id,
    )


def send(device, evidence_id, **content):
    content = content or {"held": True, "kind": "input", "text": MARKER, "cut": False}
    return httpx.post(
        f"{device.server.url}/api/v1/evidence/{evidence_id}",
        content=json.dumps(content),
        headers={"Authorization": f"Bearer {device.token()}"},
        timeout=30,
    )


def test_from_the_question_to_the_answer(people):
    device, event = people["priya"].enroll(), new_id("evt")
    made = incident(device, [event])
    want(device, made, [event])  # the same batch again
    (asked,) = wanted(device)
    assert asked["event_id"] == event
    path = f"/api/v1/incidents/{made}/evidence/{asked['evidence_id']}"
    assert people["sam"].get(path, REASON).status_code == 409

    assert send(people["leo"].enroll(), asked["evidence_id"]).status_code == 404
    assert send(device, asked["evidence_id"]).json() == {"status": "stored"}
    assert send(device, asked["evidence_id"]).status_code == 404
    assert wanted(device) == []
    (entry,) = listed(device, made)
    assert (entry["status"], entry["kind"], entry["size"]) == ("stored", "input", len(MARKER))

    async def raw(_, objects):
        return await objects.get(f"evidence/{device.tenant_id}/{asked['evidence_id']}")

    kept = inside(raw)
    assert kept and MARKER.encode() not in kept

    for person, reason in (("ada", REASON), ("priya", REASON), ("sam", None)):
        assert people[person].get(path, reason).status_code == 403
    assert people["noor"].get(path, REASON).status_code in (403, 404)  # another company
    assert people["sam"].get(path, REASON).json()["text"] == MARKER
    rows = sql(
        "SELECT owner_id, reason FROM access_log WHERE evidence_id = $1", asked["evidence_id"]
    )
    assert rows == [(device.user_id, REASON)]
    shown = people["sam"].get(f"/api/v1/incidents/{made}").json()
    assert "evidence_seen" in [one["kind"] for one in shown["history"]]


def test_what_is_not_asked_for(people):
    device = people["priya"].enroll()
    events = [new_id("evt") for _ in range(MOST_EVENTS + 1)]
    made = incident(device, events[:150])
    want(device, made, events)
    assert len(listed(device, made)) == MOST_EVENTS
    assert [one["event_id"] for one in wanted(device)] and len(wanted(device)) == 50

    sql("UPDATE tenants SET evidence_hours = 0 WHERE tenant_id = $1", device.tenant_id)
    assert wanted(device) == []
    assert listed(device, incident(device, events[:1])) == []
    sql("UPDATE tenants SET evidence_hours = 24 WHERE tenant_id = $1", device.tenant_id)

    sql("UPDATE devices SET revoked_at = now() WHERE device_id = $1", device.id)
    assert listed(device, incident(device, events[:1])) == []


def test_silence_and_old_incidents(people):
    device = people["priya"].enroll()
    silent, old, gone = (incident(device, [new_id("evt")]) for _ in range(3))
    names = {one: listed(device, one)[0]["evidence_id"] for one in (silent, old, gone)}
    for one in (old, gone):
        assert send(device, names[one]).status_code == 200
    sql(
        "UPDATE evidence SET wanted_at = now() - interval '8 days' WHERE evidence_id = $1",
        names[silent],
    )
    assert listed(device, silent)[0]["status"] == "not_held"
    assert send(device, names[silent]).status_code == 404
    sql(
        """UPDATE incidents SET last_at = now() - interval '366 days',
               created_at = now() - interval '366 days' WHERE incident_id = $1""",
        old,
    )
    sql("DELETE FROM incidents WHERE incident_id = $1", gone)  # before its evidence

    async def tidy(cleaner, objects):
        await cleaner.tidy()
        places = [f"evidence/{device.tenant_id}/{names[one]}" for one in (old, gone)]
        return [await objects.get(place) for place in places]

    assert inside(tidy) == [None, None]
    assert listed(device, old) == listed(device, gone) == []
    assert sql("SELECT status FROM evidence WHERE evidence_id = $1", names[silent]) == [
        ("not_held",)
    ]
