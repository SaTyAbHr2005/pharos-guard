"""Make Pharos IDs: a prefix, an underscore and a ULID (docs/contracts.md, section 2)."""

import hashlib
import secrets
import time

_ALPHABET = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

LOCAL_TENANT = "ten_local"
LOCAL_USER = "usr_local"


def new_id(prefix: str) -> str:
    """Make a new ID from the current time and the system's random source."""
    return _build(prefix, time.time_ns() // 1_000_000, secrets.token_bytes(10))


def id_from(prefix: str, *parts: str) -> str:
    """Make the ID that always belongs to the same parts, so nobody has to remember it."""
    digest = hashlib.sha256()
    for part in parts:
        data = part.encode()
        digest.update(f"{len(data)}:".encode() + data)
    made = digest.digest()
    return _build(prefix, int.from_bytes(made[:8], "big") >> 16, made[8:18])


def _build(prefix: str, unix_ms: int, random: bytes) -> str:
    value = unix_ms << 80 | int.from_bytes(random, "big")
    return f"{prefix}_" + "".join(_ALPHABET[value >> shift & 31] for shift in range(125, -1, -5))
