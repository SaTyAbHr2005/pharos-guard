"""Look into content for a device."""

import asyncio
from typing import Any

from fastapi import APIRouter, Request
from fastapi.responses import Response
from starlette.exceptions import HTTPException

from ..contracts import (
    MAX_MESSAGE_SIZE,
    ContractError,
    DetectAnswer,
    DetectRequest,
    decode,
    encode,
)
from ..detect.service import BusyError
from .callers import FromDevice, Services, read_body

router = APIRouter()
_MOST = 1000  # findings in one answer


async def _read(request: Request) -> DetectRequest:
    body = await read_body(request, MAX_MESSAGE_SIZE)
    try:
        return await asyncio.to_thread(decode, DetectRequest, body)
    except ContractError:
        raise HTTPException(422, "The request does not have the right form.") from None


@router.post("/detect/orders")
async def orders(request: Request, device: FromDevice, outside: Services) -> Response:
    """Say if the content seems to give orders to an agent. This takes up to 8 seconds."""
    return await look_for_orders(outside, device.device_id, await _read(request))


async def look_for_orders(outside: Any, caller: str, asked: DetectRequest) -> Response:
    """Answer for a device, or for somebody at a vendor."""
    if outside.orders is None:
        raise HTTPException(503, "This server has no model for that.")
    try:
        answer = await outside.orders.look(caller, asked.parts)
    except BusyError:
        raise HTTPException(429, "This device asks too much at the same time.") from None
    return Response(encode(answer), media_type="application/json")


@router.post("/detect")
async def detect(request: Request, device: FromDevice, outside: Services) -> Response:
    """Say what is in the content. It is not stored, not logged and never run."""
    return await look(outside, device.tenant_id, device.device_id, await _read(request))


async def look(outside: Any, tenant_id: str, caller: str, asked: DetectRequest) -> Response:
    """Answer for a device, or for somebody at a vendor."""
    # Both at the same time, because the device does not wait long. A detector does not know
    # the company, so the comparison with its files is not one of them.
    comparing = asyncio.create_task(outside.files.compare(tenant_id, asked.parts))
    try:
        answer = await outside.detectors.look(caller, asked.parts)
        same, read = await comparing
    except BusyError:
        raise HTTPException(429, "This device asks too much at the same time.") from None
    finally:
        comparing.cancel()
    findings = [*same, *answer.findings]
    whole = DetectAnswer(
        findings=findings[:_MOST],
        effects=answer.effects,
        complete=answer.complete and read and len(findings) <= _MOST,
    )
    return Response(encode(whole), media_type="application/json")
