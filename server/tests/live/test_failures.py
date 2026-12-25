"""Stop every part of the server while events come in. Nothing may be lost or counted twice."""

import os
import subprocess
import threading
import time

import httpx
import pytest
from conftest import dev, wait_for
from test_live import sql

from pharos_server.ids import new_id

pytestmark = pytest.mark.failures
DEVICES, BATCHES, EVENTS = 5, 40, 50  # 10,000 events
PROJECT = os.environ.get("COMPOSE_PROJECT_NAME", "pharos")  # as in scripts/dev.py up


def docker(*words):
    subprocess.run(  # noqa: S603
        ["docker", *words],  # noqa: S607
        check=True,
        stdout=subprocess.DEVNULL,
        timeout=60,
    )


def owner_count(tenant, session):
    """Count in ClickHouse, past every part of Pharos."""
    owner = dev.environment("owner")
    answer = httpx.post(
        owner["PHAROS_CLICKHOUSE_URL"],
        params={"param_tenant": tenant, "param_session": session},
        content="""SELECT count(), uniqExact(event_id), uniqExact(device_sequence),
                max(device_sequence)
            FROM pharos.events FINAL
            WHERE tenant_id = {tenant:String} AND session_id = {session:String}""",
        headers={
            "X-ClickHouse-User": owner["PHAROS_CLICKHOUSE_USER"],
            "X-ClickHouse-Key": owner["PHAROS_CLICKHOUSE_PASSWORD"],
        },
        timeout=30,
    )
    return [int(one) for one in answer.raise_for_status().text.split()]


def test_ten_thousand_events_while_parts_are_killed(server, people):
    devices = [people["priya"].enroll() for _ in range(DEVICES)]
    sessions = [new_id("ses") for _ in devices]
    refused, broken, sent = [], [], []

    def work(device, session):
        for number in range(BATCHES):
            events = [device.action(session, "git status") for _ in range(EVENTS)]
            if number in (0, BATCHES // 2, BATCHES - 1):  # three tries, far from each other
                tried = device.action(session, "curl", "deny")
                where = {"kind": "domain", "value": "files.example.net", "labels": []}
                effect = {"type": "send_external", "target": where, "certainty": "exact"}
                events[-1] = {**tried, "effects": [effect], "device_sequence": device.sequence - 1}
                device.sequence -= 1
            for _ in range(600):
                try:
                    answer = device.send(events)
                except httpx.HTTPError as problem:
                    refused.append(type(problem).__name__)
                else:
                    if answer.status_code == 200:
                        sent.append(len(events))
                        break
                    refused.append(answer.status_code)
                    if answer.status_code < 500:
                        broken.append(answer.status_code)
                time.sleep(0.2)
            else:
                broken.append("never accepted")
            time.sleep(0.35)  # so that the run is longer than the failures

    threads = [
        threading.Thread(target=work, args=both) for both in zip(devices, sessions, strict=True)
    ]
    for thread in threads:
        thread.start()
    time.sleep(1)
    during = []
    for name in ("nats", "clickhouse", "postgres"):
        docker("kill", f"{PROJECT}-{name}-1")
        time.sleep(1.5)
        docker("start", f"{PROJECT}-{name}-1")
        during.append(sum(sent))
        time.sleep(1.5)
    for part in (server.api, server.worker):
        part.stop()
        time.sleep(1)
        part.start()
        during.append(sum(sent))
    for thread in threads:
        thread.join(200)
    assert not broken and sum(sent) == DEVICES * BATCHES * EVENTS
    # Every part really was away while events came in.
    assert during[-1] < sum(sent) and len(refused) > 10

    each = BATCHES * EVENTS
    expected = [each, each, each, each]
    for device, session in zip(devices, sessions, strict=True):

        def all_there(tenant=device.tenant_id, session=session):
            try:
                found = owner_count(tenant, session)
            except httpx.HTTPError:
                return None
            return found if found[0] >= each else None

        assert wait_for(all_there, 90) == expected
        story = people["priya"].server.person("priya").get(f"/api/v1/sessions/{session}").json()
        assert len(story["steps"]) == each and story["events_missing"] == 0
    # Nothing comes in later as a second copy.
    time.sleep(3)
    assert [owner_count(devices[0].tenant_id, one) for one in sessions] == [expected] * DEVICES
    # The sequence checker missed none of the tries, and no batch opened a second incident.
    query = "SELECT cardinality(event_ids) FROM incidents WHERE $1 = ANY(session_ids)"
    assert [sql(query, one) for one in sessions] == [[(3,)]] * DEVICES
    reasons = sorted(map(str, set(refused)))
    print(f"\n{sum(sent)} events, {len(refused)} answers were refusals: {reasons}")


def test_not_ready_while_a_part_is_away(server):
    ready = server.url + "/health/ready"
    wait_for(lambda: httpx.get(ready, timeout=10).status_code == 200 or None)
    docker("pause", f"{PROJECT}-nats-1")
    try:
        answer = httpx.get(ready, timeout=10)
        assert answer.status_code == 503 and "nats" not in answer.text.lower()
        assert httpx.get(server.url + "/health/live", timeout=5).status_code == 200
    finally:
        docker("unpause", f"{PROJECT}-nats-1")
    wait_for(lambda: httpx.get(ready, timeout=10).status_code == 200 or None)
