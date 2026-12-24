"""NATS: accepted batches wait here until the worker has stored them."""

import asyncio
import hashlib
import json
from dataclasses import dataclass
from typing import Any

import nats
import nats.errors
from nats.aio.client import Client
from nats.aio.msg import Msg
from nats.js.api import ConsumerConfig, DiscardPolicy, RetentionPolicy, StorageType, StreamConfig
from nats.js.errors import NotFoundError

STREAM = "PHAROS_EVENTS"
_SUBJECT = "pharos.events."
_CONSUMER = "store"
_TIME = 5.0
_ACK_WAIT = 30.0


class QueueError(RuntimeError):
    """The queue did not take it. The text holds no data."""


@dataclass(frozen=True)
class Batch:
    """The events that one device sent together."""

    tenant_id: str
    received_at: str
    events: list[dict[str, Any]]

    def encode(self) -> bytes:
        """Return the message for the queue."""
        return json.dumps(vars(self), ensure_ascii=False).encode()


@dataclass(frozen=True)
class Delivery:
    """A batch that stays in the queue until it is confirmed."""

    batch: Batch
    _message: Msg

    async def confirm(self) -> None:
        """Take it out of the queue."""
        try:
            await self._message.ack_sync(timeout=_TIME)
        except (TimeoutError, nats.errors.Error, OSError) as problem:
            raise QueueError(f"NATS did not hear it: {type(problem).__name__}") from None

    async def later(self, seconds: float) -> None:
        """Give it back."""
        try:
            await self._message.nak(delay=seconds)
        except (nats.errors.Error, OSError):
            pass  # it comes back by itself after a while


class Queue:
    """A connection that comes back by itself."""

    def __init__(self, url: str, user: str, password: str) -> None:
        # The answers of NATS go to names that start with this. A user may only
        # listen to its own ones, because batches are delivered in the same way.
        self._options = {
            "servers": [url],
            "user": user,
            "password": password,
            "inbox_prefix": f"_INBOX_{user}",
        }
        self._client: Client | None = None
        self._turn = asyncio.Lock()
        self._subscription = None

    async def _connected(self) -> Client:
        async with self._turn:
            if self._client is None or self._client.is_closed:
                self._subscription = None
                try:
                    # Without the limit, the first connection would be tried forever.
                    async with asyncio.timeout(_TIME):
                        self._client = await nats.connect(
                            **self._options,
                            connect_timeout=2,
                            max_reconnect_attempts=-1,
                            reconnect_time_wait=1,
                            # What cannot be sent now must fail now, and not wait in memory.
                            pending_size=0,
                            error_cb=_quiet,
                        )
                except (TimeoutError, OSError, nats.errors.Error) as problem:
                    raise QueueError(f"NATS does not answer: {type(problem).__name__}") from None
            return self._client

    async def close(self) -> None:
        """Close the connection."""
        if self._client is not None:
            await self._client.close()

    async def setup(self) -> None:
        """Make the stream. It keeps every batch until somebody confirms it, and refuses new
        ones when it is full."""
        js = (await self._connected()).jetstream(timeout=_TIME)
        config = StreamConfig(
            name=STREAM,
            subjects=[_SUBJECT + "*"],
            retention=RetentionPolicy.WORK_QUEUE,
            storage=StorageType.FILE,
            discard=DiscardPolicy.NEW,
            max_bytes=10 << 30,
            duplicate_window=600,
        )
        try:
            await js.stream_info(STREAM)
        except NotFoundError:
            await js.add_stream(config)
        else:
            await js.update_stream(config)
        await js.add_consumer(
            STREAM,
            ConsumerConfig(
                durable_name=_CONSUMER, ack_wait=_ACK_WAIT, max_deliver=-1, max_ack_pending=1000
            ),
        )

    async def put(self, batch: Batch) -> None:
        """Add a batch. When this returns, it is on the disk of NATS."""
        client = await self._connected()
        if not client.is_connected:
            raise QueueError("NATS is not connected")
        # Sending the same events again soon after is noticed here already.
        names = "\n".join(event["event_id"] for event in batch.events)
        name = hashlib.sha256(f"{batch.tenant_id}\n{names}".encode()).hexdigest()
        try:
            await client.jetstream(timeout=_TIME).publish(
                _SUBJECT + batch.tenant_id,
                batch.encode(),
                stream=STREAM,
                headers={"Nats-Msg-Id": name},
            )
        except (TimeoutError, nats.errors.Error, OSError) as problem:
            raise QueueError(f"NATS did not store the batch: {type(problem).__name__}") from None

    async def take(self, most: int, wait: float) -> list[Delivery]:
        """Return the next batches. The list is empty when none came in time."""
        client = await self._connected()
        try:
            if self._subscription is None:
                js = client.jetstream(timeout=_TIME)
                self._subscription = await js.pull_subscribe_bind(_CONSUMER, STREAM)
            messages = await self._subscription.fetch(most, timeout=wait)
        except (TimeoutError, nats.errors.TimeoutError):
            return []
        except (nats.errors.Error, OSError) as problem:
            self._subscription = None
            raise QueueError(f"NATS does not deliver: {type(problem).__name__}") from None
        found = []
        for message in messages:
            try:
                found.append(Delivery(Batch(**json.loads(message.data)), message))
            except (ValueError, TypeError):  # nothing of Pharos writes this
                await message.nak(delay=300)
        return found

    async def check(self) -> None:
        """Fail when NATS does not answer."""
        client = await self._connected()
        try:
            await client.flush(timeout=2)
        except (TimeoutError, nats.errors.Error, OSError) as problem:
            raise QueueError(f"NATS does not answer: {type(problem).__name__}") from None


async def _quiet(_: Exception) -> None:
    """The library would print every lost connection. The callers see the error."""
