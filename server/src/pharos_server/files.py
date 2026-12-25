"""The confidential files that a company registered, and the comparison with them.

The text of a file is only in memory while its fingerprints are made. See
detect/documents.py for what a fingerprint is.
"""

import asyncio
import hmac
import logging
import time
from collections.abc import Sequence
from typing import Any

import asyncpg

from .contracts import DetectPart, Finding
from .database import Database
from .detect.documents import FORMAT, KEY_SIZE, LEAST, WORDS, fingerprints, judge, key_for
from .ids import new_id
from .settings import SettingsError
from .signin import Person

_log = logging.getLogger("pharos.files")

DETECTOR, VERSION = "registered_files", "0.1.0"
MAX_FILES = 1000  # of one company
MAX_FINGERPRINTS = 5_000_000  # of one company, about 75 MB of plain text
ANSWER_TIME = 0.2  # seconds, like the detectors
_HASH_TIME = 0.1  # seconds of it, so that there is time left to ask the database
_STORE_TIME = 30.0  # seconds for one step of storing a file
_STEP = 20_000

_HAS_FILES = """SELECT EXISTS (SELECT FROM registered_files
    WHERE tenant_id = $1 AND format = $2 AND key_check = $3)"""
_SHARED = """SELECT asked.part, file.file_id, count(*) AS shared, file.size
    FROM unnest($4::int[], $5::bigint[]) AS asked (part, fingerprint)
    JOIN file_fingerprints AS known
        ON known.tenant_id = $1 AND known.fingerprint = asked.fingerprint
    JOIN registered_files AS file
        ON file.tenant_id = $1 AND file.file_id = known.file_id
        AND file.format = $2 AND file.key_check = $3
    GROUP BY asked.part, file.file_id, file.size HAVING count(*) >= $6"""


class FileError(ValueError):
    """A file cannot be registered. The text says why and holds nothing of the file."""


class TooManyError(FileError):
    """The company has reached a limit."""


