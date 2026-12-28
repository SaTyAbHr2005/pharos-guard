"""The full content behind the events of an incident: ask for it, keep it encrypted, show it
and delete it. See docs/contracts.md section 14, "Evidence".

Each content has a random key of its own. That key is in the database, encrypted with a key of
the company, and the content is in the object store. So neither of the two is enough to read
it, and without the secret of the server not even both.
"""

import asyncio
import json
import logging
import os
from collections.abc import Awaitable, Callable
from typing import Any

from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.hazmat.primitives.hashes import SHA256
from cryptography.hazmat.primitives.kdf.hkdf import HKDF

from .api.callers import write_time
from .database import Database
from .detect.base import Part
from .detect.secrets import Secrets
from .ids import new_id
from .objects import Objects, StoreError
from .settings import Settings, SettingsError
from .signin import Device

_log = logging.getLogger("pharos.evidence")

MOST_EVENTS = 200  # of one incident
MOST_WANTED = 50  # in one answer to a device
MAX_TEXT = 256 << 10  # bytes
_LEAST_SECRET = 32  # bytes
_NUMBER, _NONCE = 8, 12  # bytes
_AT_ONCE = 100  # objects between two looks at the database
_MAX_PASSES = 8
_HIDDEN, _MARK = "[REMOVED]", "[SECRET]"
_SECRETS = Secrets()

_WAITS = "status = 'wanted' AND wanted_at > now() - interval '7 days'"

_WANT = f"""
INSERT INTO evidence (tenant_id, evidence_id, incident_id, event_id, user_id, device_id)
SELECT $1, asked.evidence_id, $2, asked.event_id, asked.user_id, asked.device_id
FROM unnest($3::text[], $4::text[], $5::text[], $6::text[]) WITH ORDINALITY
    AS asked (evidence_id, event_id, user_id, device_id, place)
JOIN devices AS device ON device.tenant_id = $1 AND device.device_id = asked.device_id
    AND device.user_id = asked.user_id AND device.revoked_at IS NULL
    AND device.kind = 'edge' -- nobody at a vendor could answer
WHERE EXISTS (SELECT FROM tenants WHERE tenant_id = $1 AND evidence_hours > 0)
AND NOT EXISTS (SELECT FROM evidence AS known WHERE known.tenant_id = $1
    AND known.incident_id = $2 AND known.event_id = asked.event_id)
ORDER BY asked.place
LIMIT GREATEST(0, {MOST_EVENTS} - (SELECT count(*) FROM evidence AS known
    WHERE known.tenant_id = $1 AND known.incident_id = $2))
ON CONFLICT DO NOTHING"""  # noqa: S608

_WANTED = f"""
SELECT evidence_id, event_id FROM evidence
WHERE tenant_id = $1 AND device_id = $2 AND {_WAITS}
AND EXISTS (SELECT FROM tenants WHERE tenant_id = $1 AND evidence_hours > 0)
ORDER BY wanted_at, evidence_id LIMIT {MOST_WANTED}"""  # noqa: S608

# The worker writes not_held a little later. Nobody has to wait for that.
_LISTED = f"""
SELECT evidence_id, event_id, kind, size, stored_at,
    CASE WHEN status = 'wanted' AND NOT ({_WAITS}) THEN 'not_held' ELSE status END AS status
FROM evidence WHERE tenant_id = $1 AND incident_id = $2
ORDER BY wanted_at, evidence_id"""  # noqa: S608

# Two answers can come at the same moment, and both write the same object. So the first one
# decides on the key and the other one uses it too. Then either object can be read. A try that
# failed after this step leaves its key for the next one.
_CLAIM = f"""
UPDATE evidence SET wrapped_key = COALESCE(wrapped_key, $4)
WHERE tenant_id = $1 AND evidence_id = $2 AND device_id = $3 AND {_WAITS}
RETURNING wrapped_key"""  # noqa: S608

