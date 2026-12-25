"""Send the news about approvals to Slack and Microsoft Teams.

Run it with: python -m pharos_server.workers.chat
A line in approval_news is taken for a minute, sent, and then marked. When the worker
stops in between, another one sends it again. So a message can come twice, but never gets
lost while the request is open.
"""

import asyncio
import json
import logging
import signal
import time
from dataclasses import dataclass
from pathlib import Path
from typing import Any

import httpx

from ..chat import slack, teams
from ..chat.config import Chat, Company, read_chat
from ..chat.message import Request, make_request, read_context
from ..chat.web import SendError, web_client
from ..database import Database
from ..settings import read_settings

_log = logging.getLogger("pharos.chat")
_BETWEEN = 1.0  # seconds. Slack allows one message in a second for each channel
_IDLE = 2.0
_PAUSE = 5.0  # seconds after a problem, and twice as long each time
_LONGEST = 900.0

_TAKE = """
UPDATE approval_news SET tries = tries + 1, next_try_at = now() + interval '1 minute'
WHERE tenant_id = $1 AND news_id = (
    SELECT news_id FROM approval_news
    WHERE tenant_id = $1 AND sent_at IS NULL AND next_try_at <= now()
    ORDER BY news_id LIMIT 1 FOR UPDATE SKIP LOCKED)
RETURNING news_id, approval_id, approver, kind, message_ref, tries,
    made_at < now() - interval '24 hours' AS old"""
_REQUEST = """
SELECT approval.summary, approval.context, person.name,
    CASE WHEN approval.status = 'pending' AND approval.expires_at <= now() THEN 'expired'
        ELSE approval.status END AS status
FROM approvals AS approval JOIN users AS person
    ON person.tenant_id = approval.tenant_id AND person.user_id = approval.requested_by
WHERE approval.tenant_id = $1 AND approval.approval_id = $2"""
_DECISIONS = """
SELECT decision.approver, person.name, decision.decision
FROM approval_decisions AS decision JOIN users AS person USING (tenant_id, user_id)
WHERE tenant_id = $1 AND decision.approval_id = $2
ORDER BY decision.decided_at, decision.approver"""
_FIRST = """
SELECT message_ref, sent_at IS NULL AND next_try_at <> 'infinity' AS waits FROM approval_news
WHERE tenant_id = $1 AND approval_id = $2 AND approver = $3 AND kind = 'requested'
ORDER BY news_id LIMIT 1"""


@dataclass
class News:
    """One line of the table, with what is needed to write the message."""

    news_id: int
    approver: str
    kind: str
    tries: int
    request: Request | None
    places: dict[str, Any]  # where the message is, for each service that has it
    waits: bool  # the first message is still on its way
    old: bool  # nobody needs a change of the message after so long


