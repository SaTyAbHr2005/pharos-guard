"""Who is calling, for the endpoints."""

import asyncio
from datetime import UTC, datetime
from typing import Annotated, Any
from urllib.parse import unquote

from fastapi import Depends, Request
from starlette.exceptions import HTTPException

from ..notes import clean_note
from ..signin import Device, NotSignedIn, Person

SECURITY = "pharos-security"
ADMIN = "pharos-admin"
PRIVACY = "pharos-privacy"  # reads the access log, and never sessions or incidents
_BODY_TIME = 20.0  # seconds


def services(request: Request) -> Any:
    """Return everything outside of this process."""
    return request.app.state.services


Services = Annotated[Any, Depends(services)]


def _token(request: Request) -> str:
    values = request.headers.getlist("authorization")
    kind, _, token = values[0].partition(" ") if len(values) == 1 else ("", "", "")
    if kind.lower() != "bearer" or not token:
        raise NotSignedIn
    return token


async def _person(request: Request, outside: Services) -> Person:
    return await outside.sign_in.person(_token(request))


async def _device(request: Request, outside: Services) -> Device:
    return await outside.sign_in.device(_token(request))


async def _at_dashboard(request: Request, outside: Services) -> Person:
    """Return the person, but only when the token was made for the dashboard.

    An agent can open the sign-in of the edge in the browser of the person, and get a token
    without a password. So such a token must never be enough to decide something.
    """
    person = await _person(request, outside)
    if not person.client or person.client not in outside.decision_clients:
        raise HTTPException(403, "This is only possible in the dashboard.")
    return person


SignedIn = Annotated[Person, Depends(_person)]
AtDashboard = Annotated[Person, Depends(_at_dashboard)]
FromDevice = Annotated[Device, Depends(_device)]


def write_time(moment: datetime) -> str:
    """Write a time as every message of Pharos does."""
    return moment.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"


def read_reason(request: Request) -> str:
    """Return why somebody wants to see what belongs to another person, without passwords."""
    try:
        reason = unquote(request.headers.get("pharos-reason", ""), errors="strict").strip()
    except UnicodeDecodeError:
        reason = ""
    if 10 <= len(reason) <= 300 and reason.isprintable():
        reason = clean_note(reason, 300) or ""
    else:
        reason = ""
    if len(reason) < 10:
        raise HTTPException(403, "Say why, in the header Pharos-Reason with 10 to 300 characters.")
    return reason


async def read_body(request: Request, limit: int) -> bytes:
    """Read the body, and stop when it is too large."""
    data = bytearray()
    try:
        async with asyncio.timeout(_BODY_TIME):
            async for part in request.stream():
                data += part
                if len(data) > limit:
                    raise HTTPException(413, "The request is too large.")
    except TimeoutError:
        raise HTTPException(408, "The request came too slowly.") from None
    return bytes(data)
