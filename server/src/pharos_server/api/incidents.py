"""Look at incidents and work on them. The rules are in ../incidents.py."""

import asyncio
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from datetime import datetime
from functools import cache
from typing import Annotated, Any, Literal

from fastapi import APIRouter, Depends, Path, Query, Request
from pydantic import BaseModel, ConfigDict, Field
from starlette.exceptions import HTTPException

from .. import evidence, incidents, stops
from ..accesslog import write_down, write_list
from ..contracts import ContractError, UserId, from_value, parse
from ..notes import clean_note
from ..signin import Person
from ..story import incident_step
from ..workers.sequences import read_rules
from .callers import SECURITY, AtDashboard, Services, read_body, write_time
from .files import FromSecurity
from .sessions import _read_cursor, write_cursor

router = APIRouter()

_MAX_BODY = 16 << 10  # bytes

IncidentId = Annotated[str, Field(pattern=r"^inc_[0-7][0-9A-HJKMNP-TV-Z]{25}$")]


async def _security_at_dashboard(person: AtDashboard) -> Person:
    if SECURITY not in person.roles:
        raise HTTPException(403, "Only the security group can do this.")
    return person


# Everything that changes an incident or a stop needs this (D-064).
SecurityAtDashboard = Annotated[Person, Depends(_security_at_dashboard)]


class Form(BaseModel):
    """What the dashboard sends. It is no message of its own, so it has no schema file."""

    model_config = ConfigDict(strict=True, frozen=True, extra="ignore")


class Changes(Form):
    """What is not there stays as it is."""

    status: incidents.Status | None = None
    result: incidents.Result | None = None
    owner_id: UserId | None = None
    # What the person saw. When something was added since then, nothing is changed.
    updated_at: Annotated[str, Field(max_length=40)] | None = None


class Note(Form):
    """What somebody writes."""

    text: Annotated[str, Field(max_length=incidents.MAX_TEXT)]


async def read_form(kind: Any, request: Request, limit: int = _MAX_BODY) -> Any:
    """Read the body, and never repeat a part of it."""
    body = await read_body(request, limit)
    try:
        return from_value(kind, parse("request", body))
    except ContractError:
        raise wrong_form() from None


def wrong_form() -> HTTPException:
    return HTTPException(422, "The request does not have the right form.")


@asynccontextmanager
async def problems() -> AsyncIterator[None]:
    """Turn what went wrong into an answer."""
    try:
        yield
    except incidents.IncidentNotThereError:
        raise HTTPException(404, "There is no such incident.") from None
    except incidents.AboutYourselfError:
        raise HTTPException(
            403, "This is about you, or about the new owner. Somebody else has to do it."
        ) from None
    except incidents.GrownError:
        raise HTTPException(409, "Something was added. Look at the incident again.") from None
    except incidents.NotAnOwnerError:
        raise HTTPException(422, "Only a person of the security group can be the owner.") from None


@router.get("/incidents")
async def list_incidents(
    person: FromSecurity,
    outside: Services,
    status: Literal["open", "closed", "all"] = "open",
    mine: bool = False,
    cursor: Annotated[str | None, Query(max_length=200)] = None,
    limit: Annotated[int, Query(ge=0, le=200)] = 50,
) -> dict[str, Any]:
    """List the incidents of the company, or only count the open ones."""
    after = _place(cursor)
    async with outside.database.company(person.tenant_id) as connection:
        count = await incidents.count_open(connection, person.tenant_id)
        if not limit:
            return {"open": count}
        rows = await incidents.listed(connection, person, status, mine, after, limit + 1)
        more = len(rows) > limit
        rows = rows[:limit]
        await write_list(connection, person, "list_incidents", [row["about_id"] for row in rows])
    last = rows[-1] if more else None
    return {
        "incidents": [_incident(row) for row in rows],
        "open": count,
        "next_cursor": write_cursor(
            last["rank"], last["created_at"].isoformat(), last["incident_id"]
        )
        if last
        else None,
    }


