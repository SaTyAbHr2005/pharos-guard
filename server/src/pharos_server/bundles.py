"""Read, check, sign and store bundles. The API and the operator commands share this.

See docs/contracts.md sections 12 and 14. The newest bundle is the truth about the policies. Its
signature is checked before its content is used, so that a changed row of the database never
gets a new signature.
"""

import asyncio
import hashlib
import json
from collections import OrderedDict
from dataclasses import dataclass, field
from datetime import UTC, datetime
from typing import Any

import httpx

from .contracts import Bundle, ContractError, Settings, decode, encode, from_value
from .envelopes import BUNDLE, EnvelopeError, ServerKeys, open_envelope, public_key

_TIME = 30.0  # seconds for one question
_MOST_KEPT = 16  # answers about sets of policies
_MOST_PROBLEMS = 100
_MAX_PROBLEM = 300  # characters

# Whoever publishes for a company takes this turn until the end of the transaction. The API
# may not lock the row of the company.
_TURN = "hashtextextended('bundles/' || $1::text, 23)"
WAIT_FOR_TURN = f"SELECT pg_advisory_xact_lock({_TURN})"
TRY_TURN = f"SELECT pg_try_advisory_xact_lock({_TURN})"


class DecisionError(RuntimeError):
    """pharos-decision does not answer, or not as it should."""


class RefusedError(DecisionError):
    """pharos-decision is there, but it does not take this. Asking again does not help."""


class PoliciesRefusedError(ValueError):
    """pharos-decision cannot use these policies. The reasons quote them, so never log this."""

    def __init__(self, problems: list[str]) -> None:
        self.problems = [one[:_MAX_PROBLEM] for one in problems[:_MOST_PROBLEMS]]
        super().__init__("these policies cannot be used:\n" + "\n".join(problems))


class BundleError(RuntimeError):
    """A stored bundle is not one that this server has signed."""


@dataclass(frozen=True)
class PolicySet:
    """The content of one bundle, after its signature was checked."""

    version: int
    published_at: datetime
    policies: list[dict[str, str]]  # id, mode and cedar
    settings: Settings
    payload: bytes = field(repr=False)


class Engine:
    """Asks pharos-decision. Only the engine that uses a policy can say that it is right."""

    def __init__(self, url: str, token: str, transport: Any = None) -> None:
        self._client = httpx.AsyncClient(
            base_url=url.rstrip("/"),
            headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json"},
            timeout=_TIME,
            trust_env=False,
            transport=transport,
        )
        self._known: OrderedDict[bytes, dict[str, dict[str, Any]]] = OrderedDict()

    async def close(self) -> None:
        """Close every connection."""
        await self._client.aclose()

    async def check(self, payload: bytes) -> list[dict[str, Any]]:
        """Return what the policies of this bundle say to people, or why it cannot be used."""
        found = await self._ask("POST", "/v1/bundles/check", payload)
        try:
            problems, policies = found["problems"], found["policies"]
        except (KeyError, TypeError):
            raise DecisionError("pharos-decision answered something else") from None
        if problems:
            raise PoliciesRefusedError(problems)
        return policies

    async def words(self, payload: bytes) -> dict[str, dict[str, Any]]:
        """Return the same by policy, for a page. A bundle never changes, so the answer stays.
        Never use this to publish."""
        name = hashlib.sha256(payload).digest()
        if name not in self._known:
            self._known[name] = {one["id"]: one for one in await self.check(payload)}
            while len(self._known) > _MOST_KEPT:
                self._known.popitem(last=False)
        self._known.move_to_end(name)
        return self._known[name]

    async def built_in(self) -> list[dict[str, str]]:
        """Return the policies that come with Pharos."""
        found = await self._ask("GET", "/v1/policies/built-in")
        try:
            return found["policies"]
        except (KeyError, TypeError):
            raise DecisionError("pharos-decision answered something else") from None

    async def decide_again(self, body: bytes) -> dict[str, Any]:
        """Decide recorded questions with two sets of policies."""
        return await self._ask("POST", "/v1/decide-again", body)

    async def read_history(self, vendor: str, body: bytes) -> tuple[list[dict[str, Any]], int]:
        """Turn messages from the records of a vendor into events, without their numbers. Return
        also how many things the detectors could not look at."""
        found = await self._ask("POST", f"/v1/{vendor}/history", body)
        try:
            events, unchecked = found["events"], int(found.get("unchecked", 0))
        except (KeyError, TypeError, ValueError):
            events, unchecked = None, 0
        if not isinstance(events, list) or not all(isinstance(one, dict) for one in events):
            raise DecisionError("pharos-decision answered something else")
        return events, unchecked

    async def _ask(self, method: str, path: str, content: bytes | None = None) -> Any:
        try:
            answer = await self._client.request(method, path, content=content)
            status = answer.status_code
            found = answer.json() if status == httpx.codes.OK else None
        except (httpx.HTTPError, ValueError) as problem:
            text = f"pharos-decision does not answer: {type(problem).__name__}"
            raise DecisionError(text) from None
        if status in (400, 413, 422):
            raise RefusedError(f"pharos-decision answered {status}")
        if status != httpx.codes.OK:
            raise DecisionError(f"pharos-decision answered {status}")
        return found