class Files:
    """The registered files of all companies. Each call is for one of them."""

    def __init__(self, database: Database, secret: str) -> None:
        self._database = database
        self._secret = secret.encode()
        if len(self._secret) < KEY_SIZE:
            raise SettingsError(f"PHAROS_FINGERPRINT_SECRET needs at least {KEY_SIZE} bytes")
        self._storing = asyncio.Lock()  # a large text needs much memory
        self._comparing = asyncio.Semaphore(2)  # it is work for the processor

    def _key(self, tenant_id: str) -> tuple[bytes, bytes]:
        key = key_for(self._secret, tenant_id)
        return key, hmac.digest(key, b"pharos key check", "sha256")[:8]

    async def register(self, person: Person, file_id: str, text: str) -> dict[str, Any]:
        """Keep the fingerprints of a text. A file with the same ID is replaced."""
        key, check = self._key(person.tenant_id)
        async with self._storing:
            found = sorted(await asyncio.to_thread(fingerprints, text, key))
            if len(found) < LEAST:
                raise FileError("The text has too few words to recognise it.")
            async with self._database.company(person.tenant_id) as connection:
                return await self._store(connection, person, file_id, check, found)

    async def _store(
        self, connection: Any, person: Person, file_id: str, check: bytes, found: list[int]
    ) -> dict[str, Any]:
        company = person.tenant_id
        # Two people who register at the same time must not pass the limit together.
        await connection.execute("SELECT pg_advisory_xact_lock(hashtextextended($1, 4))", company)
        await _delete(connection, company, file_id)
        have = await connection.fetchrow(
            """SELECT count(*) AS files, coalesce(sum(size), 0) AS size
               FROM registered_files WHERE tenant_id = $1""",
            company,
        )
        if have["files"] >= MAX_FILES or have["size"] + len(found) > MAX_FINGERPRINTS:
            raise TooManyError("The company has too many registered files. Remove some first.")
        added = await connection.fetchval(
            """INSERT INTO registered_files
                   (tenant_id, file_id, format, key_check, size, added_by)
               VALUES ($1, $2, $3, $4, $5, $6) RETURNING added_at""",
            company,
            file_id,
            FORMAT,
            check,
            len(found),
            person.user_id,
        )
        for at in range(0, len(found), _STEP):
            await connection.execute(
                """INSERT INTO file_fingerprints (tenant_id, fingerprint, file_id)
                   SELECT $1, one, $2 FROM unnest($3::bigint[]) AS one""",
                company,
                file_id,
                found[at : at + _STEP],
                timeout=_STORE_TIME,
            )
        await _write_down(connection, person, "register_file", file_id)
        return {"file_id": file_id, "size": len(found), "added_at": added, "outdated": False}

    async def all(self, person: Person) -> list[dict[str, Any]]:
        """Return every registered file of the person's company, the newest first."""
        _, check = self._key(person.tenant_id)
        async with self._database.company(person.tenant_id) as connection:
            await _write_down(connection, person, "list_files")
            rows = await connection.fetch(
                """SELECT file.file_id, file.size, file.added_at, file.added_by, person.name,
                       (file.format <> $2 OR file.key_check <> $3) AS outdated
                   FROM registered_files AS file JOIN users AS person
                       ON person.tenant_id = file.tenant_id AND person.user_id = file.added_by
                   WHERE file.tenant_id = $1 ORDER BY file.added_at DESC, file.file_id""",
                person.tenant_id,
                FORMAT,
                check,
            )
        return [dict(row) for row in rows]

    async def remove(self, person: Person, file_id: str) -> bool:
        """Forget a file. Return False when there is none with this ID."""
        async with self._database.company(person.tenant_id) as connection:
            if not await _delete(connection, person.tenant_id, file_id):
                return False
            await _write_down(connection, person, "remove_file", file_id)
            return True

    async def compare(
        self, tenant_id: str, parts: Sequence[DetectPart]
    ) -> tuple[list[Finding], bool]:
        """Return a finding for each part that is like a registered file, and if all was read.

        It never fails. When something is slow or away, the second value is False.
        """
        try:
            async with asyncio.timeout(ANSWER_TIME):
                return await self._compare(tenant_id, parts)
        except (OSError, asyncpg.PostgresError, asyncpg.InterfaceError) as problem:
            _log.warning("no comparison with registered files: %s", type(problem).__name__)
            return [], False

    async def _compare(
        self, tenant_id: str, parts: Sequence[DetectPart]
    ) -> tuple[list[Finding], bool]:
        until = time.monotonic() + _HASH_TIME
        key, check = self._key(tenant_id)
        known = (tenant_id, FORMAT, check)
        async with self._database.company(tenant_id) as connection:
            if not await connection.fetchval(_HAS_FILES, *known):
                return [], True
        async with self._comparing:
            own, complete = await asyncio.to_thread(_all_fingerprints, parts, key, until)
        numbers = [number for number, found in own.items() for _ in found]
        if not numbers:
            return [], complete
        async with self._database.company(tenant_id) as connection:
            rows = await connection.fetch(
                _SHARED, *known, numbers, [one for found in own.values() for one in found], LEAST
            )
        shared: dict[int, list[tuple[str, int, int]]] = {}
        for row in rows:
            shared.setdefault(row["part"], []).append((row["file_id"], row["shared"], row["size"]))
        findings = [
            _finding(parts, number, judge(len(own[number]), shared[number])[0].found[0])
            for number in sorted(shared)
        ]
        return findings, complete


def _all_fingerprints(
    parts: Sequence[DetectPart], key: bytes, until: float
) -> tuple[dict[int, frozenset[int]], bool]:
    """Make the fingerprints of every part, until the time is over."""
    found = {}
    for number, part in enumerate(parts):
        if len(part.text) < 2 * WORDS:  # not even one letter and a space for each word
            continue
        found[number] = fingerprints(part.text, key, until)
        if time.monotonic() >= until:
            return found, False
    return found, True


def _finding(parts: Sequence[DetectPart], number: int, found: Any) -> Finding:
    part = parts[number]
    # Only the first part of a field is its whole text.
    first = next(i for i, one in enumerate(parts) if one.field == part.field)
    whole = {"field": part.field, "start": 0, "length": len(part.text)}
    return Finding.model_validate(
        {
            "finding_id": new_id("fnd"),
            "detector": DETECTOR,
            "detector_version": VERSION,
            "category": found.category,
            "severity": found.severity,
            "confidence": found.confidence,
            "location": whole if first == number else None,
            "note": found.note,
        }
    )


async def _delete(connection: Any, tenant_id: str, file_id: str) -> bool:
    done = await connection.execute(
        "DELETE FROM registered_files WHERE tenant_id = $1 AND file_id = $2",
        tenant_id,
        file_id,
        timeout=_STORE_TIME,
    )
    return done != "DELETE 0"


async def _write_down(
    connection: Any, person: Person, action: str, file_id: str | None = None
) -> None:
    await connection.execute(
        "INSERT INTO access_log (tenant_id, user_id, action, file_id) VALUES ($1, $2, $3, $4)",
        person.tenant_id,
        person.user_id,
        action,
        file_id,
    )