@router.get("/incidents/{incident_id}")
async def show_incident(
    incident_id: Annotated[IncidentId, Path()], person: FromSecurity, outside: Services
) -> dict[str, Any]:
    """Show one incident. Also to the person whom it is about, when they have the role."""
    async with problems(), outside.database.company(person.tenant_id) as connection:
        row = await incidents.find(connection, person.tenant_id, incident_id)
        history = await incidents.history_of(connection, person.tenant_id, incident_id)
        kept = await evidence.listed(connection, person.tenant_id, incident_id)
        stopped = await stops.of_incident(connection, person.tenant_id, row)
        await write_down(
            connection,
            person,
            "open_incident",
            owner_id=row["about_id"],
            # Somebody can stop another person because of this incident.
            people=[one["user"]["id"] for one in stopped if one["user"]],
            incident_id=incident_id,
        )
    found = await outside.history.steps(
        person.tenant_id, row["about_id"], row["session_ids"], row["event_ids"]
    )
    return {
        **_incident(row),
        "rules": [_rule(one) for one in row["rules"]],
        "steps": [incident_step(one) for one in found],
        "history": history,
        "evidence": kept,
        "stops": stopped,
    }


@router.patch("/incidents/{incident_id}")
async def change_incident(
    incident_id: Annotated[IncidentId, Path()],
    request: Request,
    person: SecurityAtDashboard,
    outside: Services,
) -> dict[str, Any]:
    """Change the status, the result or the owner."""
    asked = await read_form(Changes, request)
    owner = (asked.owner_id,) if "owner_id" in asked.model_fields_set else None
    if (asked.status == "closed") != (asked.result is not None) or not (asked.status or owner):
        raise wrong_form()
    async with problems(), outside.database.company(person.tenant_id) as connection:
        row = await incidents.change(
            connection, person, incident_id, asked.status, asked.result, owner, asked.updated_at
        )
    return _incident(row)


@router.post("/incidents/{incident_id}/notes", status_code=201)
async def add_note(
    incident_id: Annotated[IncidentId, Path()],
    request: Request,
    person: SecurityAtDashboard,
    outside: Services,
) -> dict[str, Any]:
    """Add a note, and return the whole history."""
    asked = await read_form(Note, request)
    text = await asyncio.to_thread(clean_note, asked.text, incidents.MAX_TEXT)
    if text is None:
        raise wrong_form()
    async with problems(), outside.database.company(person.tenant_id) as connection:
        await incidents.add_note(connection, person, incident_id, text)
        history = await incidents.history_of(connection, person.tenant_id, incident_id)
    return {"history": history}


@cache
def _rules() -> dict[str, dict[str, Any]]:
    names = ("title", "why", "severity")
    return {rule.id: {name: getattr(rule, name) for name in names} for rule in read_rules()}


def _rule(name: str) -> dict[str, Any]:
    """Return the words of a rule. They can be newer than the incident."""
    rule_id, _, version = name.partition("@")
    unknown = {"title": rule_id, "why": None, "severity": None}
    return {"id": rule_id, "version": int(version), **_rules().get(rule_id, unknown)}


def _incident(row: Any) -> dict[str, Any]:
    worst = max(
        map(_rule, row["rules"]),
        key=lambda one: incidents.SEVERITIES.index(one["severity"] or "low"),
    )
    owner = row["owner_id"]
    return {
        "incident_id": row["incident_id"],
        "title": worst["title"],
        "severity": row["severity"],
        "status": row["status"],
        "result": row["result"],
        "person": {"id": row["about_id"], "name": row["about_name"]} if row["about_id"] else None,
        "owner": {"id": owner, "name": row["owner_name"]} if owner else None,
        "rules": row["rules"],
        "sessions": len(row["session_ids"]),
        "events": len(row["event_ids"]),
        "first_at": write_time(row["first_at"]),
        "last_at": write_time(row["last_at"]),
        "created_at": write_time(row["created_at"]),
        "updated_at": write_time(row["updated_at"]),
    }


def _place(cursor: str | None) -> tuple[int, datetime, str] | None:
    if cursor is None:
        return None
    rank, moment, incident_id = _read_cursor(cursor)
    try:
        at = datetime.fromisoformat(moment)
        if rank not in ("0", "1", "2", "3", "4") or at.tzinfo is None:
            raise ValueError
    except ValueError:
        raise HTTPException(422, "The cursor is not valid.") from None
    return int(rank), at, incident_id
