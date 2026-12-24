"""Move accepted events from the queue into the history, and keep the session list.

Run it with: python -m pharos_server.workers.store
Everything here can happen twice without a difference, because a batch comes
again when the worker stops before it confirms.
"""

import asyncio
import logging
import signal
from collections import defaultdict
from datetime import datetime
from typing import Any

import asyncpg

from ..database import Database
from ..history import History, HistoryError
from ..queue import Batch, Delivery, Queue, QueueError
from ..settings import read_settings

_log = logging.getLogger("pharos.worker")
_AT_ONCE = 20  # batches
_PAUSE = 5.0  # seconds after a problem

_SAVE = """
INSERT INTO sessions AS old (tenant_id, session_id, parent_session_id, user_id, device_id, agent,
    started_at, last_event_at, ended_at, stopped, labels)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (tenant_id, session_id) DO UPDATE SET
    parent_session_id = COALESCE(old.parent_session_id, excluded.parent_session_id),
    started_at = LEAST(old.started_at, excluded.started_at),
    last_event_at = GREATEST(old.last_event_at, excluded.last_event_at),
    ended_at = GREATEST(old.ended_at, excluded.ended_at),
    stopped = old.stopped OR excluded.stopped,
    labels = ARRAY(SELECT DISTINCT unnest(old.labels || excluded.labels) ORDER BY 1)
WHERE old.device_id = excluded.device_id"""


class Worker:
    """Takes batches until it is told to stop."""

    def __init__(self, database: Database, queue: Queue, history: History) -> None:
        self._database, self._queue, self._history = database, queue, history

    async def run(self, stop: asyncio.Event) -> None:
        """Work until stop is set."""
        while not stop.is_set():
            try:
                await self.once()
            except QueueError as problem:
                _log.warning("%s", problem)
                await _sleep(stop, _PAUSE)

    async def once(self, wait: float = 1.0) -> int:
        """Store what is waiting, and return the number of batches."""
        deliveries = await self._queue.take(_AT_ONCE, wait)
        by_company: dict[tuple[str, str], list[Delivery]] = defaultdict(list)
        for one in deliveries:
            by_company[one.batch.tenant_id, one.batch.received_at].append(one)
        done = 0
        for together in by_company.values():
            try:
                await self._store([one.batch for one in together])
            except (
                HistoryError,
                asyncpg.PostgresError,
                asyncpg.InterfaceError,
                OSError,
            ) as problem:
                # Never thrown away: an accepted event has to arrive.
                _log.warning("%d batches wait: %s", len(together), type(problem).__name__)
                for one in together:
                    await one.later(_PAUSE)
                continue
            for one in together:
                await one.confirm()
            done += len(together)
        return done

    async def _store(self, batches: list[Batch]) -> None:
        tenant_id, received_at = batches[0].tenant_id, batches[0].received_at
        events = [event for batch in batches for event in batch.events]
        await self._history.add(tenant_id, received_at, events)
        rows = summaries(events)
        if rows:
            async with self._database.company(tenant_id) as connection:
                await connection.executemany(_SAVE, [(tenant_id, *row) for row in rows])


def summaries(events: list[dict[str, Any]]) -> list[tuple]:
    """Return one row for each session in these events."""
    found: dict[str, dict[str, Any]] = {}
    for event in events:
        session = event["session"]
        if session is None:
            continue
        at = datetime.fromisoformat(event["occurred_at"])
        row = found.setdefault(
            session["id"],
            {
                "session_id": session["id"],
                "parent_session_id": None,
                "user_id": event["actor"]["user_id"],
                "device_id": event["actor"]["device_id"],
                "agent": event["agent"]["product"],
                "started_at": at,
                "last_event_at": at,
                "ended_at": None,
                "stopped": False,
                "labels": set(),
            },
        )
        row["parent_session_id"] = row["parent_session_id"] or session["parent_session_id"]
        row["started_at"] = min(row["started_at"], at)
        row["last_event_at"] = max(row["last_event_at"], at)
        if event["event_type"] == "session_ended":
            row["ended_at"] = max(row["ended_at"] or at, at)
        outcome, verdict = event["outcome"] or {}, event["verdict"] or {}
        if verdict.get("decision") == "deny" and (
            outcome.get("status") == "not_run" or event["event_type"] == "prompt_submitted"
        ):
            row["stopped"] = True
        row["labels"] |= {*event["labels"], *event["labels_added"]}
    # Always in the same order, so that two workers never wait for each other.
    return [
        (*list(found[name].values())[:-1], sorted(found[name]["labels"])) for name in sorted(found)
    ]


async def _sleep(stop: asyncio.Event, seconds: float) -> None:
    try:
        await asyncio.wait_for(stop.wait(), seconds)
    except TimeoutError:
        pass


async def _main() -> None:
    settings = read_settings().need("database_url", "nats_password", "clickhouse_password")
    database = Database(settings.database_url)
    queue = Queue(settings.nats_url, settings.nats_user, settings.nats_password)
    history = History(
        settings.clickhouse_url, settings.clickhouse_user, settings.clickhouse_password
    )
    stop = asyncio.Event()
    for one in (signal.SIGINT, signal.SIGTERM):
        try:
            asyncio.get_running_loop().add_signal_handler(one, stop.set)
        except NotImplementedError:  # Windows ends the program right away, which is fine too
            pass
    await database.open()
    try:
        await Worker(database, queue, history).run(stop)
    finally:
        await queue.close()
        await history.close()
        await database.close()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(name)s %(levelname)s %(message)s")
    asyncio.run(_main())
