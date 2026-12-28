"""Read the records of vendors: conversations, and what they say about their hook.

Run it with: python -m pharos_server.workers.vendor_history
PHAROS_HISTORY_FILE names a file like deploy/history.example.json. Nobody could stop what is
read here, so it becomes events with `imported` (D-080). Reading twice changes nothing, so every
run can break off anywhere and starts again a little before the place where the last one was.
"""

import asyncio
import json
import logging
from collections import Counter
from collections.abc import AsyncIterator, Awaitable, Callable
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Annotated, Any

from pydantic import Field, TypeAdapter

from .. import retention
from ..api.callers import write_time
from ..bundles import DecisionError, Engine, RefusedError
from ..chat.config import TenantName, Token, _Part, read_private
from ..compliance import (
    Records,
    RecordsError,
    RecordsRefusedError,
    TooLargeError,
    following,
    rows,
)
from ..contracts import ContractError, Event, from_value
from ..database import Database
from ..history import IMPORTED_FROM
from ..ids import new_id
from ..incidents import add_history, save
from ..queue import Batch, Queue, QueueError
from ..settings import read_settings
from . import sequences
from .loop import serve, stop_signal
from .vendor_events import parts

_log = logging.getLogger("pharos.history")
VENDOR = "claude_enterprise"
_EVERY = 900.0  # seconds between two runs
_SOON = 120.0  # after a run that did not finish, or while another worker has the turn
_OVERLAP = timedelta(hours=2)  # each run starts so long before the last one that finished
_PAGE_TIME = timedelta(hours=20)  # a page of a list counts for 24 hours
_REMOTE_DAYS = 29  # the vendor refuses to look further back for new activity
_LATE = timedelta(minutes=2)  # an activity can be asked for after about a minute
_MOST_SEEN = 500  # activities that are remembered, because one can come twice
_TELL_EVERY = timedelta(hours=1)  # one line in an incident, so that a bad day does not fill it
_MOST_MESSAGES = 1000  # in one question to pharos-decision
_MOST_BYTES = 15 << 20
_CHAT_SURFACE = "claude-ai"
_UNCHECKED = "inference_hooks_request_failed_open"
_STOPPED = "inference_hooks_circuit_breaker_tripped"
_RULE = "gap.vendor_unchecked"

_PERSON = """
SELECT user_id, device_id, groups FROM vendor_person($1, $2, $3, $4, NULL, $5, $6)"""
_ERASED = """
SELECT max(decided_at) FROM erasures
WHERE tenant_id = $1 AND user_id = $2 AND status IN ('approved', 'done')"""
_GONE = """
SELECT until FROM vendor_gone
WHERE tenant_id = $1 AND vendor = $2 AND account = vendor_account($1, $2, $3)"""
_SAVE = """
INSERT INTO vendor_imports AS old (tenant_id, vendor, cursors, events) VALUES ($1, $2, $3::jsonb, $4)
ON CONFLICT (tenant_id, vendor) DO UPDATE
SET cursors = excluded.cursors, events = old.events + excluded.events"""  # noqa: E501
_RAN = """
INSERT INTO vendor_imports (tenant_id, vendor, last_run_at, problem) VALUES ($1, $2, now(), $3)
ON CONFLICT (tenant_id, vendor) DO UPDATE
SET last_run_at = excluded.last_run_at, problem = excluded.problem"""


class Source(_Part):
    """What one company lets Pharos read. The key is in no other place."""

    key: Token
    days: Annotated[int, Field(ge=1, le=90)]
    chats: bool
    local_sessions: bool
    remote_sessions: bool


class Company(_Part):
    """The vendors of one company."""

    claude_enterprise: Source


_FILE = TypeAdapter(dict[TenantName, Company])
_KNOWN = {VENDOR, *Source.model_fields}


def read_sources(path: Path) -> dict[str, Source]:
    """Read and check the file."""
    found = read_private(path, "history", _FILE, _KNOWN)
    return {tenant_id: company.claude_enterprise for tenant_id, company in found.items()}


class StoppedError(RuntimeError):
    """Somebody ends the program."""


