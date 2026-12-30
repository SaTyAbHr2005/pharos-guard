"""Move the events of vendor clouds from PostgreSQL into the queue, in their order.

pharos-decision stores an event in the same transaction as the verdict (D-077). It has no
password for the queue, because strangers can reach it. The store worker runs this next to its
own work: every server has one, and it may write to the queue. An event is deleted here only
after NATS has it on its disk. When the worker stops in between, the same event is sent again,
and the history keeps it once.
"""

import asyncio
import json
import logging
from collections.abc import Iterator
from typing import Any

import asyncpg

from ..api.callers import write_time
from ..contracts import MAX_MESSAGE_SIZE, ContractError, Event, from_value
from ..database import Database
from ..queue import Batch, Queue, QueueError
from . import vendor_late

_log = logging.getLogger("pharos.vendors")
MOST_EVENTS = 500  # in one batch, as for a device
MOST_BYTES = 1 << 20
# All that the listener writes. A computer also tells how its connectors are, and the listener
# must not say that something is protected.
_KINDS = ("prompt_submitted", "action_decided", "action_finished", "approval_updated")
_PAUSE = 1.0  # seconds, when there was nothing
_LONG_PAUSE = 5.0  # after a problem

# One worker at a time for each company, so that the order stays. The others go on with the next.
_TURN = "SELECT pg_try_advisory_xact_lock(hashtextextended('vendor events/' || $1::text, 24))"
# The size of all events up to this one. The first one is always taken.
_NEXT = f"""
SELECT id, event, created_at FROM (
    SELECT id, event, created_at, row_number() OVER (ORDER BY id) AS place,
        sum(octet_length(event::text)) OVER (ORDER BY id) AS size
    FROM (SELECT id, event, created_at FROM vendor_events WHERE tenant_id = $1
        ORDER BY id LIMIT {MOST_EVENTS}) AS waiting) AS one
WHERE place = 1 OR size <= {MOST_BYTES} ORDER BY id"""  # noqa: S608
# What came before somebody approved to delete the data of a person must not go into one batch
# with what came after it, because a batch has one time.
_CUT = """
SELECT min(decided_at) FROM erasures
WHERE tenant_id = $1 AND decided_at >= $2 AND decided_at < $3"""
_DEVICES = """
SELECT device_id, user_id FROM devices
WHERE tenant_id = $1 AND kind = 'vendor' AND device_id = ANY ($2)"""
# Who is behind an account at a vendor. Without a name it is everybody who is not named.
PERSON = """
SELECT user_id, device_id, groups FROM vendor_person($1, $2, $3, $4, NULL, $5, $6, NULL)"""
_DONE = "DELETE FROM vendor_events WHERE tenant_id = $1 AND id = ANY ($2)"
_FORGET = """
DELETE FROM vendor_requests WHERE tenant_id = $1 AND received_at <= now() - interval '15 minutes'"""


async def run(database: Database, queue: Queue, stop: asyncio.Event) -> None:
    """Work until stop is set."""
    while not stop.is_set():
        pause = _PAUSE
        try:
            if await once(database, queue):
                pause = 0.0
        except Exception as problem:  # noqa: BLE001 - its text could be private
            _log.warning("events of vendors wait: %s", type(problem).__name__)
            pause = _LONG_PAUSE
        try:
            await asyncio.wait_for(stop.wait(), pause)
        except TimeoutError:
            pass


async def once(database: Database, queue: Queue) -> int:
    """Move one batch of each company, and return the number of events."""
    moved, problems = 0, []
    for tenant_id in await database.companies_with_vendor_work():
        try:
            moved += await _move(database, queue, tenant_id)
            await vendor_late.tell(database, tenant_id)
        except (asyncpg.PostgresError, QueueError) as problem:  # the other companies go on
            problems.append(problem)
    if problems and not moved:
        raise problems[0]
    return moved


async def _move(database: Database, queue: Queue, tenant_id: str) -> int:
    async with database.company(tenant_id) as connection:
        if not await connection.fetchval(_TURN, tenant_id):
            return 0
        await connection.execute(_FORGET, tenant_id)
        rows = await connection.fetch(_NEXT, tenant_id)
        if not rows:
            return 0
        times = [row["created_at"] for row in rows]
        if cut := await connection.fetchval(_CUT, tenant_id, min(times), max(times)):
            rows = [row for row in rows if row["created_at"] <= cut]
        found = [_read(row["event"]) for row in rows]
        asked = sorted({one for one in map(_device, found) if one})
        owners = {
            row["device_id"]: row["user_id"]
            for row in await connection.fetch(_DEVICES, tenant_id, asked)
        }
        # The time of the server when the event was stored. It is not later, so that nothing
        # stays for longer than the company wants.
        received_at = write_time(max(row["created_at"] for row in rows))
        events = []
        for row, value in zip(rows, found, strict=True):
            event = checked(value, tenant_id, owners)
            if event is None:
                _log.error("%s: event %d of a vendor is wrong", tenant_id, row["id"])
            else:
                events.append(event | {"received_at": received_at})
        if events:
            await queue.put(Batch(tenant_id, received_at, events))
        await connection.execute(_DONE, tenant_id, [row["id"] for row in rows])
        return len(rows)


def _read(text: str) -> Any:
    """Return None for what nobody can read, such as 3,000 levels or a very long number."""
    try:
        return json.loads(text)
    except (ValueError, RecursionError):
        return None


def _device(value: Any) -> str | None:
    try:
        return str(value["actor"]["device_id"])
    except (KeyError, TypeError):
        return None


def checked(value: Any, tenant_id: str, owners: dict[str, str]) -> dict[str, Any] | None:
    """Return an event as it goes into the queue, or None when it is not one of a vendor.

    Whoever takes over the listener can write into the table. This way they cannot invent an
    event of a computer, of another company or of the history.
    """
    try:
        event = from_value(Event, value)
    except ContractError:
        return None
    actor = event.actor
    size = len(json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode())
    if (
        event.event_type not in _KINDS
        or event.session is None
        or size > MAX_MESSAGE_SIZE
        or event.tenant_id != tenant_id
        or actor.identity_source != "vendor"
        or owners.get(actor.device_id) != actor.user_id
        or event.imported
    ):
        return None
    return event.model_dump(exclude_unset=True)


def parts(events: list[dict[str, Any]]) -> Iterator[list[dict[str, Any]]]:
    """Cut a list of events into batches."""
    part, size = [], 0
    for one in events:
        length = len(json.dumps(one, ensure_ascii=False).encode())
        if part and (len(part) == MOST_EVENTS or size + length > MOST_BYTES):
            yield part
            part, size = [], 0
        part.append(one)
        size += length
    if part:
        yield part
