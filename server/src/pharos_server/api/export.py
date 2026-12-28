"""Everything about one person as lines of JSON, one part after the other. See docs/contracts.md
section 14, "Export".
"""

import asyncio
import json
import logging
from collections.abc import AsyncIterator, Awaitable, Callable, Iterable
from datetime import UTC, datetime
from typing import Any

import asyncpg
from fastapi.responses import StreamingResponse

from .. import approvals, incidents, privacy
from ..history import HistoryError
from ..signin import Person
from ..story import exported
from .callers import write_time
from .incidents import _incident
from .reports import _REPORT, _report
from .sessions import _COLUMNS, _FROM, REPORT_KEPT, _session

_log = logging.getLogger("pharos.api")
_PART = 200  # rows of PostgreSQL at a time
_LONGEST = 600.0  # seconds. Somebody who reads very slowly must not keep the turn forever

_SESSIONS = f"""SELECT {_COLUMNS} {_FROM} WHERE session.tenant_id = $1 AND session.user_id = $2
    AND session.session_id > $3 ORDER BY session.session_id LIMIT $4"""  # noqa: S608
_REPORTS = f"""SELECT {_REPORT} FROM reports AS report JOIN users AS person USING (tenant_id, user_id)
    WHERE report.tenant_id = $1 AND report.user_id = $2 AND report.{REPORT_KEPT}
    AND report.report_id > $3 ORDER BY report.report_id LIMIT $4"""  # noqa: S608, E501
_INCIDENTS = f"""{incidents._SELECT} AND person.user_id = $2
    AND incident.incident_id > $3 ORDER BY incident.incident_id LIMIT $4"""

# The own export says this always, also when there is no incident.
_OWN_TEXT = (
    "This file has what you can see about yourself in Pharos: your sessions, requests, decisions "
    "and reports, and that somebody looked at your data. Requests of others are not in it. The "
    "security team can keep incidents. They are not in this file. Ask the privacy officer of "
    "your company about them. Looks at your data appear after 7 days, and later when there is a "
    "reason for that."
)
_FULL_TEXT = (
    "This file has what Pharos keeps about this person, for the privacy officer. Incidents are "
    "without their notes and evidence, and a line about yourself is left out. Check it "
    "before you give it to somebody."
)


class Export(StreamingResponse):
    """Sends the lines, and gives the turn back however it ends."""

    def __init__(self, lines: AsyncIterator[bytes], done: Callable[[], Awaitable[None]]) -> None:
        super().__init__(lines, media_type="application/x-ndjson")
        self._done = done

    async def __call__(self, scope: Any, receive: Any, send: Any) -> None:
        """Send everything. When the reader goes away, this ends as well."""
        try:
            async with asyncio.timeout(_LONGEST):
                await super().__call__(scope, receive, send)
        except TimeoutError:
            # Without the last line, everybody sees that the file is not complete.
            _log.warning("an export took too long")
        finally:
            try:
                await self.body_iterator.aclose()
            finally:
                await self._done()


async def lines(outside: Any, asker: Person, user_id: str) -> AsyncIterator[bytes]:
    """Return the file about a person in parts. The privacy officer gets more about somebody else.

    The last line comes only when everything before it was there.
    """
    try:
        async for part in _parts(outside, asker, user_id):
            if part:
                yield "".join(map(_line, part)).encode()
        yield b'{"type": "end", "complete": true}\n'
    except (HistoryError, asyncpg.PostgresError, asyncpg.InterfaceError, OSError) as problem:
        # The answer has begun, so its status cannot change any more.
        _log.error("an export broke off: %s", type(problem).__name__)


def _line(one: dict[str, Any]) -> str:
    """Write one record. Many programs also end a line at these three signs, and JSON can write
    them in another way."""
    text = json.dumps(one, ensure_ascii=False)
    for sign in ("\u2028", "\u2029", "\x85"):
        text = text.replace(sign, f"\\u{ord(sign):04x}")
    return text + "\n"


async def _parts(outside: Any, asker: Person, user_id: str) -> AsyncIterator[list[dict[str, Any]]]:
    tenant_id, full = asker.tenant_id, user_id != asker.user_id
    database = outside.database
    subject = Person(tenant_id, user_id, (), frozenset())
    yield [
        {
            "type": "about",
            "made_at": write_time(datetime.now(UTC)),
            "text": _FULL_TEXT if full else _OWN_TEXT,
        }
    ]
    async with database.company(tenant_id) as connection:
        found = await privacy.about(connection, subject)
        slack = await connection.fetchrow(
            "SELECT name, connected_at FROM chat_accounts WHERE tenant_id = $1 AND user_id = $2",
            tenant_id,
            user_id,
        )
        vendors = await privacy.vendor_accounts(connection, tenant_id, user_id)
        work = await privacy.own_work(connection, tenant_id, user_id, full)
    account = slack and {"name": slack["name"], "connected_at": write_time(slack["connected_at"])}
    person = {
        **found["person"],
        "company": found["company"],
        "slack": account,
        "vendor_accounts": vendors,
    }
    yield _typed("person", [person])
    yield _typed("device", found["devices"])
    yield work

    async for rows in _pages(database, tenant_id, _SESSIONS, user_id, "session_id"):
        yield _typed("session", map(_session, rows))
    place, more = None, True
    while more:
        events, place = await outside.history.person_events(tenant_id, user_id, place)
        yield _typed("event", map(exported, events))
        more = place is not None
    after: Any = (None, None)
    while after:
        async with database.company(tenant_id) as connection:
            asked, _, after = await approvals.listed(connection, subject, "mine", after, _PART)
        yield _typed("approval", ({**one, "may_decide": False} for one in asked))
    async for rows in _pages(database, tenant_id, _REPORTS, user_id, "report_id"):
        yield _typed("report", map(_report, rows))
    if not full:
        after, more = None, True
        while more:
            async with database.company(tenant_id) as connection:
                seen, after = await privacy.looks(connection, tenant_id, user_id, after, _PART)
            yield _typed("look", seen)
            more = after is not None
        return
    after, more = (None, None), True
    while more:
        async with database.company(tenant_id) as connection:
            found_lines = await privacy.lines_about(
                connection, tenant_id, user_id, asker.user_id, after, _PART
            )
        yield _typed("look", (line for _, line in found_lines))
        more = len(found_lines) == _PART
        if more:
            after = (found_lines[-1][0]["at"], found_lines[-1][0]["access_id"])
    async for rows in _pages(database, tenant_id, _INCIDENTS, user_id, "incident_id"):
        yield _typed("incident", map(_incident, rows))


async def _pages(
    database: Any, tenant_id: str, query: str, user_id: str, key: str
) -> AsyncIterator[list[Any]]:
    """Return rows by their ID, which never changes. Each part is a short transaction."""
    last = ""
    while True:
        async with database.company(tenant_id) as connection:
            rows = await connection.fetch(query, tenant_id, user_id, last, _PART)
        yield rows
        if len(rows) < _PART:
            return
        last = rows[-1][key]


def _typed(kind: str, found: Iterable[dict[str, Any]]) -> list[dict[str, Any]]:
    return [{"type": kind, **one} for one in found]