class Worker:
    """Reads for every company in the file. No company waits for another one."""

    def __init__(
        self,
        database: Database,
        queue: Queue,
        engine: Engine,
        sources: dict[str, Source],
        records: Callable[[str], Records],
        stop: asyncio.Event | None = None,
    ) -> None:
        self._database, self._queue, self._engine = database, queue, engine
        self._sources = sources
        self._records = {name: records(one.key) for name, one in sources.items()}
        self._stop = stop or asyncio.Event()

    async def close(self) -> None:
        """Close every connection to the vendor."""
        for one in self._records.values():
            await one.close()

    async def once(self, tenant_id: str) -> float:
        """Read what is new for one company, and say how long to wait."""
        turn = await self._database.take_turn(f"vendor-history/{tenant_id}", tenant_id)
        if turn is None:
            return _SOON
        try:
            return await self._read(tenant_id)
        except StoppedError:
            return 0.0
        finally:
            await self._database.end_turn(turn, tenant_id)

    async def _read(self, tenant_id: str) -> float:
        source = self._sources[tenant_id]
        async with self._database.company(tenant_id) as connection:
            known = await connection.fetchval(
                "SELECT cursors FROM vendor_imports WHERE tenant_id = $1 AND vendor = $2",
                tenant_id,
                VENDOR,
            )
            kept = (await retention.days(connection, tenant_id))["events"]
        # What the company would have deleted by now must not come back.
        source = source.model_copy(update={"days": min(source.days, kept)})
        run = _Run(self, tenant_id, source, self._records[tenant_id], json.loads(known or "{}"))
        work: list[tuple[str, Callable[[], Awaitable[None]]]] = [("the hook", run.activities)]
        if source.chats:
            work.append(("chats", run.chats))
        if source.local_sessions:
            work.append(("local sessions", lambda: run.sessions("local")))
        if source.remote_sessions:
            work.append(("remote sessions", lambda: run.sessions("remote")))
        problems = []
        for name, one in work:
            try:
                await one()
            except (RecordsError, DecisionError, QueueError) as problem:
                # The key can have the right for one part and not for another one.
                problems.append(f"{name}: {problem}")
        if run.skipped:
            problems.append(f"{run.skipped} conversations could not be read completely")
        text = "; ".join(problems)[:300] or None
        async with self._database.company(tenant_id) as connection:
            await connection.execute(_RAN, tenant_id, VENDOR, text)
        if text:
            _log.warning("%s: %s", tenant_id, text)
        return _SOON if len(problems) > bool(run.skipped) else _EVERY


