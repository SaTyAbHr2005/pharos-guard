"""What people see and ask about their own data, and the work of the privacy officer.
The rules are in ../privacy.py."""

import asyncio
import re
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from datetime import datetime
from functools import partial
from typing import Annotated, Any, Literal

from fastapi import APIRouter, Depends, Path, Query, Request
from pydantic import AfterValidator, Field
from starlette.exceptions import HTTPException

from .. import privacy, retention
from ..accesslog import ACTIONS
from ..contracts import UserId
from ..datamap import data_map
from ..history import HistoryError
from ..notes import MAX_NOTE, clean_note
from ..signin import Person
from .callers import ADMIN, PRIVACY, AtDashboard, Services, SignedIn, read_reason
from .export import Export, lines
from .incidents import Form, read_form, wrong_form
from .sessions import _read_cursor, _utc, list_cursor, write_cursor

router = APIRouter()

MIN_TEXT = 10  # characters of an answer, and of a note about somebody else
_HISTORY_TIME = 5.0  # seconds that the page waits for ClickHouse
_MAP_DAYS = 30

Cursor = Annotated[str | None, Query(max_length=200)]
Limit = Annotated[int, Query(ge=1, le=200)]
ErasureId = Annotated[str, Path(pattern=r"^ers_[0-7][0-9A-HJKMNP-TV-Z]{25}$")]


async def _privacy_at_dashboard(person: AtDashboard) -> Person:
    if PRIVACY not in person.roles:
        raise HTTPException(403, "Only the privacy officer can do this.")
    return person


PrivacyAtDashboard = Annotated[Person, Depends(_privacy_at_dashboard)]


def _known(action: str) -> str:
    if action not in ACTIONS:
        raise ValueError("there is no such action")
    return action


class OwnErasure(Form):
    """What a person sends about themself."""

    note: Annotated[str, Field(max_length=MAX_NOTE)] | None = None


class OtherErasure(Form):
    """What the privacy officer sends about somebody else."""

    user_id: UserId
    note: Annotated[str, Field(max_length=MAX_NOTE)]


class Deciding(Form):
    """What the privacy officer decides."""

    decision: Literal["approved", "refused"]
    answer: Annotated[str, Field(max_length=MAX_NOTE)]
    person_left: bool = False


@asynccontextmanager
async def _problems() -> AsyncIterator[None]:
    """Turn what went wrong into an answer."""
    try:
        yield
    except privacy.PersonNotThereError:
        raise HTTPException(404, "There is no such person.") from None
    except privacy.ErasureNotThereError:
        raise HTTPException(404, "There is no such request.") from None
    except privacy.ErasureOpenError:
        raise HTTPException(409, "There is an open request already.") from None
    except privacy.TooManyError:
        raise HTTPException(429, "That was too often. Try again later.") from None
    except privacy.SomebodyElseError:
        raise HTTPException(
            403, "Two people are needed. Somebody else has to decide this request."
        ) from None
    except privacy.ErasureDecidedError:
        raise HTTPException(409, "This request is not waiting any more.") from None
    except privacy.StillNeededError:
        raise HTTPException(
            409, "An incident or a stop about this person is open. Try again after it is closed."
        ) from None


async def _clean(text: str) -> str:
    """Return the text without passwords. Only what somebody can read counts."""
    cleaned = await asyncio.to_thread(clean_note, text)
    if cleaned is None or sum(one.isprintable() for one in cleaned) < MIN_TEXT:
        raise wrong_form()
    return cleaned


# Everybody, about themself


