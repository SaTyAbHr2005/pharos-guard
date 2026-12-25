"""Send an alert as a signed web request."""

import asyncio
import hashlib
import hmac
import json
import time
from datetime import UTC, datetime
from email.utils import parsedate_to_datetime
from typing import Any

import httpx

from ..chat.web import SendError
from .config import WebhookSettings

_TIME = 10.0  # seconds until the answer has to be there


def sign(secret: str, body: bytes, at: int) -> str:
    """Return the header Pharos-Signature for exactly these bytes."""
    made = hmac.new(secret.encode(), f"{at}.".encode() + body, hashlib.sha256)
    return f"t={at},v1={made.hexdigest()}"


async def send(client: httpx.AsyncClient, settings: WebhookSettings, alert: dict[str, Any]) -> None:
    """Send it. Only an answer from 200 to 299 counts, and what it says is never read."""
    body = json.dumps(alert, ensure_ascii=False).encode()
    headers = {
        "Content-Type": "application/json",
        "User-Agent": "Pharos",
        "Pharos-Signature": sign(settings.secret, body, int(time.time())),
    }
    try:
        async with (
            asyncio.timeout(_TIME),
            client.stream(
                "POST", settings.url, content=body, headers=headers, follow_redirects=False
            ) as answer,
        ):
            status, again = answer.status_code, answer.headers.get("retry-after", "")
    except (httpx.HTTPError, httpx.InvalidURL, OSError) as problem:  # also a TimeoutError
        raise SendError(f"no answer: {type(problem).__name__}") from None
    if not 200 <= status < 300:  # a redirect is an error too
        gone = status == httpx.codes.GONE
        raise SendError(f"status {status}", wait=_seconds(again), hopeless=gone)


def _seconds(again: str) -> float:
    """Read Retry-After, which is a number of seconds or a date."""
    if again.isascii() and again.isdigit():
        return int(again) if len(again) < 6 else 0
    try:
        moment = parsedate_to_datetime(again)
        return max(0.0, (moment.replace(tzinfo=UTC) - datetime.now(UTC)).total_seconds())
    except (ValueError, TypeError, OverflowError):
        return 0
