"""How long a batch waits when the worker cannot store it."""

import asyncio

import asyncpg
import pytest

from pharos_server.history import HistoryError
from pharos_server.queue import Batch
from pharos_server.workers import store


class Delivery:
    def __init__(self, name):
        self.batch = Batch(name, "2026-12-31T00:00:00Z", [])
        self.waits, self.stored = [], False

    async def confirm(self):
        self.stored = True

    async def later(self, seconds):
        self.waits.append(seconds)


class History:
    """Fails for the batches of one company."""

    def __init__(self, problem, name="bad"):
        self.problem, self.name = problem, name

    async def add(self, batches):
        if any(one.tenant_id == self.name for one in batches):
            raise self.problem


@pytest.mark.parametrize(
    ("problem", "wait"),
    [
        (HistoryError("away"), store._PAUSE),
        (asyncpg.InterfaceError("closed"), store._PAUSE),
        (asyncpg.CannotConnectNowError("starting"), store._PAUSE),
        (ConnectionResetError(), store._PAUSE),
        # asyncpg says this too when the database ends in the middle of an answer.
        (asyncpg.InternalClientError("got result for unknown protocol state"), store._PAUSE),
        (KeyError("strange"), store._LONG_PAUSE),
    ],
)
def test_a_batch_waits_only_as_long_as_its_problem(problem, wait):
    bad = Delivery("bad")
    asyncio.run(store.Worker(None, None, History(problem))._keep([bad]))
    assert bad.waits == [wait] and not bad.stored


@pytest.mark.parametrize("problem", [asyncpg.InternalClientError("strange"), KeyError("strange")])
def test_one_strange_batch_does_not_hold_up_the_others(problem, monkeypatch):
    async def nothing(*_):
        pass

    monkeypatch.setattr(store.sequences, "check", nothing)
    good, bad, last = Delivery("good"), Delivery("bad"), Delivery("last")
    worker = store.Worker(None, None, History(problem))
    monkeypatch.setattr(worker, "_summarize", nothing)
    asyncio.run(worker._keep([good, bad, last]))
    assert (good.stored, bad.stored, last.stored) == (True, False, True)