@router.get("/me/activity")
async def show_activity(person: SignedIn, outside: Services) -> dict[str, Any]:
    """Show what is recorded about the caller. It never says that there is an incident."""
    async with outside.database.company(person.tenant_id) as connection:
        found = await privacy.about(connection, person)
    who = (person.tenant_id, person.user_id)
    numbers, places = await asyncio.gather(
        _in_time(outside.history.person_numbers(*who)),
        _in_time(data_map(outside.history, *who, _MAP_DAYS)),
    )
    unknown = {"count": None, "oldest_at": None}
    counts = {"previews": unknown, "events": unknown, **(numbers or {}), **found.pop("counts")}
    days = found.pop("days")
    days["sessions"] = days["events"]
    names = ("previews", "events", "sessions", "reports", "approvals")
    return {
        **found,
        "kept": [{"kind": name, "days": days[name], **counts[name]} for name in names],
        "map": places,
    }


async def _in_time(question: Any) -> Any:
    """Return the answer of the history, or None when it does not come."""
    try:
        async with asyncio.timeout(_HISTORY_TIME):
            return await question
    except (HistoryError, TimeoutError):
        return None


@router.get("/me/looks")
async def list_looks(
    person: SignedIn, outside: Services, cursor: Cursor = None, limit: Limit = 50
) -> dict[str, Any]:
    """List who looked at the data of the caller, a week later and without a name."""
    after = _place(cursor)
    async with outside.database.company(person.tenant_id) as connection:
        found, place = await privacy.looks(
            connection, person.tenant_id, person.user_id, after, limit
        )
    return {
        "looks": found,
        "days": privacy.LOOK_DAYS,
        "next_cursor": _cursor(place, person),
    }


@router.post("/me/export")
async def export_own(person: AtDashboard, outside: Services) -> Export:
    """Send the caller what they may see about themself."""
    return await _export(outside, person, person.user_id, None)


@router.post("/me/erasure", status_code=201)
async def ask_for_erasure(
    request: Request, person: AtDashboard, outside: Services
) -> dict[str, Any]:
    """Keep that the caller wants the own data deleted. Somebody else decides."""
    asked = await read_form(OwnErasure, request)
    note = await asyncio.to_thread(clean_note, asked.note)
    async with _problems(), outside.database.company(person.tenant_id) as connection:
        return await privacy.ask_erasure(connection, person, person.user_id, note)


@router.delete("/me/erasure", status_code=204)
async def withdraw_erasure(person: AtDashboard, outside: Services) -> None:
    """Take the request back, while nobody has decided."""
    async with _problems(), outside.database.company(person.tenant_id) as connection:
        await privacy.withdraw_erasure(connection, person)


# The privacy officer


@router.get("/erasures")
async def list_erasures(
    person: PrivacyAtDashboard,
    outside: Services,
    status: Literal["waiting", "decided", "all"] = "waiting",
    cursor: Cursor = None,
    limit: Limit = 50,
) -> dict[str, Any]:
    """List the newest requests of the company."""
    last_at, _, last_id = list_cursor(cursor)
    async with outside.database.company(person.tenant_id) as connection:
        found, waiting, place = await privacy.list_erasures(
            connection, person, status, (last_at, last_id), limit
        )
    return {
        "erasures": found,
        "waiting": waiting,
        # A cursor has three parts, and two are enough here.
        "next_cursor": write_cursor(place[0].isoformat(), place[1], place[1]) if place else None,
    }


@router.post("/erasures", status_code=201)
async def ask_for_somebody(
    request: Request, person: PrivacyAtDashboard, outside: Services
) -> dict[str, Any]:
    """Keep a request for somebody who cannot sign in any more. Another person decides."""
    asked = await read_form(OtherErasure, request)
    note = await _clean(asked.note)
    async with _problems(), outside.database.company(person.tenant_id) as connection:
        return await privacy.ask_erasure(connection, person, asked.user_id, note)


@router.post("/erasures/{erasure_id}/decision")
async def decide_erasure(
    erasure_id: ErasureId, request: Request, person: PrivacyAtDashboard, outside: Services
) -> dict[str, Any]:
    """Approve or refuse. Not the one who asked, and not the one whom it is about."""
    asked = await read_form(Deciding, request)
    if asked.person_left and asked.decision != "approved":
        raise wrong_form()
    answer = await _clean(asked.answer)
    async with _problems(), outside.database.company(person.tenant_id) as connection:
        return await privacy.decide_erasure(
            connection, person, erasure_id, asked.decision, answer, asked.person_left
        )


