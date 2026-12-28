"""Ask for an approval, look at requests, and decide. The rules are in ../approvals.py."""

import asyncio
import json
from collections.abc import Iterator
from contextlib import contextmanager
from typing import Annotated, Any, Literal

from fastapi import APIRouter, Path, Query, Request
from pydantic import BaseModel, ConfigDict, Field
from starlette.exceptions import HTTPException

from .. import approvals
from ..contracts import Approval, ContractError, from_value, parse
from ..notes import MAX_NOTE
from ..signin import Device
from .callers import AtDashboard, FromDevice, Services, SignedIn, read_body, write_time
from .sessions import list_cursor, write_cursor

router = APIRouter()

_MAX_REQUEST = 256 << 10  # bytes. 1,000 effects with normal names fit
_MAX_DECISION = 16 << 10

ApprovalId = Annotated[str, Path(pattern=r"^apr_[0-7][0-9A-HJKMNP-TV-Z]{25}$")]


class _Form(BaseModel):
    """It is no message of its own, so it has no schema file."""

    model_config = ConfigDict(strict=True, frozen=True, extra="ignore")


class NewApproval(_Form):
    """What a device sends."""

    approval: Approval
    context: approvals.Context


class Deciding(_Form):
    """What a person decides."""

    decision: Literal["approved", "rejected"]
    reason: Annotated[str, Field(max_length=MAX_NOTE)] | None = None


@router.post("/approvals")
async def ask_for_approval(
    request: Request, device: FromDevice, outside: Services
) -> dict[str, Any]:
    """Use an approval once, or keep the request."""
    body = await read_body(request, _MAX_REQUEST)
    asked = await asyncio.to_thread(_read, NewApproval, body)
    wanted = asked.approval
    check_request(wanted, device)
    with asking_problems():
        async with outside.database.company(device.tenant_id) as connection:
            row = await approvals.ask(connection, device, wanted, asked.context)
    # The transaction is over here. When it could not be stored, nobody hears `used`.
    answer = write_answer(outside, row)
    # The agent could put a server of its own in the place of this one. So the edge believes
    # only what is signed, and only for the one request that it has just made.
    bound = {
        **answer,
        "request_id": wanted.approval_id,
        "action_hash": wanted.action_hash,
        "device_id": device.device_id,
    }
    signed = outside.keys.sign_answer(json.dumps(bound, ensure_ascii=False).encode())
    return {**answer, **json.loads(signed)}


def check_request(wanted: Approval, device: Device) -> None:
    """Refuse a request of somebody else, and one that is not new."""
    is_new = wanted.status == "pending" and not wanted.decisions
    if (wanted.tenant_id, wanted.requested_by) != (device.tenant_id, device.user_id):
        raise HTTPException(422, "The request belongs to somebody else.")
    if not is_new or not all(approvals.is_plain(one) for one in wanted.approvers):
        raise _wrong_form()


@contextmanager
def asking_problems() -> Iterator[None]:
    """Turn what went wrong into an answer."""
    try:
        yield
    except approvals.TooManyApprovalsError:
        raise HTTPException(429, "There are too many requests. Try again later.") from None
    except approvals.ApprovalIdTakenError:
        raise HTTPException(409, "Another request has this ID.") from None


def write_answer(outside: Any, row: Any) -> dict[str, Any]:
    """Return what the one who asked hears about a request."""
    return {
        "approval_id": row["approval_id"],
        "status": row["status"],
        "approvers": row["approvers"],
        "url": f"{outside.dashboard_url}/approvals/{row['approval_id']}",
        "expires_at": write_time(row["expires_at"]),
    }


@router.get("/approvals")
async def list_approvals(
    person: SignedIn,
    outside: Services,
    box: approvals.Box = "to_decide",
    cursor: Annotated[str | None, Query(max_length=200)] = None,
    limit: Annotated[int, Query(ge=0, le=200)] = 50,
) -> dict[str, Any]:
    """List the newest requests that this person made, may decide or decided."""
    last_at, _, last_id = list_cursor(cursor)
    async with outside.database.company(person.tenant_id) as connection:
        found, waiting, place = await approvals.listed(
            connection, person, box, (last_at, last_id), limit
        )
    return {
        "approvals": found,
        "open": waiting,
        # A cursor has three parts, and two are enough here.
        "next_cursor": write_cursor(place[0].isoformat(), place[1], place[1]) if place else None,
    }


@router.get("/approvals/{approval_id}")
async def show_approval(
    approval_id: ApprovalId, person: SignedIn, outside: Services
) -> dict[str, Any]:
    """Show one request to the person who asked, or to one who may decide."""
    try:
        async with outside.database.company(person.tenant_id) as connection:
            return await approvals.show(connection, approval_id, person)
    except approvals.ApprovalNotThereError:
        raise _not_there() from None


@router.post("/approvals/{approval_id}/decision")
async def decide_approval(
    approval_id: ApprovalId, request: Request, person: AtDashboard, outside: Services
) -> dict[str, Any]:
    """Approve or reject. The token of a device or of the edge is never enough for this."""
    asked = _read(Deciding, await read_body(request, _MAX_DECISION))
    try:
        async with outside.database.company(person.tenant_id) as connection:
            return await approvals.decide(
                connection, approval_id, person, asked.decision, asked.reason, "dashboard"
            )
    except approvals.ApprovalNotThereError:
        raise _not_there() from None
    except approvals.ApprovalClosedError:
        raise HTTPException(409, "There is nothing left to decide here.") from None


def _read(kind: Any, body: bytes) -> Any:
    try:
        return from_value(kind, parse("request", body))
    except ContractError:
        raise _wrong_form() from None


def _wrong_form() -> HTTPException:
    return HTTPException(422, "The request does not have the right form.")


def _not_there() -> HTTPException:
    return HTTPException(404, "There is no such request.")
