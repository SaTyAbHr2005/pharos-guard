"""Alerts with the real database and a pretend receiver.

It needs migration 0008 with the table incident_news.
"""

import asyncio
import json
from datetime import UTC, datetime
from types import SimpleNamespace

import httpx
import pytest
from conftest import dev
from test_live import sql

from pharos_server.alerts.config import read_alerts
from pharos_server.database import Database
from pharos_server.ids import new_id
from pharos_server.workers.alerts import Worker

pytestmark = pytest.mark.live
PAGES = "https://pharos.example.com"
HOOKS = ["https://hooks.example.com/one", "https://hooks.example.net/two"]


@pytest.fixture(autouse=True)
def clean(server):
    """Start without news. The companies are the same in every run."""
    sql("DELETE FROM incident_news")
    yield
    sql("DELETE FROM incident_news")


@pytest.fixture
def alerts(server, tmp_path):
    """The worker with a file for both companies."""
    path, asked, broken = tmp_path / "alerts.json", [], set()
    hooks = [{"url": one, "secret": "a1b2" * 8} for one in HOOKS]
    value = {
        server.companies[name][0]: {"min_severity": "medium", "details": True, "webhooks": hooks}
        for name in ("acme", "globex")
    }
    path.write_text(json.dumps(value), encoding="utf-8")

    def answer(request):
        asked.append((str(request.url), json.loads(request.content)))
        return httpx.Response(500 if str(request.url) in broken else 204)

    async def work(tenant_id, times=1):
        client = httpx.AsyncClient(transport=httpx.MockTransport(answer))
        database = Database(dev.environment("alerts")["PHAROS_DATABASE_URL"])
        await database.open()
        try:
            worker = Worker(database, read_alerts(path), PAGES, client)
            for _ in range(times):
                await worker.once(tenant_id)
        finally:
            await client.aclose()
            await database.close()

    return SimpleNamespace(asked=asked, broken=broken, work=lambda *one: asyncio.run(work(*one)))


def incident(device, severity="high", kind="opened"):
    """Write an incident and its line, as the worker for incidents does."""
    incident_id, session_id, now = new_id("inc"), new_id("ses"), datetime.now(UTC)
    sql(
        """INSERT INTO sessions (tenant_id, session_id, user_id, device_ids, agent, started_at,
               last_event_at, stopped, labels)
           VALUES ($1, $2, $3, ARRAY[$4::text], 'codex', $5, $5, false, '{}')""",
        device.tenant_id, session_id, device.user_id, device.id, now,
    )  # fmt: skip
    sql(
        """INSERT INTO incidents (tenant_id, incident_id, user_id, rules, severity, session_ids,
               event_ids, first_at, last_at)
           VALUES ($1, $2, $3, ARRAY['leak.packed@1'], $4, ARRAY[$5::text], ARRAY[$6::text],
               $7, $7)""",
        device.tenant_id, incident_id, device.user_id, severity, session_id, new_id("evt"), now,
    )  # fmt: skip
    sql(
        """INSERT INTO incident_news (tenant_id, incident_id, kind, severity)
           VALUES ($1, $2, $3, $4)""",
        device.tenant_id, incident_id, kind, severity,
    )  # fmt: skip
    return incident_id


def lines():
    return sql(
        """SELECT sent_at IS NOT NULL, next_try_at = 'infinity', cardinality(done), tries
           FROM incident_news ORDER BY news_id"""
    )


def test_an_alert_comes_once_and_only_from_its_company(alerts, people, server):
    device = people["priya"].enroll()
    incident_id = incident(device)
    alerts.work(server.companies["globex"][0])
    assert alerts.asked == []
    alerts.work(device.tenant_id, 3)
    assert sorted(one[0] for one in alerts.asked) == HOOKS
    alert = alerts.asked[0][1]
    assert (alert["incident_id"], alert["type"], alert["severity"]) == (
        incident_id, "opened", "high",
    )  # fmt: skip
    assert (alert["sessions"], alert["events"], alert["agents"]) == (1, 1, ["OpenAI Codex"])
    assert alert["person"]
    assert lines() == [(True, True, 2, 1)]


def test_only_the_address_that_was_away_gets_it_again(alerts, people):
    device = people["priya"].enroll()
    incident(device)
    alerts.broken.add(HOOKS[0])
    alerts.work(device.tenant_id, 2)
    assert lines() == [(True, False, 1, 1)]
    alerts.broken.clear()
    sql("UPDATE incident_news SET next_try_at = now()")
    alerts.work(device.tenant_id)
    assert [one[0] for one in alerts.asked].count(HOOKS[1]) == 1
    assert lines() == [(True, True, 2, 2)]


def test_below_the_severity_and_too_old(alerts, people):
    device = people["priya"].enroll()
    incident(device, "low")
    incident(device)
    sql("UPDATE incident_news SET made_at = now() - interval '25 hours' WHERE severity = 'high'")
    alerts.work(device.tenant_id)
    assert alerts.asked == [] and lines() == [(False, True, 0, 0)] * 2


def test_many_at_once(alerts, people):
    device = people["priya"].enroll()
    for number in range(25):
        incident(device, "critical" if number == 24 else "medium")
    alerts.work(device.tenant_id, 23)
    first = [content for address, content in alerts.asked if address == HOOKS[0]]
    assert [one["type"] for one in first] == ["opened"] * 20 + ["more"]
    assert first[0]["severity"] == "critical" and first[-1]["more"] == {"medium": 5}
    incident(device)
    alerts.work(device.tenant_id)  # it waits for 10 minutes
    assert len(alerts.asked) == 42
    sql("UPDATE incident_news SET sent_at = sent_at - interval '11 minutes'")
    alerts.work(device.tenant_id)
    assert alerts.asked[-1][1]["type"] == "opened"
    assert all(one[1] for one in lines())
