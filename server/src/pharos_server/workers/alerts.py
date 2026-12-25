"""Send alerts about incidents by email and web request.

Run it with: python -m pharos_server.workers.alerts
A line in incident_news is taken for some minutes, sent, and then marked. When the worker
stops in between, it is sent again. So an alert can come twice.

How the columns are used here:
- done names every address that is finished with this line, so no address gets it again.
- sent_at is the time when the first address got it. The limit counts these times.
- next_try_at is infinity when nothing is left to do, also for a line that is never sent.
- Too many lines at once become one message. All of them get the mark "more:<number>" in
  done, with the number of the first line. That line is sent for all of them.
"""

import asyncio
import logging
import time
from collections import defaultdict, deque
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from pathlib import Path
from typing import Any

import httpx

from ..alerts import mail, webhook
from ..alerts.config import SEVERITIES, Company, Destination, read_alerts
from ..alerts.message import make_alert, make_more, read_titles
from ..chat.web import SendError, web_client
from ..database import Database
from ..settings import read_settings
from .loop import serve, stop_signal

_log = logging.getLogger("pharos.alerts")
_BETWEEN = 1.0  # seconds between two alerts of a company
_IDLE = 2.0
_PAUSE = 30.0  # seconds after a problem, and twice as long each time
_LONGEST = 1800.0
_LONGEST_WISH = 3600.0  # that an address can ask for
_MOST = 20  # alerts in the window for each company, and then one for all the others
_WINDOW = 600.0  # seconds, the 10 minutes in the queries

_RANK = f"array_position('{{{','.join(SEVERITIES)}}}'::text[], severity)"
_SKIP = """
UPDATE incident_news SET next_try_at = 'infinity'
WHERE tenant_id = $1 AND sent_at IS NULL AND next_try_at < 'infinity'
    AND severity <> ALL($2::text[])"""
_GIVE_UP = """
WITH late AS (
    UPDATE incident_news SET next_try_at = 'infinity'
    WHERE tenant_id = $1 AND next_try_at < 'infinity' AND made_at < now() - interval '24 hours'
    RETURNING news_id)
SELECT count(*) FROM late"""
# quiet: a message for many was just sent, or is still on its way.
_STATE = """
SELECT count(sent_at) AS sent,
    coalesce(bool_or('more:' || news_id::text = ANY(done)), false) AS quiet
FROM incident_news
WHERE tenant_id = $1 AND (sent_at > now() - interval '10 minutes'
    OR (sent_at IS NULL AND next_try_at < 'infinity'))"""
_GATHER = """
WITH waiting AS (
    SELECT news_id FROM incident_news
    WHERE tenant_id = $1 AND sent_at IS NULL AND next_try_at <= now()
    FOR UPDATE SKIP LOCKED
), chosen AS (SELECT min(news_id) AS news_id FROM waiting)
UPDATE incident_news AS news SET done = array_append(news.done, 'more:' || chosen.news_id::text),
    next_try_at = CASE WHEN news.news_id = chosen.news_id THEN now()
        ELSE 'infinity'::timestamptz END
FROM waiting, chosen
WHERE news.tenant_id = $1 AND news.news_id = waiting.news_id"""
# $2: a line that nobody got yet may be sent.
_TAKE = f"""
UPDATE incident_news SET tries = tries + 1, next_try_at = now() + interval '3 minutes'
WHERE tenant_id = $1 AND news_id = (
    SELECT news_id FROM incident_news
    WHERE tenant_id = $1 AND next_try_at <= now()
        AND ($2::boolean OR sent_at IS NOT NULL OR 'more:' || news_id::text = ANY(done))
    ORDER BY {_RANK}, news_id LIMIT 1 FOR UPDATE SKIP LOCKED)
RETURNING news_id, incident_id, kind, tries, done"""  # noqa: S608 - fixed words
_INCIDENT = """
SELECT incident.rules, incident.severity, incident.first_at, incident.last_at,
    cardinality(incident.session_ids) AS sessions, cardinality(incident.event_ids) AS events,
    person.name, ARRAY(
        SELECT DISTINCT session.agent FROM sessions AS session
        WHERE session.tenant_id = incident.tenant_id AND session.user_id = incident.user_id
            AND session.session_id = ANY(incident.session_ids)) AS agents
FROM incidents AS incident
LEFT JOIN devices AS device
    ON device.tenant_id = incident.tenant_id AND device.device_id = incident.device_id
LEFT JOIN users AS person ON person.tenant_id = incident.tenant_id
    AND person.user_id = COALESCE(incident.user_id, device.user_id)
WHERE incident.tenant_id = $1 AND incident.incident_id = $2"""
# An incident with several lines counts once, with its worst one.
_MORE = f"""
SELECT severity, count(*) AS incidents FROM (
    SELECT DISTINCT ON (incident_id) incident_id, severity FROM incident_news
    WHERE tenant_id = $1 AND $2::text = ANY(done) ORDER BY incident_id, {_RANK}) AS one
GROUP BY severity"""  # noqa: S608 - fixed words
_FINISH = """
UPDATE incident_news SET done = $3::text[],
    sent_at = CASE WHEN $4::boolean THEN coalesce(sent_at, now()) ELSE sent_at END,
    next_try_at = CASE WHEN $5::float8 IS NULL THEN 'infinity'::timestamptz
        ELSE now() + make_interval(secs => $5::float8) END
WHERE tenant_id = $1 AND news_id = $2"""


@dataclass
class News:
    """One line of the table, with the alert that is sent for it."""

    news_id: int
    incident_id: str
    tries: int
    done: list[str]
    alert: dict[str, Any] | None  # nothing when the incident is gone


