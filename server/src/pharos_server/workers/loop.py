"""The loop of the workers that send messages. No company waits for another one."""

import asyncio
import logging
import signal
from collections.abc import Awaitable, Callable, Iterable

_AFTER_A_PROBLEM = 5.0  # seconds


async def serve(
    companies: Iterable[str],
    once: Callable[[str], Awaitable[float]],
    stop: asyncio.Event,
    log: logging.Logger,
) -> None:
    """Call once() for every company until stop is set. It says how long to wait after it."""
    await asyncio.gather(*(_serve(one, once, stop, log) for one in companies))


async def _serve(
    tenant_id: str,
    once: Callable[[str], Awaitable[float]],
    stop: asyncio.Event,
    log: logging.Logger,
) -> None:
    while not stop.is_set():
        try:
            pause = await once(tenant_id)
        except Exception as problem:  # noqa: BLE001 - the text could hold something private
            log.error("%s: the news wait: %s", tenant_id, type(problem).__name__)
            pause = _AFTER_A_PROBLEM
        try:
            await asyncio.wait_for(stop.wait(), pause)
        except TimeoutError:
            pass


def stop_signal() -> asyncio.Event:
    """Return an event that is set when somebody ends the program."""
    stop = asyncio.Event()
    for one in (signal.SIGINT, signal.SIGTERM):
        try:
            asyncio.get_running_loop().add_signal_handler(one, stop.set)
        except NotImplementedError:  # Windows ends the program right away, which is fine too
            pass
    return stop