_OLD = """
UPDATE evidence AS one SET status = 'deleted', wrapped_key = NULL
WHERE one.tenant_id = $1 AND one.status <> 'deleted' AND NOT EXISTS (
    SELECT FROM incidents AS incident
    WHERE incident.tenant_id = $1 AND incident.incident_id = one.incident_id
    AND GREATEST(incident.last_at, incident.created_at) > now() - interval '1 year')"""
_SILENT = f"""
UPDATE evidence SET status = 'not_held'
WHERE tenant_id = $1 AND status = 'wanted' AND NOT ({_WAITS})"""  # noqa: S608
_LEFT = f"""
SELECT evidence_id, status FROM evidence WHERE tenant_id = $1
AND (status = 'deleted' OR (status = 'not_held' AND wrapped_key IS NOT NULL))
LIMIT {_AT_ONCE}"""  # noqa: S608


class EvidenceError(RuntimeError):
    """The content cannot be shown. The text says why, and holds nothing of it."""


class NotWantedError(RuntimeError):
    """Nobody waits for this content any more."""


def is_on() -> bool:
    """Say whether this server has a place for evidence.

    Without one, evidence is off, and the orders for a device have to say 0 hours.
    """
    return bool(os.environ.get("PHAROS_STORE_URL"))


async def want(
    connection: Any, tenant_id: str, incident_id: str, events: list[tuple[str, str, str]]
) -> None:
    """Ask for the content behind events of an incident: event_id, user_id and device_id."""
    rows = list({one[0]: one for one in events}.values())
    if not rows or not is_on():
        return
    # Two workers with the same incident must not pass the limit together.
    await connection.execute(
        "SELECT pg_advisory_xact_lock(hashtextextended($1, 20))", f"{tenant_id}/{incident_id}"
    )
    ids = [new_id("evd") for _ in rows]
    await connection.execute(
        _WANT, tenant_id, incident_id, ids, *map(list, zip(*rows, strict=True))
    )


async def wanted(connection: Any, tenant_id: str, device_id: str) -> list[dict[str, str]]:
    """Return what this device should send, for its orders."""
    if not is_on():
        return []
    return [dict(row) for row in await connection.fetch(_WANTED, tenant_id, device_id)]


async def listed(connection: Any, tenant_id: str, incident_id: str) -> list[dict[str, Any]]:
    """Return the entries of an incident, without any content."""
    return [
        {
            "evidence_id": row["evidence_id"],
            "event_id": row["event_id"],
            "status": row["status"],
            "kind": row["kind"],
            "size": row["size"],
            "stored_at": row["stored_at"] and write_time(row["stored_at"]),
        }
        for row in await connection.fetch(_LISTED, tenant_id, incident_id)
    ]


def _derive(secret: bytes, info: bytes, size: int) -> bytes:
    return HKDF(algorithm=SHA256(), length=size, salt=None, info=info).derive(secret)


class Keys:
    """The secrets of the server for evidence. The newest one writes, and all of them read.

    The number of a secret is made from the secret itself, so nobody has to count them.
    """

    def __init__(self, newest: str, old: str = "") -> None:
        secrets = [newest.encode(), *(one.strip().encode() for one in old.split(",") if one)]
        if any(len(one) < _LEAST_SECRET for one in secrets):
            raise SettingsError(
                f"PHAROS_EVIDENCE_SECRET and each old one need at least {_LEAST_SECRET} bytes"
            )
        self._secrets = {_derive(one, b"pharos evidence number", _NUMBER): one for one in secrets}
        self._newest = next(iter(self._secrets))

    def _company(self, number: bytes, tenant_id: str) -> AESGCM:
        info = b"pharos evidence key\0" + tenant_id.encode()
        return AESGCM(_derive(self._secrets[number], info, 32))

    def wrap(self, key: bytes, tenant_id: str, bound: bytes) -> bytes:
        """Encrypt the key of one evidence, and put the number of the secret in front."""
        return self._newest + seal(self._company(self._newest, tenant_id), key, bound)

    def unwrap(self, wrapped: bytes, tenant_id: str, bound: bytes) -> bytes:
        """Return the key of one evidence."""
        number = wrapped[:_NUMBER]
        if number not in self._secrets:
            raise EvidenceError("The server does not have the secret for this evidence any more.")
        return unseal(self._company(number, tenant_id), wrapped[_NUMBER:], bound)