class Worker:
    """Sends for every company in the file. No company waits for another one."""

    def __init__(
        self,
        database: Database,
        companies: dict[str, Company],
        pages: str,
        client: httpx.AsyncClient,
    ) -> None:
        self._database, self._companies, self._pages = database, companies, pages
        self._client, self._titles = client, read_titles()
        # A mail server that hangs holds only the thread of its own company.
        self._threads = {
            one: ThreadPoolExecutor(1) for one, company in companies.items() if company.email
        }
        self._quiet: dict[str, float] = {}  # until when an address gets nothing
        # When an address got something. After it was away, many lines could wait for it.
        self._got: dict[str, deque[float]] = defaultdict(lambda: deque(maxlen=_MOST + 1))

    async def run(self, stop: asyncio.Event) -> None:
        """Work until stop is set."""
        await serve(self._companies, self.once, stop, _log)

    async def once(self, tenant_id: str) -> float:
        """Send one line of this company, and return the seconds until the next one."""
        company = self._companies[tenant_id]
        news = await self._take(tenant_id, company)
        if news is None:
            return _IDLE
        places = [one for one in company.destinations(tenant_id) if one.name not in news.done]
        if news.alert is None or not places:
            await self._finish(tenant_id, news, False, None)
            return 0
        start = time.monotonic()
        ready = [one for one in places if self._quiet.get(one.name, 0) <= start]
        results = await self._send(tenant_id, company, news, ready)
        now, sent = time.monotonic(), False
        for place, problem in zip(ready, results, strict=True):
            if problem is None:
                sent = True
                news.done.append(place.name)
                got = self._got[place.name]
                got.append(now)
                if len(got) > _MOST and got[0] + _WINDOW > now:
                    self._quiet[place.name] = got[0] + _WINDOW
                continue
            # The text of the error holds no password and no address.
            _log.warning("%s: %s did not take an alert: %s", tenant_id, place.place, problem)
            if problem.hopeless:
                news.done.append(place.name)
            else:
                self._quiet[place.name] = now + max(_PAUSE, min(problem.wait, _LONGEST_WISH))
        left = [one for one in places if one.name not in news.done]
        pause = None
        if left:
            pause = min(_PAUSE * 2 ** min(news.tries - 1, 10), _LONGEST)
            pause = max(pause, *(self._quiet.get(one.name, 0) - now for one in left))
        await self._finish(tenant_id, news, sent, pause)
        return _BETWEEN if ready else 0

    async def _send(
        self, tenant_id: str, company: Company, news: News, places: list[Destination]
    ) -> list[SendError | None]:
        """Send to all of them at the same time. None means that it arrived."""

        async def by_web(place: Destination) -> dict[str, SendError | None]:
            try:
                await webhook.send(self._client, place.webhook, news.alert)
            except SendError as problem:
                return {place.name: problem}
            return {place.name: None}

        async def by_mail(places: list[Destination]) -> dict[str, SendError | None]:
            letters = {one.email: f"{news.news_id}.{one.name.partition(':')[2]}" for one in places}
            found = await mail.send(self._threads[tenant_id], company.email, letters, news.alert)
            return {one.name: found[one.email] for one in places}

        work = [by_web(one) for one in places if one.webhook]
        if letters := [one for one in places if one.email]:
            work.append(by_mail(letters))
        found: dict[str, SendError | None] = {}
        for one in await asyncio.gather(*work, return_exceptions=True):
            if isinstance(one, dict):
                found |= one
            elif not isinstance(one, Exception):
                raise one
        # What the others got is kept, also when one of them broke in a way that nobody knew.
        return [found.get(one.name, SendError("it broke")) for one in places]

    async def _take(self, tenant_id: str, company: Company) -> News | None:
        found = more = None
        async with self._database.company(tenant_id) as connection:
            await connection.execute(_SKIP, tenant_id, company.severities)
            old = await connection.fetchval(_GIVE_UP, tenant_id)
            state = await connection.fetchrow(_STATE, tenant_id)
            full = state["sent"] >= _MOST
            if full and not state["quiet"]:
                await connection.execute(_GATHER, tenant_id)
            row = await connection.fetchrow(_TAKE, tenant_id, not full and not state["quiet"])
            if row is not None:
                mark = f"more:{row['news_id']}"
                if mark in row["done"]:
                    more = await connection.fetch(_MORE, tenant_id, mark)
                else:
                    found = await connection.fetchrow(_INCIDENT, tenant_id, row["incident_id"])
        if old:
            _log.error("%s: gave up %d alerts that waited for 24 hours", tenant_id, old)
        if row is None:
            return None
        # Outside of the transaction. A line that nobody can read must not come back at once
        # and stop all others.
        alert = None
        if more:
            alert = make_more({one["severity"]: one["incidents"] for one in more}, self._pages)
        elif found:
            alert = make_alert(
                row["kind"], row["incident_id"], found, self._titles, self._pages, company.details
            )
        return News(row["news_id"], row["incident_id"], row["tries"], list(row["done"]), alert)

    async def _finish(self, tenant_id: str, news: News, sent: bool, pause: float | None) -> None:
        async with self._database.company(tenant_id) as connection:
            await connection.execute(_FINISH, tenant_id, news.news_id, news.done, sent, pause)


async def _main() -> None:
    settings = read_settings().need("database_url", "alerts_file", "dashboard_url")
    companies = read_alerts(Path(settings.alerts_file))
    database, client = Database(settings.database_url), web_client()
    await database.open()
    try:
        await Worker(database, companies, settings.dashboard_url, client).run(stop_signal())
    finally:
        await client.aclose()
        await database.close()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(name)s %(levelname)s %(message)s")
    asyncio.run(_main())
