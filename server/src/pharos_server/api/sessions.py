"""The session list and the session story."""

import base64
import json
from datetime import UTC, datetime
from typing import Annotated, Any

from fastapi import APIRouter, Query, Request
from starlette.exceptions import HTTPException

from ..contracts import SessionId, UserId
from ..signin import Person
from ..story import build
from .callers import Services, SignedIn

router = APIRouter()

SECURITY = "pharos-security"
_MAX_EVENTS = 5000
_COLUMNS = """session.session_id, session.parent_session_id, session.user_id, person.name,
    session.device_id, session.agent, session.started_at, session.last_event_at, session.ended_at,
    session.stopped, session.labels"""
_FROM = "FROM sessions AS session JOIN users AS person USING (tenant_id, user_id)"

_EVENTS = """
SELECT body, preview FROM pharos.events FINAL
WHERE tenant_id = {tenant_id:String} AND session_id = {session_id:String}
AND device_id = {device_id:String}
ORDER BY device_sequence LIMIT {most:UInt32}"""
_NUMBERS = """
SELECT count() AS found FROM (
    SELECT DISTINCT device_sequence FROM pharos.events
    WHERE tenant_id = {tenant_id:String} AND device_id = {device_id:String}
    AND device_sequence BETWEEN {first:UInt64} AND {last:UInt64}
)"""


@router.get("/sessions")
async def list_sessions(
    person: SignedIn,
    outside: Services,
    user_id: UserId | None = None,
    agent: Annotated[str | None, Query(max_length=256)] = None,
    after: Annotated[datetime | None, Query(alias="from")] = None,
    before: Annotated[datetime | None, Query(alias="to")] = None,
    stopped: bool | None = None,
    cursor: Annotated[str | None, Query(max_length=200)] = None,
    limit: Annotated[int, Query(ge=1, le=200)] = 50,
) -> dict[str, Any]:
    """List the newest sessions. Without the role, only one's own."""
    everybody = SECURITY in person.roles
    if not everybody:
        if user_id not in (None, person.user_id):
            raise HTTPException(403, "You can only see your own sessions.")
        user_id = person.user_id
    last_at, last_id = _read_cursor(cursor)
    async with outside.database.company(person.tenant_id) as connection:
        if everybody:
            await _write_down(connection, person, "list_sessions")
        rows = await connection.fetch(
            f"""SELECT {_COLUMNS} {_FROM}
                WHERE session.tenant_id = $1
                AND ($2::text IS NULL OR session.user_id = $2)
                AND ($3::text IS NULL OR session.agent = $3)
                AND ($4::timestamptz IS NULL OR session.last_event_at >= $4)
                AND ($5::timestamptz IS NULL OR session.last_event_at < $5)
                AND ($6::boolean IS NULL OR session.stopped = $6)
                AND ($7::timestamptz IS NULL
                    OR (session.last_event_at, session.session_id) < ($7, $8))
                ORDER BY session.last_event_at DESC, session.session_id DESC LIMIT $9""",  # noqa: S608
            person.tenant_id,
            user_id,
            agent,
            _utc(after),
            _utc(before),
            stopped,
            last_at,
            last_id,
            limit + 1,
        )
    more = len(rows) > limit
    rows = rows[:limit]
    return {
        "sessions": [_session(row) for row in rows],
        "next_cursor": _write_cursor(rows[-1]) if more else None,
    }


@router.get("/sessions/{session_id}")
async def show_session(
    session_id: SessionId, request: Request, person: SignedIn, outside: Services
) -> dict[str, Any]:
    """Return the story of one session."""
    async with outside.database.company(person.tenant_id) as connection:
        row = await connection.fetchrow(
            f"SELECT {_COLUMNS} {_FROM} WHERE session.tenant_id = $1 AND session.session_id = $2",  # noqa: S608
            person.tenant_id,
            session_id,
        )
        own = row is not None and row["user_id"] == person.user_id
        if row is None or not own and SECURITY not in person.roles:
            raise HTTPException(404, "There is no such session.")
        if not own:
            await _write_down(connection, person, "open_session", session_id, _reason(request))
    found = await outside.history.find(
        person.tenant_id,
        _EVENTS,
        session_id=session_id,
        device_id=row["device_id"],
        most=_MAX_EVENTS + 1,
    )
    events = [_event(one) for one in found[:_MAX_EVENTS]]
    return {
        "session": _session(row),
        "steps": build(events),
        "events_missing": await _missing(outside, person, row["device_id"], events),
        "truncated": len(found) > _MAX_EVENTS,
    }


async def _missing(
    outside: Any, person: Person, device_id: str, events: list[dict[str, Any]]
) -> int:
    if not events:
        return 0
    first, last = events[0]["device_sequence"], events[-1]["device_sequence"]
    rows = await outside.history.find(
        person.tenant_id, _NUMBERS, device_id=device_id, first=first, last=last
    )
    return last - first + 1 - int(rows[0]["found"])


def _event(row: dict[str, Any]) -> dict[str, Any]:
    event = json.loads(row["body"])
    if event["content"] is not None:
        event["content"]["preview"] = row["preview"] or None  # it is gone after 30 days
    return event


def _reason(request: Request) -> str:
    reason = request.headers.get("pharos-reason", "").strip()
    if not 10 <= len(reason) <= 300:
        raise HTTPException(403, "Say why, in the header Pharos-Reason with 10 to 300 characters.")
    return reason


async def _write_down(
    connection: Any,
    person: Person,
    action: str,
    session_id: str | None = None,
    reason: str | None = None,
) -> None:
    await connection.execute(
        """INSERT INTO access_log (tenant_id, user_id, action, session_id, reason)
           VALUES ($1, $2, $3, $4, $5)""",
        person.tenant_id,
        person.user_id,
        action,
        session_id,
        reason,
    )


def _session(row: Any) -> dict[str, Any]:
    ended = row["ended_at"]
    return {
        "id": row["session_id"],
        "parent_session_id": row["parent_session_id"],
        "user": {"id": row["user_id"], "name": row["name"]},
        "device_id": row["device_id"],
        "agent": row["agent"],
        "started_at": _time(row["started_at"]),
        "last_event_at": _time(row["last_event_at"]),
        # A session can go on after it ended.
        "ended_at": _time(ended) if ended and ended >= row["last_event_at"] else None,
        "stopped": row["stopped"],
        "labels": row["labels"],
    }


def _time(moment: datetime) -> str:
    return moment.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"


def _utc(moment: datetime | None) -> datetime | None:
    return moment.replace(tzinfo=UTC) if moment and moment.tzinfo is None else moment


def _write_cursor(row: Any) -> str:
    text = f"{row['last_event_at'].isoformat()} {row['session_id']}"
    return base64.urlsafe_b64encode(text.encode()).decode()


def _read_cursor(cursor: str | None) -> tuple[datetime | None, str | None]:
    if cursor is None:
        return None, None
    try:
        moment, session_id = base64.urlsafe_b64decode(cursor).decode("ascii").split(" ")
        return _utc(datetime.fromisoformat(moment)), session_id
    except ValueError:
        raise HTTPException(422, "The cursor is not valid.") from None
