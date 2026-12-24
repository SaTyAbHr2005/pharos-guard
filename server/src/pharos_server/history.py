"""ClickHouse: the event history. It speaks to its HTTP interface."""

import json
from collections.abc import Iterable
from typing import Any

import httpx

from .queue import Batch

_MAX_ANSWER = 64 << 20
_FIRST_WINS = 2**62

_SETUP = (
    "CREATE DATABASE IF NOT EXISTS pharos",
    # The sorting key holds the event ID, so the same event is one row. Of two rows
    # the one with the highest first_wins stays, and that is the one that came first.
    # There are no partitions by time, because a device can name any time.
    """
CREATE TABLE IF NOT EXISTS pharos.events (
    tenant_id       LowCardinality(String),
    session_id      String,
    device_id       String,
    device_sequence UInt64,
    event_id        String,
    event_type      LowCardinality(String),
    user_id         String,
    occurred_at     DateTime64(3, 'UTC'),
    received_at     DateTime64(3, 'UTC'),
    body            String CODEC(ZSTD(3)),
    preview         String TTL toDateTime(received_at) + INTERVAL 30 DAY,
    first_wins      UInt64,
    INDEX by_device device_id TYPE bloom_filter GRANULARITY 4
) ENGINE = ReplacingMergeTree(first_wins)
ORDER BY (tenant_id, session_id, device_id, device_sequence, event_id)
SETTINGS fsync_after_insert = 1, fsync_part_directory = 1
""",
    """
CREATE ROW POLICY OR REPLACE one_company ON pharos.events
FOR SELECT USING tenant_id = getSetting('pharos_tenant_id') AND tenant_id != '' TO pharos_reader
""",
    "CREATE ROW POLICY OR REPLACE operator ON pharos.events FOR SELECT USING 1 TO CURRENT_USER",
)


class HistoryError(RuntimeError):
    """ClickHouse did not do it. The text holds no data."""


class HistoryRefused(HistoryError):  # noqa: N818 - it says what happened
    """ClickHouse is there, but it does not take this."""


class History:
    """The event history as one user of ClickHouse sees it."""

    def __init__(self, url: str, user: str, password: str) -> None:
        self._client = httpx.AsyncClient(
            base_url=url,
            headers={"X-ClickHouse-User": user, "X-ClickHouse-Key": password},
            timeout=httpx.Timeout(30, connect=5),
            trust_env=False,
        )

    async def close(self) -> None:
        """Close every connection."""
        await self._client.aclose()

    async def setup(self) -> None:
        """Make the table and its row rules. Only the owner may do this."""
        for command in _SETUP:
            await self._send({}, command.encode())

    async def add(self, batches: Iterable[Batch]) -> None:
        """Store batches of any companies. When this returns, they are on the disk. Doing it
        again changes nothing."""
        rows = [
            json.dumps(_row(batch.tenant_id, batch.received_at, event), ensure_ascii=False)
            for batch in batches
            for event in batch.events
        ]
        if rows:
            await self._send(
                {"query": "INSERT INTO pharos.events FORMAT JSONEachRow", "async_insert": "0"},
                "\n".join(rows).encode(),
            )

    async def find(self, tenant_id: str, query: str, **values: str | int) -> list[dict[str, Any]]:
        """Ask a question about one company. The query needs FINAL."""
        asked = {f"param_{name}": str(value) for name, value in values.items()}
        answer = await self._send(
            {"pharos_tenant_id": tenant_id, "param_tenant_id": tenant_id, **asked},
            f"{query} FORMAT JSONEachRow".encode(),
        )
        return [json.loads(line) for line in answer.splitlines()]

    async def check(self) -> None:
        """Fail when ClickHouse does not answer."""
        await self._send({}, b"SELECT 1")

    async def _send(self, settings: dict[str, str], body: bytes) -> bytes:
        # With this, an error in the middle of an answer is an error, and not a short answer.
        settings = {**settings, "wait_end_of_query": "1"}
        try:
            answer = await self._client.post("/", params=settings, content=body)
        except httpx.HTTPError as problem:
            raise HistoryError(f"ClickHouse does not answer: {type(problem).__name__}") from None
        if answer.status_code != httpx.codes.OK or len(answer.content) > _MAX_ANSWER:
            code = answer.headers.get("X-ClickHouse-Exception-Code", "")
            raise HistoryRefused(f"ClickHouse: status {answer.status_code}, code {code}")
        return answer.content


def _row(tenant_id: str, received_at: str, event: dict[str, Any]) -> dict[str, Any]:
    content = dict(event["content"] or {})
    preview = content.pop("preview", None)
    body = {**event, "content": {**content, "preview": None} if content else None}
    return {
        "tenant_id": tenant_id,
        "session_id": event["session"]["id"] if event["session"] else "",
        "device_id": event["actor"]["device_id"],
        "device_sequence": event["device_sequence"],
        "event_id": event["event_id"],
        "event_type": event["event_type"],
        "user_id": event["actor"]["user_id"],
        "occurred_at": event["occurred_at"].replace("T", " ").rstrip("Z"),
        "received_at": received_at.replace("T", " ").rstrip("Z"),
        "body": json.dumps(body, ensure_ascii=False),
        "preview": preview or "",
        "first_wins": _FIRST_WINS - _milliseconds(received_at),
    }


def _milliseconds(time: str) -> int:
    from datetime import UTC, datetime

    moment = datetime.strptime(time, "%Y-%m-%dT%H:%M:%S.%fZ").replace(tzinfo=UTC)
    return round(moment.timestamp() * 1000)
