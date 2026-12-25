"""Send one message to a chat service. An address can be a secret, so no error holds one."""

import asyncio
import logging
from typing import Any

import httpx

_TIME = 10.0  # seconds for the whole answer
_MAX_ANSWER = 1 << 20


class SendError(RuntimeError):
    """The message did not arrive. The text says why, without addresses and passwords."""

    def __init__(self, why: str, wait: float = 0, hopeless: bool = False) -> None:
        super().__init__(why)
        self.wait = wait  # seconds that the service asked for
        self.hopeless = hopeless  # the same message can never arrive


def web_client() -> httpx.AsyncClient:
    """Make a client that never follows to another address."""
    # It writes every address into the log otherwise, and the ones of Teams are secrets.
    logging.getLogger("httpx").setLevel(logging.WARNING)
    return httpx.AsyncClient(timeout=5, follow_redirects=False)


async def post(
    client: httpx.AsyncClient, address: str, content: dict[str, Any], token: str | None = None
) -> bytes:
    """Send JSON, and return the answer when the service took it."""
    headers = {"Authorization": f"Bearer {token}"} if token else {}
    data = b""
    try:
        async with (
            asyncio.timeout(_TIME),
            client.stream("POST", address, json=content, headers=headers) as answer,
        ):
            status, again = answer.status_code, answer.headers.get("retry-after", "")
            async for part in answer.aiter_bytes():
                data += part
                if len(data) > _MAX_ANSWER:
                    raise SendError("the answer is too large")
    except (httpx.HTTPError, httpx.InvalidURL, OSError) as problem:  # also a TimeoutError
        raise SendError(f"no answer: {type(problem).__name__}") from None
    if status == httpx.codes.TOO_MANY_REQUESTS:
        seconds = int(again) if again.isascii() and again.isdigit() and len(again) < 6 else 0
        raise SendError("too many messages", wait=seconds)
    if not 200 <= status < 300:  # a redirect is an error too
        raise SendError(f"status {status}")
    return data
