"""Delete what is old, and the data of a person after an approved request.

Run it with: python -m pharos_server.workers.cleaner
It is the only program that can delete events, sessions and lines of the access log, and it has
users of its own in both databases. Everything here can stop in the middle and start again.
See docs/contracts.md section 14, "How long data is kept" and "Deleting the data of one person".
"""

import asyncio
import logging
from datetime import UTC, datetime, timedelta
from typing import Any

from .. import retention
from ..database import Database
from ..history import History, HistoryError
from ..settings import read_settings
from .loop import stop_signal

_log = logging.getLogger("pharos.cleaner")
_EVERY = 3600.0  # seconds
_BETWEEN = timedelta(minutes=10)  # the two passes. What was on its way is stored by then
_CLOCKS = timedelta(hours=1)  # so far the clocks of the two computers may differ
_PATIENCE = 600.0  # seconds for one question, because deleting a lot takes a while

# Decisions, news and history go together with their row. The object of an evidence goes with
# the store worker, when its incident is gone.
_DELETE = {
    "events": "DELETE FROM sessions WHERE tenant_id = $1 AND stored_at < $2",
    "reports": "DELETE FROM reports WHERE tenant_id = $1 AND at < $2",
    "approvals": "DELETE FROM approvals WHERE tenant_id = $1 AND requested_at < $2",
    # Nobody loses a case that somebody works on. The store worker deletes it after a year.
    "incidents": """DELETE FROM incidents
        WHERE tenant_id = $1 AND status = 'closed' AND GREATEST(updated_at, closed_at) < $2""",
    "access_log": "DELETE FROM access_log WHERE tenant_id = $1 AND at < $2",
}
# What a session at a vendor has touched goes with its events. An event that never reached the
# queue goes after the same time. The IDs of requests name nobody, and the store worker deletes
# them after 15 minutes. This is only for a server where it does not run.
_WITH_EVENTS = (
    "DELETE FROM vendor_sessions WHERE tenant_id = $1 AND updated_at < $2",
    "DELETE FROM vendor_events WHERE tenant_id = $1 AND created_at < $2",
    "DELETE FROM vendor_requests WHERE tenant_id = $1 AND received_at < $2",
)
# The history worker reads at most 90 days back.
_OLD_GONE = """
DELETE FROM vendor_gone WHERE tenant_id = $1 AND until < now() - interval '91 days'"""
# Requests that ended go with the log, which names them.
_OLD_ERASURES = """
DELETE FROM erasures WHERE tenant_id = $1 AND status NOT IN ('waiting', 'approved')
AND COALESCE(decided_at, asked_at) < $2"""
_RAN = """
INSERT INTO retention (tenant_id, kind, ran_at, deleted) VALUES ($1, $2, now(), $3)
ON CONFLICT (tenant_id, kind) DO UPDATE SET ran_at = excluded.ran_at, deleted = excluded.deleted"""

# The ID stays, because other records point to it. $3 is one person who left, whatever happened
# since then, or null for everybody who did not sign in, has no device that called and is not in
# an open case. Otherwise a stop would not hold for somebody who comes back.
_FORGET_PEOPLE = """
UPDATE users AS person SET name = 'Erased person', email = '', directory_id = '', groups = '{}',
    subject = 'gone:' || user_id, security_role = false
WHERE tenant_id = $1 AND subject <> 'gone:' || user_id
AND (user_id = $3::text OR ($3::text IS NULL AND COALESCE(groups_seen_at, created_at) < $2
    AND NOT EXISTS (SELECT FROM devices AS device WHERE device.tenant_id = $1
        AND device.user_id = person.user_id AND device.last_seen_at >= $2)
    AND NOT EXISTS (SELECT FROM stops WHERE stops.tenant_id = $1
        AND stops.user_id = person.user_id AND lifted_at IS NULL)
    AND NOT EXISTS (SELECT FROM incidents AS incident WHERE incident.tenant_id = $1
        AND incident.status <> 'closed' AND (incident.user_id = person.user_id
            OR incident.device_id IN (SELECT device_id FROM devices AS device
                WHERE device.tenant_id = $1 AND device.user_id = person.user_id)))))
RETURNING user_id"""
_AFTER_PEOPLE = (
    """UPDATE devices SET revoked_at = now()
       WHERE tenant_id = $1 AND user_id = ANY ($2) AND revoked_at IS NULL""",
    "DELETE FROM chat_accounts WHERE tenant_id = $1 AND user_id = ANY ($2)",
    "DELETE FROM chat_codes WHERE tenant_id = $1 AND user_id = ANY ($2)",
    # The records of the vendor still have the account, and nothing of it may come back.
    """INSERT INTO vendor_gone (tenant_id, vendor, account, until)
       SELECT tenant_id, vendor, vendor_account(tenant_id, vendor, vendor_user_id), now()
       FROM vendor_people WHERE tenant_id = $1 AND user_id = ANY ($2) AND vendor_user_id <> ''
       ON CONFLICT (tenant_id, vendor, account) DO UPDATE SET until = excluded.until""",
    # The account at the vendor is then somebody new, as for a login.
    "DELETE FROM vendor_people WHERE tenant_id = $1 AND user_id = ANY ($2)",
)

