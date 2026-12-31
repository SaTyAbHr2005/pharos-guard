"""PostgreSQL: one company for each transaction, and the migrations."""

from collections import Counter
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from importlib import resources

import asyncpg

_TIME = 5.0  # seconds for one question
_MOST_TURNS = 4  # at the same time in this process. The pool has 10 connections
_MOST_OF_ONE = 2  # of them for one company, so that others are not kept out
_LOCK = 7_140_922  # any number, the same for everybody who migrates

# How a database that is away or just ended looks, together with OSError. Which one it is depends
# on the moment. An InternalClientError can also be an answer that asyncpg cannot read.
DatabaseLost = (asyncpg.PostgresError, asyncpg.InterfaceError, asyncpg.InternalClientError)


class Database:
    """The database as the API and the worker see it."""

    def __init__(self, url: str, patience: float = _TIME) -> None:
        self._url, self._patience = url, patience  # seconds for one question
        self._pool: asyncpg.Pool | None = None
        self._turns: Counter[str] = Counter()

    async def open(self) -> None:
        """Get ready. The database may still be away."""
        # Without connections at the start, the server also starts without its database.
        self._pool = await asyncpg.create_pool(
            self._url, min_size=0, max_size=10, command_timeout=self._patience, timeout=_TIME
        )

    async def close(self) -> None:
        """Close every connection."""
        if self._pool is not None:
            self._pool.terminate()

    @asynccontextmanager
    async def company(self, tenant_id: str) -> AsyncIterator[asyncpg.Connection]:
        """Run one transaction that can only see this company."""
        async with self._pool.acquire(timeout=_TIME) as connection, connection.transaction():
            await connection.execute("SELECT set_config('pharos.tenant_id', $1, true)", tenant_id)
            yield connection

    async def take_turn(self, name: str, tenant_id: str) -> asyncpg.Connection | None:
        """Take a lock that counts for every process of the server, or return None.

        It holds until end_turn. PostgreSQL also ends it when this process or its connection
        is gone. Each one needs a connection, so this process takes only a few.
        """
        if self._turns.total() >= _MOST_TURNS or self._turns[tenant_id] >= _MOST_OF_ONE:
            return None
        self._turns[tenant_id] += 1
        try:
            connection = await self._pool.acquire(timeout=_TIME)
        except BaseException:
            self._turns[tenant_id] -= 1
            raise
        try:
            query = "SELECT pg_try_advisory_lock(hashtextextended($1, 22))"
            taken = await connection.fetchval(query, name)
        except BaseException:
            await self.end_turn(connection, tenant_id)
            raise
        if not taken:
            await self.end_turn(connection, tenant_id)
            return None
        return connection

    async def end_turn(self, connection: asyncpg.Connection, tenant_id: str) -> None:
        """Give the lock back. The pool lets go of every lock of a connection."""
        self._turns[tenant_id] -= 1
        await self._pool.release(connection)

    async def company_of(self, issuer: str) -> str | None:
        """Return the company whose login service this is."""
        return await self._pool.fetchval("SELECT tenant_of_issuer($1)", issuer)

    async def companies_with_old_evidence(self) -> list[str]:
        """Return the companies whose evidence needs tidying up."""
        return [row[0] for row in await self._pool.fetch("SELECT tenants_with_old_evidence()")]

    async def companies_with_old_incidents(self) -> list[str]:
        """Return the companies that have incidents to delete."""
        return [row[0] for row in await self._pool.fetch("SELECT tenants_with_old_incidents()")]

    async def companies_with_vendor_work(self) -> list[str]:
        """Return the companies whose vendor clouds left something to move or to forget."""
        return [row[0] for row in await self._pool.fetch("SELECT tenants_with_vendor_work()")]

    async def companies(self) -> list[str]:
        """Return every company. Only the cleaner may ask this."""
        return [row[0] for row in await self._pool.fetch("SELECT all_tenants()")]

    async def check(self) -> None:
        """Fail when the database does not answer."""
        await self._pool.fetchval("SELECT 1")


async def migrate(
    owner_url: str, app_password: str, cleaner_password: str, vendor_password: str
) -> list[str]:
    """Bring the tables up to date, and return what was new."""
    connection = await asyncpg.connect(owner_url, timeout=_TIME, command_timeout=60)
    try:
        await connection.execute("SELECT pg_advisory_lock($1)", _LOCK)
        # A role belongs to the whole server, so it is not a part of a migration.
        for role, password in (
            ("pharos_app", app_password),
            ("pharos_cleaner", cleaner_password),
            ("pharos_vendor", vendor_password),
        ):
            secret = await connection.fetchval("SELECT quote_literal($1)", password)
            exists = await connection.fetchval("SELECT 1 FROM pg_roles WHERE rolname = $1", role)
            verb = "ALTER" if exists else "CREATE"
            await connection.execute(
                f"{verb} ROLE {role} LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE "
                f"PASSWORD {secret}"
            )
        await connection.execute(
            """CREATE TABLE IF NOT EXISTS migrations
               (name text PRIMARY KEY, at timestamptz DEFAULT now())"""
        )
        done = {row["name"] for row in await connection.fetch("SELECT name FROM migrations")}
        new = [one for one in _files() if one.name not in done]
        for one in new:
            async with connection.transaction():
                await connection.execute(one.read_text(encoding="utf-8"))
                await connection.execute("INSERT INTO migrations (name) VALUES ($1)", one.name)
        return [one.name for one in new]
    finally:
        await connection.close()


def _files() -> list:
    folder = resources.files("pharos_server") / "migrations"
    return sorted(
        (one for one in folder.iterdir() if one.name.endswith(".sql")), key=lambda one: one.name
    )
