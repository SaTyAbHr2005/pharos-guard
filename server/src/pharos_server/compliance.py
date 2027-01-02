"""Small clients for the records of two vendors. See docs/connectors.md, sections 7 and 10.

They can only read. The key can read every conversation of the company, so it is never in an
address, an error or a log, and it is only ever sent to one fixed address of its vendor.
"""

import asyncio
import hashlib
import json
import re
import time
from collections.abc import AsyncIterator, Awaitable, Callable
from http import HTTPStatus
from typing import Any
from urllib.parse import quote, urlsplit

import httpx

ADDRESS = "https://api.anthropic.com"
LOG_ADDRESS = "https://api.chatgpt.com"
_VERSION = "2026-10-21"
_TIME = httpx.Timeout(60, connect=10)
_MOST = 64 << 20  # bytes of one answer
_PACE = 60 / 300  # seconds between two requests. The company may use 600 a minute for everything
_TRIES = 7  # with the pauses of 1 to 32 seconds, this is about a minute
_LONGEST_PAUSE = 900.0  # seconds
_AGAIN = (429, 502, 503, 504, 529)
_PAGE = 200  # messages in one answer
# Without these, the vendor cuts each input and answer of a tool after 10,000 letters or bytes.
# For a session, -1 is about 1 MiB. For a chat it would be no limit at all.
_WHOLE_CHAT = {"tool_use_input_max_chars": 1 << 20, "tool_result_max_chars": 1 << 20}
_WHOLE_SESSION = {"tool_use_input_max_bytes": -1, "tool_result_max_bytes": -1}
# The last part has a letter, so this is a name and not a number that means a computer.
_PUBLIC = re.compile(r"([a-z0-9-]+\.)+[a-z][a-z0-9-]*")
_ID = re.compile(r"[A-Za-z0-9_][A-Za-z0-9_.=~+-]{0,255}")


class RecordsError(RuntimeError):
    """The vendor does not answer. Asking later can help. The text holds no data."""


class RecordsRefusedError(RecordsError):
    """The vendor does not give this, and asking again does not help."""

    def __init__(self, status: int) -> None:
        super().__init__(f"The vendor answered {status}.")
        self.status = status


class TooLargeError(RecordsError):
    """One answer is too large."""

    def __init__(self) -> None:
        super().__init__("An answer of the vendor is too large.")


class _Client:
    """Asks one vendor, slowly enough and again when that helps."""

    def __init__(
        self,
        address: str,
        headers: dict[str, str],
        transport: Any = None,
        sleep: Callable[[float], Awaitable[None]] = asyncio.sleep,
        clock: Callable[[], float] = time.monotonic,
    ) -> None:
        self._client = httpx.AsyncClient(
            base_url=address,
            headers=headers,
            timeout=_TIME,
            follow_redirects=False,  # the key goes nowhere else
            trust_env=False,
            transport=transport,
        )
        self._sleep, self._clock = sleep, clock
        self._next = float("-inf")

    async def close(self) -> None:
        """Close every connection."""
        await self._client.aclose()

    async def get(self, path: str, query: dict[str, Any]) -> dict[str, Any]:
        """Return one answer. It waits and asks again as the vendor wants it."""
        _, body = await self._ask(path, query, HTTPStatus.OK)
        return _read(body)

    async def _ask(
        self, path: str, query: dict[str, Any], wanted: int
    ) -> tuple[httpx.Headers, bytes]:
        for number in range(_TRIES):
            await self._keep_pace()
            pause = float(2**number)
            try:
                async with self._client.stream("GET", path, params=query) as answer:
                    status = answer.status_code
                    if status == wanted:
                        return answer.headers, await _body(answer)
                    again = status in _AGAIN or status == HTTPStatus.INTERNAL_SERVER_ERROR
                    if not again or answer.headers.get("x-should-retry") == "false":
                        raise RecordsRefusedError(status)
                    pause = max(pause, _seconds(answer.headers.get("retry-after")))
                    problem = f"The vendor answered {status}."
            except httpx.HTTPError as found:
                problem = f"The vendor does not answer: {type(found).__name__}."
            if number < _TRIES - 1:
                await self._sleep(pause)
        raise RecordsError(problem)

    async def _keep_pace(self) -> None:
        now = self._clock()
        if self._next > now:
            await self._sleep(self._next - now)
        self._next = max(now, self._next) + _PACE