_APPROVED = """
SELECT erasure_id, user_id, person_left, decided_at, first_at FROM erasures
WHERE tenant_id = $1 AND status = 'approved' AND (first_at IS NULL OR first_at <= now() - $2::interval)
ORDER BY decided_at, erasure_id"""  # noqa: E501
_ABOUT = """(user_id = $2 OR device_id IN (
    SELECT device_id FROM devices WHERE tenant_id = $1 AND user_id = $2))"""
_IS_OPEN = f"""
SELECT EXISTS (SELECT FROM incidents WHERE tenant_id = $1 AND status <> 'closed' AND {_ABOUT})
OR EXISTS (SELECT FROM stops WHERE tenant_id = $1 AND user_id = $2 AND lifted_at IS NULL)"""  # noqa: S608
_NAMED = f"""
SELECT DISTINCT unnest(event_ids) FROM incidents WHERE tenant_id = $1 AND {_ABOUT}"""  # noqa: S608
# $3 is the time of the decision.
_ERASE = (
    "DELETE FROM sequence_events WHERE tenant_id = $1 AND user_id = $2 AND stored_at <= $3",
    "DELETE FROM reports WHERE tenant_id = $1 AND user_id = $2 AND at <= $3",
    "DELETE FROM approvals WHERE tenant_id = $1 AND requested_by = $2 AND requested_at <= $3",
    "DELETE FROM chat_accounts WHERE tenant_id = $1 AND user_id = $2 AND connected_at <= $3",
    "DELETE FROM vendor_events WHERE tenant_id = $1 AND user_id = $2 AND created_at <= $3",
    # The next request of such a session is checked from its beginning, so its labels come back.
    "DELETE FROM vendor_sessions WHERE tenant_id = $1 AND user_id = $2 AND updated_at <= $3",
)
# The worker can write a row after the decision for an event that came before it. So the
# history says which sessions go on: $3 are the ones that do. It has an event before there is a
# row, but one that came after $4 can be too new for the answer.
_ERASE_REST = (
    """DELETE FROM sequence_events WHERE tenant_id = $1 AND user_id = $2
       AND NOT session_id = ANY ($3) AND stored_at <= $4""",
    """DELETE FROM sessions WHERE tenant_id = $1 AND user_id = $2
       AND NOT session_id = ANY ($3) AND stored_at <= $4""",
)
_STARTS_LATER = """
UPDATE sessions SET started_at = $4
WHERE tenant_id = $1 AND user_id = $2 AND session_id = $3 AND started_at < $4"""


class ClockError(RuntimeError):
    """The clock here and the one of the database do not agree."""


