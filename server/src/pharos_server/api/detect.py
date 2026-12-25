"""Look into content for a device."""

import asyncio

from fastapi import APIRouter, Request
from fastapi.responses import Response
from starlette.exceptions import HTTPException

from ..contracts import MAX_MESSAGE_SIZE, ContractError, DetectRequest, decode, encode
from ..detect.service import BusyError
from .callers import FromDevice, Services, read_body

router = APIRouter()


@router.post("/detect")
async def detect(request: Request, device: FromDevice, outside: Services) -> Response:
    """Say what is in the content. It is not stored, not logged and never run."""
    body = await read_body(request, MAX_MESSAGE_SIZE)
    try:
        asked = await asyncio.to_thread(decode, DetectRequest, body)
    except ContractError:
        raise HTTPException(422, "The request does not have the right form.") from None
    try:
        answer = await outside.detectors.look(device.device_id, asked.parts)
    except BusyError:
        raise HTTPException(429, "This device asks too much at the same time.") from None
    return Response(encode(answer), media_type="application/json")