class Records(_Client):
    """The records of one company."""

    def __init__(self, key: str, address: str = "", *how: Any) -> None:
        headers = {"x-api-key": key, "anthropic-version": _VERSION}
        super().__init__((address or ADDRESS) + "/v1/compliance", headers, *how)

    # The messages of one conversation, page by page. Only a few are in memory at a time.

    async def chat_messages(self, chat_id: str) -> AsyncIterator[dict[str, Any]]:
        """Return the messages of a chat, the oldest first. A deleted one has none."""
        limit, query = _PAGE, {}
        while True:
            try:
                page = await self.get(
                    _inside("chats", chat_id), {"limit": limit, **_WHOLE_CHAT, **query}
                )
            except TooLargeError:
                limit = _smaller(limit)
                continue
            if page.get("deleted_at"):
                return
            for one in rows(page, "chat_messages"):
                yield one
            if not page.get("has_more"):
                return
            query = {"after_id": following(page.get("last_id"), query.get("after_id"))}

    async def session_messages(self, kind: str, session_id: str) -> AsyncIterator[dict[str, Any]]:
        """Return the messages of a session, the oldest first. kind is local or remote."""
        limit, query = _PAGE, {}
        while True:
            try:
                path = _inside(f"sessions/{kind}", session_id)
                page = await self.get(path, {"limit": limit, **_WHOLE_SESSION, **query})
            except TooLargeError:
                limit = _smaller(limit)
                continue
            for one in rows(page, "data"):
                yield one
            if page.get("next_page") is None:
                return
            query = {"page": following(page["next_page"], query.get("page"))}


class LogFiles(_Client):
    """The log files of one workspace. Each holds the records of a few minutes."""

    def __init__(
        self, key: str, workspace: str, address: str = "", transport: Any = None, *how: Any
    ) -> None:
        self._here = address  # only in tests
        super().__init__(
            f"{address or LOG_ADDRESS}/v1/compliance/workspaces/{quote(workspace, safe='')}",
            {"Authorization": f"Bearer {key}"},
            transport,
            *how,
        )
        # The files are at another host, which must not get the key.
        self._files = httpx.AsyncClient(
            timeout=_TIME, follow_redirects=False, trust_env=False, transport=transport
        )

    async def close(self) -> None:
        """Close every connection."""
        await self._files.aclose()
        await super().close()

    async def listed(self, kind: str, after: str) -> dict[str, Any]:
        """Return a page with the files that ended after this time, the oldest first."""
        return await self.get("/logs", {"event_type": kind, "after": after, "limit": 100})

    async def download(self, about: dict[str, Any]) -> bytes:
        """Return a file, when it is exactly the one from the list."""
        name = about.get("id")
        if not is_id(name):
            raise RecordsRefusedError(HTTPStatus.NOT_FOUND)
        headers, _ = await self._ask(
            f"/logs/{quote(name, safe='')}", {}, HTTPStatus.TEMPORARY_REDIRECT
        )
        place = headers.get("location", "")
        if not self._may_open(place):
            raise RecordsError("The vendor named no address for a file.")
        # The address is as good as a password, so it is in no error.
        try:
            async with self._files.stream("GET", place) as answer:
                if answer.status_code != HTTPStatus.OK:
                    raise RecordsError(f"A file of the vendor answered {answer.status_code}.")
                data = await _body(answer)
        except (httpx.HTTPError, httpx.InvalidURL) as problem:
            text = f"A file of the vendor does not come: {type(problem).__name__}."
            raise RecordsError(text) from None
        if (
            len(data) != about.get("file_size")
            or hashlib.sha256(data).hexdigest() != str(about.get("file_sha256")).lower()
        ):
            raise RecordsError("A file of the vendor is not the one from its list.")
        return data

    def _may_open(self, place: str) -> bool:
        """Say whether this is a public address. A file never comes from inside the company."""
        if self._here and place.startswith(f"{self._here}/"):
            return True
        try:
            parts = urlsplit(place)
            host = parts.hostname or ""
        except ValueError:
            return False
        return (
            parts.scheme == "https"
            and parts.username is None
            and _PUBLIC.fullmatch(host) is not None
        )


def rows(page: dict[str, Any], name: str) -> list[dict[str, Any]]:
    """Return the entries of a page. An unknown form is not taken for an empty page."""
    found = page.get(name)
    if not isinstance(found, list) or not all(isinstance(one, dict) for one in found):
        raise RecordsError("The vendor answered something else.")
    return found


def following(place: Any, last: Any) -> str:
    """Return the place of the next page. The same one again would never end."""
    if not isinstance(place, str) or not place or place == last:
        raise RecordsError("The vendor does not say where the next page is.")
    return place


def is_id(value: Any) -> bool:
    """Say whether this can be a part of an address."""
    return isinstance(value, str) and _ID.fullmatch(value) is not None


def _inside(kind: str, name: str) -> str:
    if not is_id(name):
        raise RecordsRefusedError(HTTPStatus.NOT_FOUND)
    return f"/apps/{kind}/{quote(name, safe='')}/messages"


def _smaller(limit: int) -> int:
    if limit == 1:
        raise TooLargeError
    return max(1, limit // 8)


def _seconds(text: str | None) -> float:
    try:
        return min(max(float(text or 0), 0.0), _LONGEST_PAUSE)
    except ValueError:  # the header can also hold a date, and then the normal pauses count
        return 0.0


async def _body(answer: httpx.Response) -> bytes:
    data = bytearray()
    async for part in answer.aiter_bytes():
        data += part
        if len(data) > _MOST:
            raise TooLargeError
    return bytes(data)


def _read(data: bytes) -> dict[str, Any]:
    try:
        value = json.loads(data)
    except (ValueError, RecursionError):
        value = None
    if not isinstance(value, dict):
        raise RecordsError("The vendor answered something else.")
    return value