def build(
    keys: ServerKeys,
    tenant_id: str,
    version: int,
    policies: list[dict[str, str]],
    settings: Settings,
    created_at: datetime | None = None,
) -> bytes:
    """Return the payload of a new bundle. A ContractError says which rule it breaks."""
    labels = [one.label_id for one in settings.sensitivity_labels]
    if len(labels) != len(set(labels)):  # pharos-decision refuses this as well
        raise ContractError("settings: a label_id is there twice in sensitivity_labels")
    created = (created_at or datetime.now(UTC)).astimezone(UTC)
    value = {
        "schema_version": "1.2",
        "tenant_id": tenant_id,
        "bundle_version": version,
        "created_at": created.strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z",
        "signing_keys": keys.public(),
        "policies": policies,
        "settings": settings,
    }
    payload = encode(from_value(Bundle, value))
    decode(Bundle, payload)
    return payload


async def newest_version(connection: Any, tenant_id: str) -> int | None:
    """Return the number of the newest bundle."""
    return await connection.fetchval(
        "SELECT max(bundle_version) FROM bundles WHERE tenant_id = $1", tenant_id
    )


async def read(
    connection: Any, keys: ServerKeys, tenant_id: str, version: int | None = None
) -> PolicySet | None:
    """Return a bundle that this server has signed, the newest one when no number is given."""
    row = await connection.fetchrow(
        """SELECT bundle_version, created_at, envelope FROM bundles
           WHERE tenant_id = $1 AND ($2::bigint IS NULL OR bundle_version = $2)
           ORDER BY bundle_version DESC LIMIT 1""",
        tenant_id,
        version,
    )
    return await asyncio.to_thread(_open, row, keys, tenant_id) if row else None


def _open(row: Any, keys: ServerKeys, tenant_id: str) -> PolicySet:
    try:
        known = [public_key(one) for one in keys.public()]
        payload = open_envelope(row["envelope"].encode()).verify(BUNDLE, known)
        bundle = decode(Bundle, payload)
    except (EnvelopeError, ContractError) as problem:
        raise BundleError(f"bundle {row['bundle_version']} of {tenant_id}: {problem}") from None
    # A real bundle in the place of another one is wrong, too.
    if (bundle.tenant_id, bundle.bundle_version) != (tenant_id, row["bundle_version"]):
        raise BundleError(f"bundle {row['bundle_version']} of {tenant_id} is another one")
    policies = [one.model_dump() for one in bundle.policies]
    return PolicySet(row["bundle_version"], row["created_at"], policies, bundle.settings, payload)


@dataclass(frozen=True)
class Facts:
    """Two things about a bundle, for lists. count is None when it cannot be read."""

    count: int | None
    silent: frozenset[str]


_facts: dict[tuple[str, int], Facts] = {}  # a bundle never changes


async def facts(connection: Any, tenant_id: str, version: int) -> Facts:
    """Return how many policies a bundle has, and which are silent. This is only shown. An old
    bundle can have the signature of a key that is gone, so nobody checks it here."""
    if (tenant_id, version) not in _facts:
        envelope = await connection.fetchval(
            "SELECT envelope FROM bundles WHERE tenant_id = $1 AND bundle_version = $2",
            tenant_id,
            version,
        )
        _facts[tenant_id, version] = await asyncio.to_thread(_read_facts, envelope)
    return _facts[tenant_id, version]


def _read_facts(envelope: str) -> Facts:
    try:
        payload = json.loads(open_envelope(envelope.encode()).unverified_payload())
        silent = frozenset(one["id"] for one in payload["policies"] if one["mode"] == "silent")
        return Facts(len(payload["policies"]), silent)
    except (EnvelopeError, ValueError, KeyError, TypeError, RecursionError):
        return Facts(None, frozenset())


async def store(
    connection: Any,
    keys: ServerKeys,
    tenant_id: str,
    version: int,
    payload: bytes,
    words: list[dict[str, Any]],
) -> None:
    """Sign and keep a bundle that pharos-decision has checked, with what it says to people."""
    await connection.execute(
        "INSERT INTO bundles (tenant_id, bundle_version, envelope) VALUES ($1, $2, $3)",
        tenant_id,
        version,
        keys.sign_bundle(payload).decode("ascii"),
    )
    await connection.executemany(
        """INSERT INTO policy_words (tenant_id, policy_id, title, what, why, next)
           VALUES ($1, $2, $3, $4, $5, $6)
           ON CONFLICT (tenant_id, policy_id) DO UPDATE SET title = excluded.title,
               what = excluded.what, why = excluded.why, next = excluded.next""",
        [
            (tenant_id, *(one[name] for name in ("id", "title", "what", "why", "next")))
            for one in words
        ],
    )