@router.get("/people")
async def find_people(
    person: PrivacyAtDashboard,
    outside: Services,
    q: Annotated[str, Query(min_length=2, max_length=100, pattern=r"^[^\x00]*$")],
) -> dict[str, Any]:
    """Find people by a part of their name or email."""
    text = q.strip()
    if len(text) < 2:
        raise wrong_form()
    async with outside.database.company(person.tenant_id) as connection:
        return {"people": await privacy.find_people(connection, person, text)}


@router.post("/people/{user_id}/export")
async def export_person(
    user_id: UserId, request: Request, person: PrivacyAtDashboard, outside: Services
) -> Export:
    """Send everything about somebody else, with a reason."""
    # This file has the incidents and who looked. So nobody gets the one about themself.
    if user_id == person.user_id:
        raise HTTPException(403, "Somebody else has to export your data, or use My activity.")
    return await _export(outside, person, user_id, read_reason(request))


@router.get("/access-log")
async def show_access_log(
    person: PrivacyAtDashboard,
    outside: Services,
    by: UserId | None = None,
    about: UserId | None = None,
    action: Annotated[str | None, Query(max_length=40), AfterValidator(_known)] = None,
    after: Annotated[datetime | None, Query(alias="from")] = None,
    before: Annotated[datetime | None, Query(alias="to")] = None,
    cursor: Cursor = None,
    limit: Limit = 50,
) -> dict[str, Any]:
    """List who looked at what. Nothing is counted for anybody."""
    if about == person.user_id:
        raise HTTPException(403, "My activity shows who looked at your own data.")
    last = _place(cursor) or (None, None)
    async with outside.database.company(person.tenant_id) as connection:
        found, place = await privacy.access_log(
            connection, person, by, about, action, _utc(after), _utc(before), last, limit
        )
    return {"lines": found, "next_cursor": _cursor(place, person)}


@router.get("/retention")
async def show_retention(person: SignedIn, outside: Services) -> dict[str, Any]:
    """Say what is kept for how long. An operator sets it."""
    if not {PRIVACY, ADMIN} & person.roles:
        raise HTTPException(403, "Only the privacy officer and administrators can see this.")
    async with outside.database.company(person.tenant_id) as connection:
        return {"kept": await retention.listed(connection, person.tenant_id)}


async def _export(outside: Any, person: Person, user_id: str, reason: str | None) -> Export:
    """Check everything that can be refused, then begin. After that there is no other status."""
    async with outside.database.company(person.tenant_id) as connection:
        if not await privacy.is_there(connection, person.tenant_id, user_id):
            raise HTTPException(404, "There is no such person.")
    turn = await outside.database.take_turn(f"export/{person.tenant_id}/{person.user_id}")
    if turn is None:
        raise HTTPException(429, "Another export is still running. Try again later.")
    done = partial(outside.database.end_turn, turn)
    try:
        async with _problems(), outside.database.company(person.tenant_id) as connection:
            await privacy.begin_export(connection, person, user_id, reason)
    except BaseException:
        await done()
        raise
    full = user_id != person.user_id
    return Export(lines(outside, person.tenant_id, user_id, full), done)


def _cursor(place: tuple[datetime, int] | None, person: Person) -> str | None:
    return write_cursor(place[0].isoformat(), place[1], person.user_id) if place else None


def _place(cursor: str | None) -> tuple[datetime, int] | None:
    """Read a cursor with a time and a number."""
    if cursor is None:
        return None
    moment, number, _ = _read_cursor(cursor)
    try:
        at = datetime.fromisoformat(moment)
        if at.tzinfo is None or not re.fullmatch("[0-9]{1,18}", number):
            raise ValueError
    except ValueError:
        raise HTTPException(422, "The cursor is not valid.") from None
    return at, int(number)
