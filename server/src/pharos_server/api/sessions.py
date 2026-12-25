"""The session list and the session story."""

import base64
import re
from datetime import UTC, datetime
from typing import Annotated, Any
from urllib.parse import unquote

from fastapi import APIRouter, Query, Request
from starlette.exceptions import HTTPException

from ..contracts import SessionId, UserId
from ..history import MOST_EVENTS, Place
from ..ids import is_valid_id
from ..signin import Person
from ..story import build
from .callers import SECURITY, Services, SignedIn, write_time

router = APIRouter()

_COLUMNS = """session.session_id, session.parent_session_id, session.user_id, person.name,
    session.device_ids, session.agent, session.started_at, session.last_event_at, session.ended_at,
    session.stopped, session.labels"""
_FROM = "FROM sessions AS session JOIN users AS person USING (tenant_id, user_id)"
REPORT_KEPT = "at > now() - interval '180 days'"  # an older one is deleted


@router.get("/sessions")
async def list_sessions(
    person: SignedIn,
    outside: Services,
    session_id: SessionId | None = None,
    user_id: UserId | None = None,
    agent: Annotated[str | None, Query(max_length=256, pattern=r"^[^\x00]*$")] = None,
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
    last_at, last_id, last_user = list_cursor(cursor)
    async with outside.database.company(person.tenant_id) as connection:
        if everybody:
            await write_down(connection, person, "list_sessions")
        rows = await connection.fetch(
            f"""SELECT {_COLUMNS} {_FROM}
                WHERE session.tenant_id = $1
                AND ($2::text IS NULL OR session.user_id = $2)
                AND ($11::text IS NULL OR session.session_id = $11)
                AND ($3::text IS NULL OR session.agent = $3)
                AND ($4::timestamptz IS NULL OR session.last_event_at >= $4)
                AND ($5::timestamptz IS NULL OR session.last_event_at < $5)
                AND ($6::boolean IS NULL OR session.stopped = $6)
                AND ($7::timestamptz IS NULL
                    OR (session.last_event_at, session.session_id, session.user_id) < ($7, $8, $9))
                ORDER BY session.last_event_at DESC, session.session_id DESC, session.user_id DESC
                LIMIT $10""",  # noqa: S608
            person.tenant_id,
            user_id,
            agent,
            _utc(after),
            _utc(before),
            stopped,
            last_at,
            last_id,
            last_user,
            limit + 1,
            session_id,
        )
    more = len(rows) > limit
    rows = rows[:limit]
    return {
        "sessions": [_session(row) for row in rows],
        "next_cursor": write_cursor(*_place(rows[-1])) if more else None,
    }


@router.get("/sessions/{session_id}")
async def show_session(
    session_id: SessionId,
    request: Request,
    person: SignedIn,
    outside: Services,
    user_id: UserId | None = None,
    cursor: Annotated[str | None, Query(max_length=200)] = None,
    limit: Annotated[int, Query(ge=1, le=MOST_EVENTS)] = MOST_EVENTS,
) -> dict[str, Any]:
    """Return the story of one session."""
    after = _story_cursor(cursor)
    async with outside.database.company(person.tenant_id) as connection:
        rows = await connection.fetch(
            f"""SELECT {_COLUMNS} {_FROM} WHERE session.tenant_id = $1 AND session.session_id = $2
                AND ($3::text IS NULL OR session.user_id = $3)""",  # noqa: S608
            person.tenant_id,
            session_id,
            user_id,
        )
        own = [row for row in rows if row["user_id"] == person.user_id]
        if not own and (not rows or SECURITY not in person.roles):
            raise HTTPException(404, "There is no such session.")
        if not own:
            if len(rows) > 1:
                raise HTTPException(409, "Several people have this session. Name one: user_id.")
            opened = (session_id, rows[0]["user_id"], _reason(request))
            await write_down(connection, person, "open_session", *opened)
    row = (own or rows)[0]
    found = await outside.history.session(
        person.tenant_id, session_id, row["user_id"], after, limit
    )
    steps = build(found.events)
    async with outside.database.company(person.tenant_id) as connection:
        words = await connection.fetch(
            """SELECT policy_id, title, what, why, next FROM policy_words
               WHERE tenant_id = $1 AND policy_id = ANY($2)""",
            person.tenant_id,
            sorted({one for step in steps for one in step["policy_ids"]}),
        )
        reports = (
            await _own_reports(connection, person.tenant_id, person.user_id, session_id)
            if own
            else {}
        )
    return {
        "session": _session(row),
        "steps": steps,
        "policies": {
            one["policy_id"]: {name: one[name] for name in ("title", "what", "why", "next")}
            for one in words
        },
        "reports": reports,
        "events_missing": found.missing,
        "truncated": found.next is not None,
        "next_cursor": write_cursor(*found.next) if found.next else None,
    }


async def _own_reports(
    connection: Any, tenant_id: str, user_id: str, session_id: str
) -> dict[str, Any]:
    """Return what a person reported in one of their own sessions, by the ID of the action."""
    rows = await connection.fetch(
        f"""SELECT action_id, report_id, result, at FROM reports
            WHERE tenant_id = $1 AND user_id = $2 AND session_id = $3 AND {REPORT_KEPT}""",  # noqa: S608
        tenant_id,
        user_id,
        session_id,
    )
    return {row["action_id"]: short_report(row) for row in rows}


def short_report(row: Any) -> dict[str, Any]:
    """Return what the person who made a report sees of it."""
    return {
        "report_id": row["report_id"],
        "status": "closed" if row["result"] else "open",
        "result": row["result"],
        "at": write_time(row["at"]),
    }


def _reason(request: Request) -> str:
    try:
        reason = unquote(request.headers.get("pharos-reason", ""), errors="strict").strip()
    except UnicodeDecodeError:
        reason = ""
    if not 10 <= len(reason) <= 300 or not reason.isprintable():
        raise HTTPException(403, "Say why, in the header Pharos-Reason with 10 to 300 characters.")
    return reason


async def write_down(
    connection: Any,
    person: Person,
    action: str,
    session_id: str | None = None,
    owner_id: str | None = None,
    reason: str | None = None,
) -> None:
    await connection.execute(
        """INSERT INTO access_log (tenant_id, user_id, action, session_id, owner_id, reason)
           VALUES ($1, $2, $3, $4, $5, $6)""",
        person.tenant_id,
        person.user_id,
        action,
        session_id,
        owner_id,
        reason,
    )


def _session(row: Any) -> dict[str, Any]:
    ended = row["ended_at"]
    return {
        "id": row["session_id"],
        "parent_session_id": row["parent_session_id"],
        "user": {"id": row["user_id"], "name": row["name"]},
        "device_ids": row["device_ids"],
        "agent": row["agent"],
        "started_at": write_time(row["started_at"]),
        "last_event_at": write_time(row["last_event_at"]),
        # A session can go on after it ended.
        "ended_at": write_time(ended) if ended and ended >= row["last_event_at"] else None,
        "stopped": row["stopped"],
        "labels": row["labels"],
    }


def _utc(moment: datetime | None) -> datetime | None:
    return moment.replace(tzinfo=UTC) if moment and moment.tzinfo is None else moment


def _place(row: Any) -> tuple[str, str, str]:
    return row["last_event_at"].isoformat(), row["session_id"], row["user_id"]


def write_cursor(*parts: Any) -> str:
    return base64.urlsafe_b64encode(" ".join(map(str, parts)).encode()).decode()


def _read_cursor(cursor: str) -> list[str]:
    try:
        parts = base64.urlsafe_b64decode(cursor).decode("ascii").split(" ")
        if len(parts) != 3 or not is_valid_id(parts[2]):
            raise ValueError
        return parts
    except ValueError:
        raise HTTPException(422, "The cursor is not valid.") from None


def list_cursor(cursor: str | None) -> tuple[datetime | None, str | None, str | None]:
    if cursor is None:
        return None, None, None
    moment, session_id, user_id = _read_cursor(cursor)
    try:
        if not is_valid_id(session_id):
            raise ValueError
        return _utc(datetime.fromisoformat(moment)), session_id, user_id
    except ValueError:
        raise HTTPException(422, "The cursor is not valid.") from None


def _story_cursor(cursor: str | None) -> Place | None:
    if cursor is None:
        return None
    device_id, number, event_id = _read_cursor(cursor)
    if not is_valid_id(device_id) or not re.fullmatch("[0-9]{1,16}", number):
        raise HTTPException(422, "The cursor is not valid.")
    return Place(device_id, int(number), event_id)