def seal(key: AESGCM, content: bytes, bound: bytes) -> bytes:
    """Encrypt, and put the random nonce in front."""
    nonce = os.urandom(_NONCE)
    return nonce + key.encrypt(nonce, content, bound)


def unseal(key: AESGCM, sealed: bytes, bound: bytes) -> bytes:
    """Decrypt. It fails when a single bit is different, or when it belongs somewhere else."""
    try:
        return key.decrypt(sealed[:_NONCE], sealed[_NONCE:], bound)
    except (InvalidTag, ValueError):  # it is too short
        raise EvidenceError("This evidence was changed, so it is not shown.") from None


def _bound(tenant_id: str, row: Any) -> bytes:
    """Tie an encrypted text to its place, so that nobody can swap two of them."""
    ids = (tenant_id, row["incident_id"], row["evidence_id"], row["event_id"])
    return json.dumps(["pharos evidence 1", *ids]).encode()


def _name(tenant_id: str, evidence_id: str) -> str:
    return f"evidence/{tenant_id}/{evidence_id}"


def without_secrets(text: str) -> str:
    """Replace passwords and keys. The edge did that already, but this does not trust it."""
    for _ in range(_MAX_PASSES):
        found = _SECRETS.look(Part("/text", "text", text)).found
        if not found:
            return text
        parts, last = [], 0
        for one in sorted(found, key=lambda one: one.start or 0):
            start = one.start or 0
            parts += [text[last:start], _MARK]
            last = start + (one.length or 0)
        text = "".join([*parts, text[last:]])
    return _HIDDEN  # it never settles, so nothing of it is kept


class Evidence:
    """The evidence of all companies. Each call is for one of them."""

    def __init__(self, database: Database, objects: Objects, keys: Keys) -> None:
        self._database, self._objects, self._keys = database, objects, keys

    async def close(self) -> None:
        """Close every connection."""
        await self._objects.close()

    async def asked(self, device: Device, evidence_id: str) -> Any:
        """Return the request that this device has to answer."""
        async with self._database.company(device.tenant_id) as connection:
            row = await connection.fetchrow(
                f"""SELECT evidence_id, incident_id, event_id FROM evidence
                    WHERE tenant_id = $1 AND evidence_id = $2 AND device_id = $3 AND {_WAITS}
                    AND EXISTS (SELECT FROM tenants
                        WHERE tenant_id = $1 AND evidence_hours > 0)""",  # noqa: S608
                device.tenant_id,
                evidence_id,
                device.device_id,
            )
        if row is None:
            raise NotWantedError
        return row

    async def nothing(self, device: Device, row: Any) -> None:
        """Write down that the device does not have it."""
        async with self._database.company(device.tenant_id) as connection:
            done = await connection.fetchval(
                f"""UPDATE evidence SET status = 'not_held'
                    WHERE tenant_id = $1 AND evidence_id = $2 AND device_id = $3 AND {_WAITS}
                    RETURNING 1""",  # noqa: S608
                device.tenant_id,
                row["evidence_id"],
                device.device_id,
            )
        if not done:
            raise NotWantedError

    async def keep(self, device: Device, row: Any, kind: str, text: str, cut: bool) -> None:
        """Encrypt the content and store it.

        The object comes first and the status after it. When something fails in between, the
        status stays wanted, and the next try replaces the object.
        """
        tenant_id, who = device.tenant_id, (device.tenant_id, row["evidence_id"], device.device_id)
        bound, name = _bound(tenant_id, row), _name(tenant_id, row["evidence_id"])
        text = await asyncio.to_thread(without_secrets, text)
        new = self._keys.wrap(AESGCM.generate_key(256), tenant_id, bound)
        async with self._database.company(tenant_id) as connection:
            wrapped = await connection.fetchval(_CLAIM, *who, new)
        if wrapped is None:
            raise NotWantedError
        key = AESGCM(self._keys.unwrap(wrapped, tenant_id, bound))
        content = json.dumps({"kind": kind, "text": text, "cut": cut}, ensure_ascii=False)
        # No connection to the database is held here, because the store can be slow.
        await self._objects.put(name, seal(key, content.encode(), bound))
        async with self._database.company(tenant_id) as connection:
            done = await connection.fetchval(
                f"""UPDATE evidence SET status = 'stored', stored_at = now(),
                        kind = $4, size = $5, cut = $6
                    WHERE tenant_id = $1 AND evidence_id = $2 AND device_id = $3 AND {_WAITS}
                    RETURNING 1""",  # noqa: S608
                *who,
                kind,
                len(text.encode()),
                cut,
            )
            status = done or await connection.fetchval(
                """SELECT status FROM evidence
                   WHERE tenant_id = $1 AND evidence_id = $2 AND device_id = $3""",
                *who,
            )
        if done:
            return
        if status != "stored":  # it was given up meanwhile, so nobody would look for the object
            await self._objects.delete(name)
        raise NotWantedError

    async def read(self, tenant_id: str, row: Any) -> dict[str, Any]:
        """Return kind, text and cut. The caller has written down who reads it, and why."""
        bound = _bound(tenant_id, row)
        key = AESGCM(self._keys.unwrap(row["wrapped_key"], tenant_id, bound))
        sealed = await self._objects.get(_name(tenant_id, row["evidence_id"]))
        if sealed is None:
            raise EvidenceError("This evidence is not in the object store any more.")
        return json.loads(unseal(key, sealed, bound))