class Worker:
    """Sends for every company in the file. No company waits for another one."""

    def __init__(self, database: Database, chat: Chat, client: httpx.AsyncClient) -> None:
        self._database, self._chat, self._client = database, chat, client
        self._slack = slack.Slack(client)
        self._quiet: dict[tuple[str, str], float] = {}  # until when a service wants no message

    async def run(self, stop: asyncio.Event) -> None:
        """Work until stop is set."""
        await asyncio.gather(*(self._serve(one, stop) for one in self._chat.companies))

    async def _serve(self, tenant_id: str, stop: asyncio.Event) -> None:
        while not stop.is_set():
            try:
                pause = await self.once(tenant_id)
            except Exception as problem:  # noqa: BLE001 - the text could hold something private
                _log.error("%s: the news wait: %s", tenant_id, type(problem).__name__)
                pause = _PAUSE
            try:
                await asyncio.wait_for(stop.wait(), pause)
            except TimeoutError:
                pass

    async def once(self, tenant_id: str) -> float:
        """Send one line of this company, and return the seconds until the next one."""
        news = await self._take(tenant_id)
        if news is None:
            return _IDLE
        company = self._chat.companies[tenant_id]
        if news.waits:
            await self._later(tenant_id, news, _PAUSE)
            return 0
        if news.request is None or not self._is_wanted(news, company):
            await self._give_up(tenant_id, news)
            return 0
        problems = []
        for name, send in (("slack", self._to_slack), ("teams", self._to_teams)):
            try:
                left = self._quiet.get((tenant_id, name), 0) - time.monotonic()
                if left > 0:
                    raise SendError("it asked for a pause", wait=left)
                await send(company, news)
            except SendError as problem:
                self._quiet[tenant_id, name] = time.monotonic() + problem.wait
                # The text of the error holds no password and no address.
                _log.warning(
                    "%s: %s did not take a message for %s: %s",
                    tenant_id, name, news.approver, problem,
                )  # fmt: skip
                problems.append(problem)
        if not problems:
            await self._done(tenant_id, news)
        elif all(one.hopeless for one in problems) or (news.kind == "closed" and news.old):
            await self._give_up(tenant_id, news)
        else:
            pause = min(_PAUSE * 2 ** min(news.tries - 1, 10), _LONGEST)
            await self._later(tenant_id, news, max(pause, *(one.wait for one in problems)))
        return _BETWEEN

    def _is_wanted(self, news: News, company: Company) -> bool:
        """Say whether somebody still needs this message."""
        if news.kind == "closed":
            return "slack" in news.places and company.slack is not None
        decided = any(one[0] == news.approver for one in news.request.decisions)
        parts = [one for one in (company.slack, company.teams) if one]
        # A group without a channel gets no message. That is normal.
        return (
            news.request.status == "pending"
            and not decided
            and any(news.approver in one.channels for one in parts)
        )

    async def _to_slack(self, company: Company, news: News) -> None:
        settings, place = company.slack, news.places.get("slack")
        if settings is None:
            return
        message = slack.write(news.request, self._chat, settings.details, news.approver)
        if news.kind == "closed":
            await self._slack.update(settings, *place, message)
        elif news.approver in settings.channels and not place:
            channel = settings.channels[news.approver]
            news.places["slack"] = list(await self._slack.send(settings, channel, message))

    async def _to_teams(self, company: Company, news: News) -> None:
        # A workflow does not say where its message is, so nobody can change it later.
        settings = company.teams
        if settings is None or news.kind == "closed" or "teams" in news.places:
            return
        if news.approver in settings.channels:
            message = teams.write(news.request, self._chat, settings.details)
            await teams.send(self._client, settings.channels[news.approver], message)
            news.places["teams"] = True

    async def _take(self, tenant_id: str) -> News | None:
        found, decisions, first = None, [], None
        async with self._database.company(tenant_id) as connection:
            row = await connection.fetchrow(_TAKE, tenant_id)
            if row is None:
                return None
            which = (tenant_id, row["approval_id"])
            found = await connection.fetchrow(_REQUEST, *which)
            decisions = await connection.fetch(_DECISIONS, *which)
            if row["kind"] == "closed":
                first = await connection.fetchrow(_FIRST, *which, row["approver"])
        # Outside of the transaction. A line that nobody can read must not come back at once
        # and stop all others.
        places = json.loads((first or row)["message_ref"] or "{}")
        request = found and make_request(
            row["approval_id"],
            found["status"],
            found["name"],
            found["summary"],
            read_context(found["context"]),
            [tuple(one) for one in decisions],
        )
        return News(
            news_id=row["news_id"],
            approver=row["approver"],
            kind=row["kind"],
            tries=row["tries"],
            request=request,
            places=places,
            waits=bool(first and first["waits"] and "slack" not in places),
            old=row["old"],
        )

    async def _done(self, tenant_id: str, news: News) -> None:
        await self._mark(
            "UPDATE approval_news SET sent_at = now(), message_ref = $3"
            " WHERE tenant_id = $1 AND news_id = $2",
            tenant_id, news.news_id, json.dumps(news.places),
        )  # fmt: skip

    async def _later(self, tenant_id: str, news: News, seconds: float) -> None:
        # What one service has got already is kept, so that it does not get it twice.
        await self._mark(
            "UPDATE approval_news SET message_ref = $3,"
            " next_try_at = now() + make_interval(secs => $4)"
            " WHERE tenant_id = $1 AND news_id = $2",
            tenant_id, news.news_id, json.dumps(news.places) if news.places else None, seconds,
        )  # fmt: skip

    async def _give_up(self, tenant_id: str, news: News) -> None:
        """Never look at this line again. sent_at stays empty, because nothing was sent."""
        await self._mark(
            "UPDATE approval_news SET next_try_at = 'infinity'"
            " WHERE tenant_id = $1 AND news_id = $2",
            tenant_id, news.news_id,
        )  # fmt: skip

    async def _mark(self, query: str, tenant_id: str, *values: Any) -> None:
        async with self._database.company(tenant_id) as connection:
            await connection.execute(query, tenant_id, *values)


async def _main() -> None:
    settings = read_settings().need("database_url", "chat_file", "dashboard_url")
    chat = read_chat(Path(settings.chat_file), settings.dashboard_url)
    database, client = Database(settings.database_url), web_client()
    stop = asyncio.Event()
    for one in (signal.SIGINT, signal.SIGTERM):
        try:
            asyncio.get_running_loop().add_signal_handler(one, stop.set)
        except NotImplementedError:  # Windows ends the program right away, which is fine too
            pass
    await database.open()
    try:
        await Worker(database, chat, client).run(stop)
    finally:
        await client.aclose()
        await database.close()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(name)s %(levelname)s %(message)s")
    asyncio.run(_main())
