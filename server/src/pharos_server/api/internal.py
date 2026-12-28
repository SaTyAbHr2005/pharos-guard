"""What pharos-decision asks for vendor clouds. See docs/contracts.md section 14, "Claude apps for
Enterprise".

It has a token of its own, which is no token of a person or a device. So nobody else can call
these routes, and it can call no other one. A reverse proxy must not pass them on.
"""

import asyncio
import hmac
from typing import Annotated, Any

from fastapi import APIRouter, Depends, Request
from fastapi.responses import Response
from pydantic import Field
from starlette.exceptions import HTTPException

from .. import approvals
from ..contracts import MAX_MESSAGE_SIZE, DetectRequest, DeviceId, TenantId
from ..signin import Device, NotSignedIn
from . import detect
from .approvals import _MAX_REQUEST, NewApproval, _Form, _read, asking_problems, check_request
from .approvals import write_answer as _answer
from .callers import Services, _token, read_body

_MOST_CALLS = 20  # of one request of the vendor
_ENVELOPE = 1 << 10  # bytes for what stands around a request


def _is_decision(request: Request, outside: Services) -> None:
    if not outside.vendor_token:
        raise HTTPException(404)
    if not hmac.compare_digest(_token(request).encode(), outside.vendor_token.encode()):
        raise NotSignedIn


router = APIRouter(prefix="/internal", dependencies=[Depends(_is_decision)])


class _Looking(_Form):
    tenant_id: TenantId
    caller: DeviceId
    request: DetectRequest


class _Asking(_Form):
    tenant_id: TenantId
    device_id: DeviceId
    requests: Annotated[list[NewApproval], Field(min_length=1, max_length=_MOST_CALLS)]


async def _looking(request: Request) -> _Looking:
    body = await read_body(request, MAX_MESSAGE_SIZE + _ENVELOPE)
    return await asyncio.to_thread(_read, _Looking, body)


@router.post("/detect")
async def look(request: Request, outside: Services) -> Response:
    """Say what is in the content of a request of a vendor."""
    asked = await _looking(request)
    return await detect.look(outside, asked.tenant_id, asked.caller, asked.request)


@router.post("/detect/orders")
async def look_for_orders(request: Request, outside: Services) -> Response:
    """Say if the content seems to give orders to an agent."""
    asked = await _looking(request)
    return await detect.look_for_orders(outside, asked.caller, asked.request)


@router.post("/approvals")
async def ask_for_approvals(request: Request, outside: Services) -> dict[str, Any]:
    """Use the approvals for all calls of one request, or none of them."""
    asked = await asyncio.to_thread(
        _read, _Asking, await read_body(request, _MOST_CALLS * _MAX_REQUEST)
    )
    with asking_problems():
        async with outside.database.company(asked.tenant_id) as connection:
            user_id = await connection.fetchval(
                """SELECT user_id FROM devices WHERE tenant_id = $1 AND device_id = $2
                   AND kind = 'vendor' AND revoked_at IS NULL""",
                asked.tenant_id,
                asked.device_id,
            )
            if user_id is None:  # never one of a computer, which has to ask by itself
                raise HTTPException(422, "There is no such device of a vendor.")
            device = Device(asked.tenant_id, asked.device_id, user_id, (), b"")
            for one in asked.requests:
                check_request(one.approval, device)
            try:
                rows = await approvals.ask_all(
                    connection, device, [(one.approval, one.context) for one in asked.requests]
                )
            except approvals.SameActionError:
                raise HTTPException(422, "Two requests are about the same action.") from None
            except approvals.ApprovalClosedError:
                raise HTTPException(409, "An approval has just ended.") from None
    # The transaction is over here. When it could not be stored, nobody hears `used`.
    return {"answers": [_answer(outside, row) for row in rows]}
