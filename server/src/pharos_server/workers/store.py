"""Move accepted events from the queue into the history, keep the session list, and
look for attacks in several steps.

Run it with: python -m pharos_server.workers.store
Everything here can happen twice without a difference, because a batch comes
again when the worker stops before it confirms.
"""

import asyncio
import logging
import signal
from collections import defaultdict
from dataclasses import replace
from datetime import datetime
from functools import partial
from typing import Any

import asyncpg

from ..approvals import APPROVAL_KEPT
from ..database import Database
from ..evidence import keep_tidy, open_cleaner
from ..history import History, HistoryError, HistoryRefused
from ..incidents import FORGET as FORGET_INCIDENTS
from ..incidents import forget
from ..queue import Batch, Delivery, Queue, QueueError
from ..settings import read_settings
from . import sequences, vendor_events

_log = logging.getLogger("pharos.worker")
_AT_ONCE = 40  # batches, so that all of them fit into the memory
_PAUSE = 5.0  # seconds after a problem
_LONG_PAUSE = 300.0  # for a batch that cannot be stored

_SAVE = """
INSERT INTO sessions AS old (tenant_id, session_id, parent_session_id, user_id, device_ids, agent,
    started_at, last_event_at, ended_at, stopped, labels)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (tenant_id, session_id, user_id) DO UPDATE SET
    device_ids = ARRAY(SELECT DISTINCT unnest(old.device_ids || excluded.device_ids) ORDER BY 1),
    parent_session_id = COALESCE(old.parent_session_id, excluded.parent_session_id),
    started_at = LEAST(old.started_at, excluded.started_at),
    last_event_at = GREATEST(old.last_event_at, excluded.last_event_at),
    ended_at = GREATEST(old.ended_at, excluded.ended_at),
    stopped = old.stopped OR excluded.stopped,
    labels = ARRAY(SELECT DISTINCT unnest(old.labels || excluded.labels) ORDER BY 1),
    stored_at = now()"""
# Until when the data of a person is deleted
_ERASED = """
SELECT user_id, max(decided_at) AS until FROM erasures
WHERE tenant_id = $1 AND user_id = ANY ($2) AND first_at IS NOT NULL GROUP BY user_id"""

_FORGET_REPORTS = "DELETE FROM reports WHERE tenant_id = $1 AND at <= now() - interval '180 days'"
# The queries of approvals.py look at the time themselves. This only keeps the table tidy.
# A row that somebody decides or uses at this moment is left for the next time.
_EXPIRE_APPROVALS = """
UPDATE approvals SET status = 'expired' WHERE tenant_id = $1 AND approval_id IN (
    SELECT approval_id FROM approvals
    WHERE tenant_id = $1 AND status IN ('pending', 'approved') AND expires_at <= now()
    FOR UPDATE SKIP LOCKED)"""
_FORGET_APPROVALS = f"DELETE FROM approvals WHERE tenant_id = $1 AND NOT {APPROVAL_KEPT}"  # noqa: S608
_SAVE_LEVEL = """
INSERT INTO connectors AS old (tenant_id, device_id, connector, protection_level, changed_at)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (tenant_id, device_id, connector) DO UPDATE SET
    protection_level = excluded.protection_level, changed_at = excluded.changed_at
WHERE old.changed_at <= excluded.changed_at"""


class Worker:
    """Takes batches until it is told to stop."""

    def __init__(self, database: Database, queue: Queue, history: History) -> None:
        self._database, self._queue, self._history = database, queue, history
        self._rules = sequences.read_rules()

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
        return await self._keep(deliveries)

    async def _keep(self, deliveries: list[Delivery]) -> int:
        if not deliveries:
            return 0
        try:
            batches = await self._without_erased([one.batch for one in deliveries])
            await self._history.add(batches)
            await self._summarize(batches)
            await sequences.check(self._database, self._rules, batches)
        except (HistoryRefused, asyncpg.DataError) as problem:
            return await self._one_by_one(deliveries, problem)
        except (HistoryError, asyncpg.PostgresError, asyncpg.InterfaceError, OSError) as problem:
            await self._later(deliveries, problem, _PAUSE)
            return 0
        except Exception as problem:  # noqa: BLE001 - one strange batch must not stop everybody
            return await self._one_by_one(deliveries, problem)
        await asyncio.gather(*(one.confirm() for one in deliveries))
        return len(deliveries)

    async def _one_by_one(self, deliveries: list[Delivery], problem: Exception) -> int:
        if len(deliveries) > 1:  # one of them is the reason, and the others must go on
            return sum([await self._keep([one]) for one in deliveries])
        # asyncpg can report a database that ended with this, and also an answer that it cannot
        # read. So the others are tried alone, but this one comes back soon.
        lost = isinstance(problem, asyncpg.InternalClientError)
        await self._later(deliveries, problem, _PAUSE if lost else _LONG_PAUSE)
        return 0

    async def _later(self, deliveries: list[Delivery], problem: Exception, pause: float) -> None:
        # Never thrown away: an accepted event has to arrive.
        _log.error("%d batches wait: %s", len(deliveries), type(problem).__name__)
        for one in deliveries:
            await one.later(pause)

    async def _without_erased(self, batches: list[Batch]) -> list[Batch]:
        """Leave out what came before somebody approved to delete the data of its person.

        This counts from the first pass of the cleaner on. Before it, an incident could still
        hold everything up, and then no event may be missing. What is stored right after this
        look goes with the second pass, which is at least 10 minutes later.
        """
        people: dict[str, set[str]] = defaultdict(set)
        for batch in batches:
            people[batch.tenant_id] |= {one["actor"]["user_id"] for one in batch.events}
        until: dict[tuple[str, str], datetime] = {}
        for tenant_id, ids in people.items():
            if ids:
                async with self._database.company(tenant_id) as connection:
                    for row in await connection.fetch(_ERASED, tenant_id, sorted(ids)):
                        until[tenant_id, row["user_id"]] = row["until"]
        if not until:
            return batches

        def stays(batch: Batch, event: dict[str, Any]) -> bool:
            end = until.get((batch.tenant_id, event["actor"]["user_id"]))
            return end is None or end < datetime.fromisoformat(batch.received_at)

        return [
            replace(batch, events=[one for one in batch.events if stays(batch, one)])
            for batch in batches
        ]

    async def _summarize(self, batches: list[Batch]) -> None:
        by_company: dict[str, list[dict[str, Any]]] = defaultdict(list)
        for batch in batches:
            by_company[batch.tenant_id] += batch.events
        for tenant_id, events in by_company.items():
            rows = [(tenant_id, *row) for row in summaries(events)]
            changes = [(tenant_id, *row) for row in levels(events)]
            if rows or changes or any(one["event_type"] == "edge_health" for one in events):
                async with self._database.company(tenant_id) as connection:
                    await sequences.check_devices(connection, tenant_id, self._rules, events)
                    await connection.executemany(_SAVE, rows)
                    await connection.executemany(_SAVE_LEVEL, changes)
                    # The API does the same, but only when somebody uses the reports.
                    await connection.execute(_FORGET_REPORTS, tenant_id)
                    await connection.execute(_EXPIRE_APPROVALS, tenant_id)
                    await connection.execute(_FORGET_APPROVALS, tenant_id)
                    await connection.execute(FORGET_INCIDENTS, tenant_id)


