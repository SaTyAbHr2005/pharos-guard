"""Check who is calling: a person from a company's login service, or a device."""

import asyncio
import re
import time
from dataclasses import dataclass, field
from typing import Any
from urllib.parse import urlsplit

import httpx
import jwt
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey

from .database import Database
from .ids import is_valid_id, new_id

_ALGORITHMS = ["RS256", "PS256", "ES256", "EdDSA"]
_MAX_TOKEN = 16_000
_MAX_DOCUMENT = 1 << 20
_KEEP_KEYS = 600.0  # seconds
_ASK_AGAIN = 30.0
_ANSWER_TIME = 10.0  # for both answers together
_LEEWAY = 30
_DEVICE_AUDIENCE = "pharos-api"
_DEVICE_TOKEN_TIME = 120
_MAX_NAME = 256
# Pharos gives these to people who never signed in, or who are gone. No login may take one.
_OWN_SUBJECTS = ("vendor:", "gone:")
_MAX_GROUPS = 1000
_DIRECTORY = re.compile(
    r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}/[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}"
)
SECURITY_ROLE = "pharos-security"  # may decide for the group "security"


class NotSignedIn(Exception):  # noqa: N818 - it is an answer and not a failure
    """Nobody knows who is calling."""


class LoginServiceError(RuntimeError):
    """The company's login service does not answer."""


@dataclass(frozen=True)
class Person:
    """A signed-in person."""

    tenant_id: str
    user_id: str
    groups: tuple[str, ...]
    roles: frozenset[str]
    # The program that the login service gave the token to, or nothing when it does not say.
    client: str = ""


@dataclass(frozen=True)
class Device:
    """An enrolled device."""

    tenant_id: str
    device_id: str
    user_id: str
    groups: tuple[str, ...]
    public_key: bytes = field(repr=False)


@dataclass
class _Keys:
    """The public keys of one login service."""

    found: dict[str, jwt.PyJWK] = field(default_factory=dict)
    asked_at: float = float("-inf")
    answered: bool = True  # the last time
    turn: asyncio.Lock = field(default_factory=asyncio.Lock)