class Cleaner:
    """Deletes what is old. It cannot read anything, so it does not get the secret."""

    def __init__(self, database: Database, objects: Objects) -> None:
        self._database, self._objects = database, objects

    async def close(self) -> None:
        """Close every connection."""
        await self._objects.close()

    async def tidy(self) -> None:
        """Give up on silent devices, and delete what is a year old, for all companies."""
        for tenant_id in await self._database.companies_with_old_evidence():
            async with self._database.company(tenant_id) as connection:
                await connection.execute(_SILENT, tenant_id)
                # Without its key nobody can read the content, also while the store is away.
                await connection.execute(_OLD, tenant_id)
            while await self._delete_some(tenant_id) == _AT_ONCE:
                pass

    async def _delete_some(self, tenant_id: str) -> int:
        async with self._database.company(tenant_id) as connection:
            rows = await connection.fetch(_LEFT, tenant_id)
        for row in rows:
            # First the object, then the row. So a row is left when the store is away.
            await self._objects.delete(_name(tenant_id, row["evidence_id"]))
            async with self._database.company(tenant_id) as connection:
                await connection.execute(
                    "DELETE FROM evidence WHERE tenant_id = $1 AND evidence_id = $2"
                    if row["status"] == "deleted"
                    else """UPDATE evidence SET wrapped_key = NULL
                            WHERE tenant_id = $1 AND evidence_id = $2""",
                    tenant_id,
                    row["evidence_id"],
                )
        return len(rows)


def open_evidence(settings: Settings, database: Database) -> Evidence | None:
    """Return the evidence for the API, or None when there is no object store."""
    if not settings.store_url:
        return None
    settings.need("evidence_secret")
    keys = Keys(settings.evidence_secret, settings.evidence_old_secrets)
    return Evidence(database, Objects(settings), keys)


def open_cleaner(settings: Settings, database: Database) -> Cleaner | None:
    """Return what the worker needs, or None when there is no object store."""
    return Cleaner(database, Objects(settings)) if settings.store_url else None


async def keep_tidy(*work: Callable[[], Awaitable[None]], pause: float = 3600.0) -> None:
    """Delete what is old every hour, until this task is cancelled."""
    while True:
        for one in work:
            try:
                await one()
            except StoreError as problem:
                _log.warning("evidence is deleted later: %s", problem)
            except Exception as problem:  # noqa: BLE001 - the worker has to go on
                _log.error("something old is deleted later: %s", type(problem).__name__)
        await asyncio.sleep(pause)