class _Run:
    """One time through the records of a company."""

    def __init__(
        self, worker: Worker, tenant_id: str, source: Source, records: Records, cursors: Any
    ) -> None:
        self._worker, self._tenant_id = worker, tenant_id
        self._source, self._records, self._cursors = source, records, cursors
        self._now = datetime.now(UTC)
        self._oldest = self._now - timedelta(days=source.days)
        self._new = 0  # events that no earlier run had
        self.skipped = 0

    def _state(self, name: str) -> dict[str, Any]:
        return self._cursors.setdefault(name, {})

    async def _save(self) -> None:
        async with self._worker._database.company(self._tenant_id) as connection:
            await self._save_in(connection)

    async def _save_in(self, connection: Any) -> None:
        text = json.dumps(self._cursors)
        await connection.execute(_SAVE, self._tenant_id, VENDOR, text, self._new)
        self._new = 0

    # Conversations

    async def chats(self) -> None:
        """Read the chats that changed, the oldest change first. The place is kept after each
        page, so a run that breaks off goes on there."""
        state = self._state("chats")
        state.setdefault("run", write_time(self._now))
        while True:
            place = state.get("after")
            since = {"updated_at.gte": write_time(self._since(state))}
            query = {"order_by": "updated_at", "limit": 100}
            try:
                page = await self._records.get(
                    "/apps/chats", query | ({"after_id": place} if place else since)
                )
            except RecordsRefusedError as problem:
                if not place or problem.status != 400:
                    raise
                del state["after"]  # the vendor does not know the place any more
                continue
            for chat in rows(page, "data"):
                if not chat.get("deleted_at"):
                    messages = self._records.chat_messages(str(chat.get("id")))
                    await self._conversation(chat, _CHAT_SURFACE, messages, state)
            if page.get("last_id"):
                state["after"] = page["last_id"]
            if not page.get("has_more"):
                break
            following(page.get("last_id"), place)
            await self._save()
        state["done"] = state.pop("run")
        await self._save()

    async def sessions(self, kind: str) -> None:
        """Read the sessions with new activity. kind is local or remote."""
        state = self._state(kind)
        begun = _moment(state.get("run"))
        if begun is None or self._now - begun > _PAGE_TIME:
            since = self._since(state)
            if kind == "remote":
                since = max(since, self._now - timedelta(days=_REMOTE_DAYS))
            state |= {"run": write_time(self._now), "since": write_time(since), "page": None}
        query = {"updated_at.gte": state["since"], "limit": 100}
        if kind == "remote":
            query["order_by"] = "updated_at"
        while True:
            place = state["page"]
            try:
                page = await self._records.get(
                    f"/apps/sessions/{kind}", query | ({"page": place} if place else {})
                )
            except RecordsRefusedError as problem:
                if not place or problem.status != 400:
                    raise
                state["page"] = None  # it is too old, so the list starts again
                continue
            for session in rows(page, "data"):
                messages = self._records.session_messages(kind, str(session.get("id")))
                await self._conversation(session, session.get("product_surface"), messages, state)
            if page.get("next_page") is None:
                break
            state["page"] = following(page["next_page"], place)
            await self._save()
        state["done"] = state["run"]
        for name in ("run", "since", "page"):
            del state[name]
        await self._save()

    def _since(self, state: dict[str, Any]) -> datetime:
        """Return from when on messages can be new. An older one was there in the last run that
        finished."""
        done = _moment(state.get("done"))
        return max(self._oldest, done - _OVERLAP) if done else self._oldest

    async def _conversation(
        self,
        about: dict[str, Any],
        surface: Any,
        messages: AsyncIterator[dict[str, Any]],
        state: dict[str, Any],
    ) -> None:
        if self._worker._stop.is_set():
            raise StoppedError
        user = about.get("user") if isinstance(about.get("user"), dict) else {}
        account = _text(user.get("id"))
        async with self._worker._database.company(self._tenant_id) as connection:
            # Somebody who was forgotten here must not be made again for something old.
            gone = await connection.fetchval(_GONE, self._tenant_id, VENDOR, account)
            if gone and (_moment(about.get("updated_at")) or gone) <= gone:
                return
            # Without a user it belongs to nobody who is known.
            person = await connection.fetchrow(
                _PERSON,
                self._tenant_id,
                VENDOR,
                account,
                _text(user.get("email_address")) or None,
                new_id("usr"),
                new_id("dev"),
            )
            # What was deleted for this person must not come back from the vendor.
            erased = await connection.fetchval(_ERASED, self._tenant_id, person["user_id"])
            erased = max((one for one in (erased, gone) if one), default=None)
        session = {"id": _text(about.get("id")), "surface": _text(surface) or None}
        told = _Conversation(self, session, dict(person), _moment(state.get("done")))
        since = self._since(state)
        try:
            async for message in messages:
                at = _moment(message.get("created_at"))
                if (
                    at is None
                    or not since <= at <= self._now + timedelta(days=1)
                    or (erased and at <= erased)
                ):
                    continue
                if (one := _message(message)) is not None:
                    await told.add(one)
            await told.finish()
        except RecordsRefusedError as problem:
            await told.finish()  # what came before the problem counts
            if problem.status in (401, 403):
                raise
            if problem.status != 404:  # it is gone, or it has not begun
                self.skipped += 1
        except TooLargeError:
            await told.finish()
            self.skipped += 1
        self.skipped += told.refused

    # What the vendor says about the hook

    async def activities(self) -> None:
        """Look for requests that nobody checked, and for a hook that the vendor has stopped."""
        try:
            await self._activities()
        except RecordsRefusedError as problem:
            state = self._state("activities")
            if problem.status != 400 or not state.get("before"):
                raise
            # The vendor does not know the place any more. What was counted is still remembered.
            del state["before"]
            state["from"] = write_time(self._since(state))
            await self._activities()

    async def _activities(self) -> None:
        state, found = self._state("activities"), _Unchecked()
        seen = dict.fromkeys(state.get("seen", ()))
        newest = state.get("before")  # it changes only together with the incident
        query = {"activity_types[]": [_STOPPED, _UNCHECKED], "limit": 1000}
        query["created_at.lte"] = write_time(self._now - _LATE)
        if newest:
            # The newest one that is known. What is newer comes in pages, too. The last minutes
            # wait, because an older activity can still arrive there.
            while True:
                page = await self._records.get("/activities", query | {"before_id": newest})
                found.add(rows(page, "data"), seen)
                if not page.get("has_more"):
                    newest = page.get("first_id") or newest
                    break
                newest = following(page.get("first_id"), newest)
        else:
            query["created_at.gte"] = state.setdefault("from", write_time(self._oldest))
            place = None
            while True:
                page = await self._records.get(
                    "/activities", query | ({"after_id": place} if place else {})
                )
                found.add(rows(page, "data"), seen)
                newest = newest or page.get("first_id")  # of the first page
                if not page.get("has_more"):
                    break
                place = following(page.get("last_id"), place)
        state |= {"seen": list(seen)[-_MOST_SEEN:], "before": newest}
        state["done"] = write_time(self._now)
        # Together, so that nothing counts twice and nothing is forgotten.
        async with self._worker._database.company(self._tenant_id) as connection:
            await report(connection, self._tenant_id, state, found, self._now)
            await self._save_in(connection)