class SignIn:
    """Checks tokens. It asks a login service only for its public keys."""

    def __init__(self, database: Database, client: httpx.AsyncClient) -> None:
        self._database = database
        self._client = client
        self._keys: dict[str, _Keys] = {}

    async def person(self, token: str) -> Person:
        """Return the person behind an access token."""
        header, claims = _unverified(token)
        issuer = claims.get("iss")
        if not _is_text(issuer) or header.get("alg") not in _ALGORITHMS:
            raise NotSignedIn
        # Only the address of a known login service is ever opened.
        tenant_id = await self._database.company_of(issuer)
        if tenant_id is None:
            raise NotSignedIn
        async with self._database.company(tenant_id) as connection:
            audience = await connection.fetchval(
                "SELECT audience FROM tenants WHERE tenant_id = $1", tenant_id
            )
        key = await self._key(issuer, header.get("kid"))
        try:
            claims = jwt.decode(
                token,
                key,
                algorithms=_ALGORITHMS,
                audience=audience,
                issuer=issuer,
                leeway=_LEEWAY,
                options={"require": ["exp", "iat", "sub", "aud", "iss"]},
            )
        except (jwt.PyJWTError, TypeError, ValueError):
            raise NotSignedIn from None
        return await self._remember(tenant_id, claims)

    async def device(self, token: str) -> Device:
        """Return the device that made this token."""
        _, claims = _unverified(token)
        tenant_id, device_id = _device_name(claims.get("iss"))
        found = await self._find_device(tenant_id, device_id)
        try:
            claims = jwt.decode(
                token,
                Ed25519PublicKey.from_public_bytes(found.public_key),
                algorithms=["EdDSA"],
                audience=_DEVICE_AUDIENCE,
                leeway=_LEEWAY,
                options={"require": ["exp", "iat", "aud", "iss"]},
            )
        except (jwt.PyJWTError, TypeError, ValueError):
            raise NotSignedIn from None
        times = (claims["iat"], claims["exp"])
        if not all(type(one) is int for one in times) or times[1] - times[0] > _DEVICE_TOKEN_TIME:
            raise NotSignedIn
        return found

    async def _find_device(self, tenant_id: str, device_id: str) -> Device:
        async with self._database.company(tenant_id) as connection:
            row = await connection.fetchrow(
                """SELECT device.user_id, device.public_key, person.groups
                   FROM devices AS device JOIN users AS person USING (tenant_id, user_id)
                   WHERE device.tenant_id = $1 AND device.device_id = $2
                   AND device.revoked_at IS NULL AND device.kind = 'edge'""",
                tenant_id,
                device_id,
            )
        if row is None:
            raise NotSignedIn
        groups = tuple(row["groups"])
        return Device(tenant_id, device_id, row["user_id"], groups, row["public_key"])

    async def _remember(self, tenant_id: str, claims: dict[str, Any]) -> Person:
        groups = sorted(_names(claims.get("groups")))
        roles = frozenset(_names(claims.get("roles")))
        name, email = _text(claims.get("name")), _text(claims.get("email"))
        if claims.get("email_verified") is False:
            # Somebody can have written the address of a colleague into the own profile. The
            # accounts at a vendor are joined by it.
            email = ""
        directory = _directory(claims)
        subject = claims["sub"]
        if not _is_text(subject) or subject.startswith(_OWN_SUBJECTS):
            raise NotSignedIn
        async with self._database.company(tenant_id) as connection:
            await connection.execute(
                # Slack needs to know how old the groups are. One hour is exact enough for
                # that, so not every request has to write.
                """INSERT INTO users (tenant_id, user_id, subject, name, email, groups,
                       security_role, directory_id, groups_seen_at)
                   VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
                   ON CONFLICT (tenant_id, subject) DO UPDATE
                   SET name = excluded.name, email = excluded.email, groups = excluded.groups,
                       security_role = excluded.security_role,
                       directory_id = excluded.directory_id,
                       groups_seen_at = excluded.groups_seen_at
                   WHERE (users.name, users.email, users.groups, users.security_role,
                           users.directory_id)
                       IS DISTINCT FROM (excluded.name, excluded.email, excluded.groups,
                           excluded.security_role, excluded.directory_id)
                       OR users.groups_seen_at IS NULL
                       OR users.groups_seen_at < now() - interval '1 hour'""",
                tenant_id,
                new_id("usr"),
                subject,
                name,
                email,
                groups,
                SECURITY_ROLE in roles,
                directory,
            )
            user_id = await connection.fetchval(
                "SELECT user_id FROM users WHERE tenant_id = $1 AND subject = $2",
                tenant_id,
                subject,
            )
        return Person(tenant_id, user_id, tuple(groups), roles, _client(claims))

    async def _key(self, issuer: str, name: Any) -> jwt.PyJWK:
        if not isinstance(name, str):
            raise NotSignedIn
        keys = self._keys.setdefault(issuer, _Keys())
        # A key that is known and not old never waits for the login service.
        if name in keys.found and time.monotonic() - keys.asked_at <= _KEEP_KEYS:
            return keys.found[name]
        async with keys.turn:  # many callers at once ask only one time
            age = time.monotonic() - keys.asked_at
            # An unknown name can be a new key. But callers must not make us ask all the time.
            wanted = age > _KEEP_KEYS or name not in keys.found or not keys.answered
            if wanted and age > _ASK_AGAIN:
                keys.asked_at = time.monotonic()
                try:
                    async with asyncio.timeout(_ANSWER_TIME):
                        keys.found = await self._ask(issuer)
                    keys.answered = True
                except (LoginServiceError, TimeoutError):
                    keys.answered = False  # the keys from before still count
        if name in keys.found:
            return keys.found[name]
        if not keys.answered:
            raise LoginServiceError("the login service did not answer the last time")
        raise NotSignedIn

    async def _ask(self, issuer: str) -> dict[str, jwt.PyJWK]:
        about = await self._document(issuer.rstrip("/") + "/.well-known/openid-configuration")
        if about.get("issuer") != issuer:
            raise LoginServiceError("the login service has another name")
        found = {}
        for one in (await self._document(about.get("jwks_uri"))).get("keys", []):
            if not isinstance(one, dict) or one.get("use", "sig") != "sig":
                continue
            try:
                key = jwt.PyJWK(one)
            except (jwt.PyJWTError, ValueError, TypeError):
                continue  # a kind of key that nobody needs here
            if key.key_id and key.algorithm_name in _ALGORITHMS:
                found[key.key_id] = key
        return found

    async def _document(self, address: Any) -> dict[str, Any]:
        if not isinstance(address, str) or not is_safe(address):
            raise LoginServiceError("the address of the login service is not safe")
        try:
            async with self._client.stream("GET", address) as answer:
                data = b""
                async for part in answer.aiter_bytes():
                    data += part
                    if len(data) > _MAX_DOCUMENT:
                        raise LoginServiceError("the answer of the login service is too large")
                if answer.status_code != httpx.codes.OK:
                    raise LoginServiceError(f"the login service answered {answer.status_code}")
            value = httpx.Response(200, content=data).json()
        except httpx.HTTPError as problem:
            raise LoginServiceError(f"no answer: {type(problem).__name__}") from None
        except ValueError:
            raise LoginServiceError("the answer is not JSON") from None
        if not isinstance(value, dict):
            raise LoginServiceError("the answer is not an object")
        return value


