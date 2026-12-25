"""Look into content for a device."""

import asyncio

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


@router.post("/detect")
async def detect(request: Request, device: FromDevice, outside: Services) -> Response:
    """Say what is in the content. It is not stored, not logged and never run."""
    body = await read_body(request, MAX_MESSAGE_SIZE)
    try:
        asked = await asyncio.to_thread(decode, DetectRequest, body)
    except ContractError:
        raise HTTPException(422, "The request does not have the right form.") from None
    # Both at the same time, because the device does not wait long. A detector does not know
    # the company, so the comparison with its files is not one of them.
    comparing = asyncio.create_task(outside.files.compare(device.tenant_id, asked.parts))
    try:
        answer = await outside.detectors.look(device.device_id, asked.parts)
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