def summaries(events: list[dict[str, Any]]) -> list[tuple]:
    """Return one row for each session of a person in these events."""
    found: dict[tuple[str, str], dict[str, Any]] = {}
    for event in events:
        session, agent = event["session"], event["agent"]
        if session is None or agent is None:
            continue
        at, user_id = datetime.fromisoformat(event["occurred_at"]), event["actor"]["user_id"]
        row = found.setdefault(
            (session["id"], user_id),
            {
                "session_id": session["id"],
                "parent_session_id": None,
                "user_id": user_id,
                "device_ids": set(),
                "agent": agent["product"].replace("\0", ""),  # PostgreSQL cannot keep it
                "started_at": at,
                "last_event_at": at,
                "ended_at": None,
                "stopped": False,
                "labels": set(),
            },
        )
        row["device_ids"].add(event["actor"]["device_id"])
        row["parent_session_id"] = row["parent_session_id"] or session["parent_session_id"]
        row["started_at"] = min(row["started_at"], at)
        row["last_event_at"] = max(row["last_event_at"], at)
        if event["event_type"] == "session_ended":
            row["ended_at"] = max(row["ended_at"] or at, at)
        outcome, verdict = event["outcome"] or {}, event["verdict"] or {}
        if verdict.get("decision") == "deny" and (
            outcome.get("status") == "not_run"
            or event["event_type"] in ("prompt_submitted", "action_finished")
        ):
            row["stopped"] = True
        row["labels"] |= {*event["labels"], *event["labels_added"]}
    # Always in the same order, so that two workers never wait for each other.
    return [
        tuple(sorted(one) if isinstance(one, set) else one for one in found[name].values())
        for name in sorted(found)
    ]


def levels(events: list[dict[str, Any]]) -> list[tuple]:
    """Return the newest protection level of each connector in these events."""
    found: dict[tuple[str, str], tuple] = {}
    for event in events:
        if event["event_type"] != "connector_changed":
            continue
        what, device_id = event["details"], event["actor"]["device_id"]
        at = datetime.fromisoformat(event["occurred_at"])
        level = None if what["change"] == "removed" else what["protection_level"]
        name = (device_id, what["connector"])
        if name not in found or found[name][3] <= at:
            found[name] = (*name, level, at)
    return [found[name] for name in sorted(found)]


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
    cleaner = open_cleaner(settings, database)
    stop = asyncio.Event()
    for one in (signal.SIGINT, signal.SIGTERM):
        try:
            asyncio.get_running_loop().add_signal_handler(one, stop.set)
        except NotImplementedError:  # Windows ends the program right away, which is fine too
            pass
    await database.open()
    # On its own, because the object store can be slow, and events must not wait for it.
    # Incidents first. The evidence of one that is gone can then go in the same hour.
    work = [partial(forget, database), *([cleaner.tidy] if cleaner else [])]
    tidying = asyncio.create_task(keep_tidy(*work))
    moving = asyncio.create_task(vendor_events.run(database, queue, stop))
    try:
        await Worker(database, queue, history).run(stop)
    finally:
        tidying.cancel()
        moving.cancel()
        if cleaner:
            await cleaner.close()
        await queue.close()
        await history.close()
        await database.close()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(name)s %(levelname)s %(message)s")
    logging.getLogger("httpx").setLevel(logging.WARNING)  # it would write down every request
    asyncio.run(_main())