def _client(claims: dict[str, Any]) -> str:
    """Return the program that got the token. Login services use different names for it."""
    said = {claims[name] for name in ("azp", "client_id", "appid") if _is_text(claims.get(name))}
    return said.pop() if len(said) == 1 else ""  # two different answers are no answer


def is_safe(address: str) -> bool:
    """Say whether nobody on the way can change what comes from this address."""
    try:
        parts = urlsplit(address)
        host = parts.hostname
    except ValueError:
        return False
    if parts.username is not None or not host:
        return False
    return parts.scheme == "https" or (
        parts.scheme == "http" and host in ("127.0.0.1", "::1", "localhost")
    )


def _device_name(value: Any) -> tuple[str, str]:
    """Split <company ID>/<device ID>."""
    parts = value.split("/") if isinstance(value, str) else []
    if len(parts) != 2 or not is_valid_id(parts[0]) or not is_valid_id(parts[1]):
        raise NotSignedIn
    if not parts[0].startswith("ten_") or not parts[1].startswith("dev_"):
        raise NotSignedIn
    return parts[0], parts[1]


def _unverified(token: str) -> tuple[dict[str, Any], dict[str, Any]]:
    if len(token) > _MAX_TOKEN:
        raise NotSignedIn
    try:
        found = jwt.decode_complete(token, options={"verify_signature": False})
    except (jwt.PyJWTError, ValueError, RecursionError):
        raise NotSignedIn from None
    return found["header"], found["payload"]


def _names(value: Any) -> set[str]:
    if not isinstance(value, list):
        return set()
    names = [one for one in value if _is_text(one)]
    return set(names[:_MAX_GROUPS])


def _is_text(value: Any) -> bool:
    """Say whether this is a name that the database can keep."""
    if not isinstance(value, str) or not 0 < len(value) <= _MAX_NAME or "\0" in value:
        return False
    try:
        value.encode()  # fails for half a character
    except UnicodeEncodeError:
        return False
    return True


def _text(value: Any) -> str:
    if not isinstance(value, str):
        return ""
    return value.encode("utf-8", "ignore").decode().replace("\0", "")[:_MAX_NAME]


def _directory(claims: dict[str, Any]) -> str:
    """Return who this is in the directory of Microsoft, or an empty text."""
    found = f"{claims.get('tid')}/{claims.get('oid')}".lower()
    return found if _DIRECTORY.fullmatch(found) else ""
