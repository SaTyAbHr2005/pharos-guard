"""Stop a session or an agent, and let it go on. The rules are in ../stops.py."""

import asyncio
import unicodedata
from typing import Annotated, Any, Literal

from fastapi import APIRouter, Path, Query, Request, Response
from pydantic import Field
from starlette.exceptions import HTTPException

from .. import stops
from ..accesslog import write_list
from ..contracts import Name, SessionId, UserId
from ..notes import clean_note
from .callers import Services
from .files import FromSecurity
from .incidents import Form, IncidentId, SecurityAtDashboard, problems, read_form, wrong_form
from .sessions import list_cursor, write_cursor

router = APIRouter()

StopId = Annotated[str, Path(pattern=r"^stp_[0-7][0-9A-HJKMNP-TV-Z]{25}$")]
Reason = Annotated[str, Field(min_length=stops.MIN_REASON, max_length=stops.MAX_REASON)]


class NewStop(Form):
    """What should not go on."""

    kind: stops.Kind
    session_id: SessionId | None = None
    user_id: UserId | None = None
    agent: Name | None = None
    reason: Reason
    incident_id: IncidentId | None = None


class Lifting(Form):
    """Why it may go on."""

    reason: Reason


async def _clean(reason: str) -> str:
    text = await asyncio.to_thread(clean_note, reason, stops.MAX_REASON)
    # Only what somebody can read counts. A mark such as a space without a width does not.
    shown = [one for one in text or "" if unicodedata.category(one)[0] != "C"]
    if text is None or len("".join(shown).strip()) < stops.MIN_REASON:
        raise wrong_form()
    return text


@router.get("/stops")
async def list_stops(
    person: FromSecurity,
    outside: Services,
    status: Literal["open", "lifted", "all"] = "open",
    cursor: Annotated[str | None, Query(max_length=200)] = None,
    limit: Annotated[int, Query(ge=1, le=200)] = 50,
) -> dict[str, Any]:
    """List the newest stops of the company."""
    last_at, _, last_id = list_cursor(cursor)
    async with outside.database.company(person.tenant_id) as connection:
        rows = await stops.listed(
            connection, person.tenant_id, status, (last_at, last_id), limit + 1
        )
        more = len(rows) > limit
        rows = rows[:limit]
        await write_list(connection, person, "list_stops", [row["user_id"] for row in rows])
    last = rows[-1] if more else None
    return {
        "stops": [stops.as_stop(row) for row in rows],
        # A cursor has three parts, and two are enough here.
        "next_cursor": write_cursor(last["made_at"].isoformat(), last["stop_id"], last["stop_id"])
        if last
        else None,
    }


@router.post("/stops", status_code=201)
async def make_stop(
    request: Request, response: Response, person: SecurityAtDashboard, outside: Services
) -> dict[str, Any]:
    """Stop a session or an agent. The same stop again gives the one that is there."""
    asked = await read_form(NewStop, request)
    if asked.kind == "session":
        fits = asked.session_id and asked.user_id and asked.agent is None
    else:
        # PostgreSQL cannot keep a zero.
        fits = asked.agent and "\0" not in asked.agent and asked.session_id is None
    if not fits:
        raise wrong_form()
    reason = await _clean(asked.reason)
    try:
        async with problems(), outside.database.company(person.tenant_id) as connection:
            row, is_new = await stops.make(
                connection,
                person,
                asked.kind,
                asked.session_id,
                asked.user_id,
                asked.agent,
                reason,
                asked.incident_id,
            )
    except stops.NothingToStopError:
        raise HTTPException(404, "There is no such session or person.") from None
    except stops.UnknownAgentError:
        raise HTTPException(422, "No agent of the company has this name.") from None
    except stops.OnlyWatchedError:
        raise HTTPException(
            422, "Pharos only reads the records of this agent afterwards. It cannot stop it."
        ) from None
    except stops.TooManyStopsError:
        raise HTTPException(409, "There are too many open stops. Lift some first.") from None
    if not is_new:
        response.status_code = 200
    return stops.as_stop(row)


@router.post("/stops/{stop_id}/lift")
async def lift_stop(
    stop_id: StopId, request: Request, person: SecurityAtDashboard, outside: Services
) -> dict[str, Any]:
    """Let it go on. Nobody does this for themself."""
    asked = await read_form(Lifting, request)
    reason = await _clean(asked.reason)
    try:
        async with problems(), outside.database.company(person.tenant_id) as connection:
            return stops.as_stop(await stops.lift(connection, person, stop_id, reason))
    except stops.StopNotThereError:
        raise HTTPException(404, "There is no such stop.") from None