class Cleaner:
    """Tidies up all companies. between is the time from the first pass to the second one."""

    def __init__(self, database: Database, history: History, between: timedelta = _BETWEEN) -> None:
        self._database, self._history, self._between = database, history, between

    async def run(self, stop: asyncio.Event) -> None:
        """Work at once and then every hour, until stop is set."""
        while not stop.is_set():
            try:
                await self.once()
            except Exception as problem:  # noqa: BLE001 - it has to go on with the next hour
                _log.error("nothing is deleted now: %s", _why(problem))
            try:
                await asyncio.wait_for(stop.wait(), _EVERY)
            except TimeoutError:
                pass

    async def once(self) -> None:
        """Go through every company. A problem with one thing never stops the others."""
        for tenant_id in await self._database.companies():
            for kind in retention.KINDS:
                try:
                    await self._tidy(tenant_id, kind)
                except Exception as problem:  # noqa: BLE001 - its text could be private
                    _log.error("%s: %s wait: %s", tenant_id, kind, _why(problem))
            try:
                await self._erasures(tenant_id)
            except Exception as problem:  # noqa: BLE001
                _log.error("%s: erasures wait: %s", tenant_id, _why(problem))

    async def _tidy(self, tenant_id: str, kind: str) -> None:
        async with self._database.company(tenant_id) as connection:
            now = await connection.fetchval("SELECT now()")
            if abs(now - datetime.now(UTC)) > _CLOCKS:
                raise ClockError  # one of them is wrong, and what is deleted never comes back
            before = oldest_day((await retention.days(connection, tenant_id))[kind], now)
        deleted = 0
        # No connection is held while ClickHouse works.
        if kind == "previews":
            deleted = await self._history.clear_previews(tenant_id, before)
        elif kind == "events":
            deleted = await self._history.delete_events(tenant_id, before)
        async with self._database.company(tenant_id) as connection:
            if kind == "people":
                deleted = await _forget_people(connection, tenant_id, before)
            elif kind in _DELETE:
                done = await connection.execute(_DELETE[kind], tenant_id, before)
                deleted += int(done.split()[-1])  # such as DELETE 3
            if kind == "events":
                for query in _WITH_EVENTS:
                    await connection.execute(query, tenant_id, before)
                await connection.execute(_OLD_GONE, tenant_id)
            if kind == "access_log":
                await connection.execute(_OLD_ERASURES, tenant_id, before)
            await connection.execute(_RAN, tenant_id, kind, deleted)

    async def _erasures(self, tenant_id: str) -> None:
        async with self._database.company(tenant_id) as connection:
            rows = await connection.fetch(_APPROVED, tenant_id, self._between)
        for row in rows:
            try:
                await self._erase(tenant_id, row)
            except Exception as problem:  # noqa: BLE001
                _log.error("%s waits: %s", row["erasure_id"], _why(problem))

    async def _erase(self, tenant_id: str, row: Any) -> None:
        user_id, until = row["user_id"], row["decided_at"]
        who = (tenant_id, user_id)
        async with self._database.company(tenant_id) as connection:
            # The same lock as in sequences.py, so that no incident opens in between.
            await connection.execute(
                "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", f"{tenant_id}/{user_id}"
            )
            if row["first_at"] is None and await connection.fetchval(_IS_OPEN, *who):
                _log.info("%s waits", row["erasure_id"])  # why is not for everybody
                return
            named = [one[0] for one in await connection.fetch(_NAMED, *who)]
            for query in _ERASE:
                await connection.execute(query, *who, until)
            await connection.execute(
                "DELETE FROM chat_codes WHERE tenant_id = $1 AND user_id = $2", *who
            )
            asked = await connection.fetchval("SELECT now()")
        await self._history.delete_person(*who, until, named)
        later = await self._history.sessions_after(*who, until)
        async with self._database.company(tenant_id) as connection:
            for query in _ERASE_REST:
                await connection.execute(query, *who, sorted(later), asked)
            await connection.executemany(
                _STARTS_LATER, [(*who, session, first) for session, first in later.items()]
            )
            if row["first_at"] is None:
                change = "first_at = now()"
            else:
                change = "status = 'done', done_at = now()"
                if row["person_left"]:
                    await _forget_people(connection, tenant_id, until, user_id)
            await connection.execute(
                f"""UPDATE erasures SET {change}
                    WHERE tenant_id = $1 AND erasure_id = $2 AND status = 'approved'""",  # noqa: S608
                tenant_id,
                row["erasure_id"],
            )


def _why(problem: Exception) -> str:
    """Say what went wrong. Other texts than these could be private."""
    return str(problem) if isinstance(problem, HistoryError) else type(problem).__name__


def oldest_day(days: int, now: datetime) -> datetime:
    """Return the start of the first day that stays. It changes once a day, so ClickHouse has
    to rewrite its parts at most once a day for each kind."""
    today = now.astimezone(UTC)
    return today.replace(hour=0, minute=0, second=0, microsecond=0) - timedelta(days=days)


async def _forget_people(
    connection: Any, tenant_id: str, before: datetime, user_id: str | None = None
) -> int:
    """Forget who somebody is: one person, or all who are not seen any more. Return the number."""
    rows = await connection.fetch(_FORGET_PEOPLE, tenant_id, before, user_id)
    ids = [row["user_id"] for row in rows]
    if ids:
        for query in _AFTER_PEOPLE:
            await connection.execute(query, tenant_id, ids)
    return len(ids)


async def _main() -> None:
    settings = read_settings().need("database_url", "clickhouse_password")
    database = Database(settings.database_url, _PATIENCE)
    history = History(
        settings.clickhouse_url,
        settings.clickhouse_user,
        settings.clickhouse_password,
        _PATIENCE,
    )
    stop = stop_signal()
    await database.open()
    try:
        await Cleaner(database, history).run(stop)
    finally:
        await history.close()
        await database.close()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(name)s %(levelname)s %(message)s")
    logging.getLogger("httpx").setLevel(logging.WARNING)  # it would write down every request
    asyncio.run(_main())