class _Unchecked:
    """What one run found about the hook. It keeps numbers and times, and no person."""

    def __init__(self) -> None:
        self.count, self.stopped, self.refusing = 0, 0, False
        self.first: datetime | None = None
        self.last: datetime | None = None

    def add(self, activities: list[dict[str, Any]], seen: dict[str, None]) -> None:
        """Count these. One that was counted before is left out."""
        for one in activities:
            name = _text(one.get("id"))
            if one.get("type") not in (_STOPPED, _UNCHECKED) or (name and name in seen):
                continue
            if name:
                seen[name] = None
            at = _moment(one.get("created_at")) or datetime.now(UTC)
            self.first, self.last = min(self.first or at, at), max(self.last or at, at)
            if one["type"] == _UNCHECKED:
                self.count += 1
            else:
                self.stopped += 1
                self.refusing = one.get("fail_mode") == "fail_closed"


async def report(
    connection: Any, tenant_id: str, state: dict[str, Any], found: _Unchecked, now: datetime
) -> None:
    """Keep one open incident for the vendor, and tell in its history how many requests there were.

    The incident belongs to the device that stands for everything at the vendor without a name.
    """
    opened = False
    if found.first and found.last:
        device_id = await connection.fetchval(
            f"SELECT device_id FROM ({_PERSON}) AS nobody",  # noqa: S608
            *(tenant_id, VENDOR, "", None, new_id("usr"), new_id("dev")),
        )
        await connection.execute(
            "SELECT pg_advisory_xact_lock(hashtextextended($1, 21))", f"{tenant_id}/{device_id}"
        )
        open_ones = await connection.fetch(sequences._OF_DEVICE, tenant_id, device_id, [])
        known = [sequences._loaded(row) for row in open_ones]
        opened = not known
        rule = next(one for one in sequences.read_rules() if one.id == _RULE)
        for at in (found.first, found.last):
            fact = sequences.Fact(min(at, now), 0, "", 0, "", "", device_id)
            sequences.add_to_device(known, rule, fact)
        await save(connection, tenant_id, known)
        if opened:
            state |= {"total": 0, "untold": 0}
        state["incident"] = known[-1].incident_id
        state["untold"] = state.get("untold", 0) + found.count
        state["total"] = state.get("total", 0) + found.count
    lines = []
    told = _moment(state.get("told"))
    if state.get("untold") and (opened or found.stopped or not told or now - told >= _TELL_EVERY):
        lines.append(
            f"Requests that went through without an answer of Pharos: {state['untold']} more, "
            f"{state['total']} in all"
        )
        state |= {"untold": 0, "told": write_time(now)}
    if found.stopped:
        way = "refuses all requests" if found.refusing else "lets all requests through"
        lines.append(f"The vendor stopped asking Pharos and {way} until Pharos answers again")
    for text in lines:
        # Somebody can have closed it, and the cleaner can have deleted it.
        if await connection.fetchval(
            "SELECT 1 FROM incidents WHERE tenant_id = $1 AND incident_id = $2",
            tenant_id,
            state["incident"],
        ):
            await add_history(connection, tenant_id, state["incident"], "grew", None, text)


class _Conversation:
    """Sends the messages of one conversation to pharos-decision, and the events into the queue."""

    def __init__(
        self, run: _Run, session: dict[str, Any], person: dict[str, Any], done: datetime | None
    ) -> None:
        self._run, self._session, self._person, self._done = run, session, person, done
        self._waiting: list[tuple[dict[str, Any], int]] = []
        self._size = 0
        self._places: Counter[int] = Counter()  # events of the same moment
        self.refused = 0

    async def add(self, message: dict[str, Any]) -> None:
        """Take one more message, in order."""
        size = len(_encode(message))
        if size > _MOST_BYTES:
            self.refused = 1
            return
        if self._waiting and (
            len(self._waiting) == _MOST_MESSAGES or self._size + size > _MOST_BYTES
        ):
            # A call and its answer belong together, so an open call goes into the next part.
            keep = 1 if len(self._waiting) > 1 and _calls(self._waiting[-1][0]) else 0
            if keep and self._waiting[-1][1] + size > _MOST_BYTES:
                keep = 0
            await self._send(len(self._waiting) - keep)
        self._waiting.append((message, size))
        self._size += size

    async def finish(self) -> None:
        """Send the rest."""
        await self._send(len(self._waiting))

    async def _send(self, count: int) -> None:
        now, self._waiting = self._waiting[:count], self._waiting[count:]
        self._size = sum(size for _, size in self._waiting)
        if not now:
            return
        for part in parts(await self._events([one for one, _ in now])):
            batch = Batch(self._run._tenant_id, part[0]["received_at"], part)
            await self._run._worker._queue.put(batch)

    async def _events(self, messages: list[dict[str, Any]]) -> list[dict[str, Any]]:
        asked = {
            "tenant_id": self._run._tenant_id,
            "session": self._session,
            "person": self._person,
            "messages": messages,
        }
        try:
            found = await self._run._worker._engine.read_history(_encode(asked))
        except RefusedError:
            if len(messages) == 1:
                self.refused = 1
                return []
            # One message is the reason, and the others must not be lost with it.
            half = len(messages) // 2
            return [
                *await self._events(messages[:half]),
                *await self._events(messages[half:]),
            ]
        received_at = write_time(datetime.now(UTC))
        return [self._event(one, received_at) for one in found]

    def _event(self, value: dict[str, Any], received_at: str) -> dict[str, Any]:
        """Give an event its number: the time at the vendor, and its place in this moment.

        So it is the same number each time, and the history keeps one row.
        """
        at = _moment(value.get("occurred_at"))
        if at is None:
            raise DecisionError("pharos-decision answered something else")
        moment = round(at.timestamp() * 1000)
        place = min(self._places[moment], 999)
        self._places[moment] += 1
        number = moment * 1000 + place
        try:
            event = from_value(
                Event, value | {"device_sequence": number, "received_at": received_at}
            )
        except ContractError:
            raise DecisionError("pharos-decision answered something else") from None
        owner = (self._run._tenant_id, self._person["user_id"], self._person["device_id"])
        actor = event.actor
        if (
            not event.imported
            or number < IMPORTED_FROM
            or (event.tenant_id, actor.user_id, actor.device_id) != owner
        ):
            raise DecisionError("pharos-decision answered something else")
        if self._done is None or at > self._done:
            self._run._new += 1
        return event.model_dump(exclude_unset=True)


def _message(found: dict[str, Any]) -> dict[str, Any] | None:
    """Return what pharos-decision needs of a message, or None when nothing was said."""
    provenance = found.get("provenance")
    kind = provenance.get("type") if isinstance(provenance, dict) else None
    if kind in ("content_unavailable", "synthetic_marker"):
        return None  # a note of the vendor in the place of a message
    if not isinstance(found.get("content"), list):
        return None
    one = {name: found.get(name) for name in ("id", "role", "created_at", "content")}
    files = [
        {"filename": _text(file.get("filename"))}
        for file in found.get("files") or ()
        if isinstance(file, dict) and file.get("filename")
    ]
    return one | ({"files": files} if files else {})


def _calls(message: dict[str, Any]) -> bool:
    return any(
        isinstance(one, dict) and one.get("type") == "tool_use" for one in message["content"]
    )


def _encode(value: Any) -> bytes:
    # Half a character would make the whole question unreadable.
    return json.dumps(value, ensure_ascii=False).encode("utf-8", "replace")


def _text(value: Any) -> str:
    """Return a text that PostgreSQL can keep."""
    if not isinstance(value, str):
        return ""
    return value.encode("utf-8", "ignore").decode().replace("\0", "")[:256]


def _moment(value: Any) -> datetime | None:
    try:
        moment = datetime.fromisoformat(value)
    except (TypeError, ValueError):
        return None
    return moment.astimezone(UTC) if moment.tzinfo else moment.replace(tzinfo=UTC)


async def _main() -> None:
    settings = read_settings().need(
        "database_url", "nats_password", "decision_token", "history_file"
    )
    sources = read_sources(Path(settings.history_file))
    stop = stop_signal()
    database = Database(settings.database_url)
    queue = Queue(settings.nats_url, settings.nats_user, settings.nats_password)
    engine = Engine(settings.decision_url, settings.decision_token)
    worker = Worker(
        database, queue, engine, sources, lambda key: Records(key, settings.history_url), stop
    )
    await database.open()
    try:
        await serve(sources, worker.once, stop, _log)
    finally:
        await worker.close()
        await engine.close()
        await queue.close()
        await database.close()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(name)s %(levelname)s %(message)s")
    logging.getLogger("httpx").setLevel(logging.WARNING)  # it would write down every request
    asyncio.run(_main())
