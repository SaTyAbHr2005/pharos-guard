"""Make and check Pharos IDs: a prefix, an underscore and a ULID.

The format is defined in docs/contracts.md section 2.
"""

import re
import secrets
import time

_ALPHABET = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"  # Crockford base 32: no I, L, O or U
_MAX_UNIX_MS = 2**48 - 1

PREFIXES = (
    "ten",
    "usr",
    "dev",
    "ses",
    "act",
    "ver",
    "evt",
    "fnd",
    "apr",
    "inc",
    "evd",
    "rep",
    "stp",
    "ers",
    "chg",
)

# The fixed IDs of standalone mode.
LOCAL_TENANT = "ten_local"
LOCAL_USER = "usr_local"

# The first character is at most 7, because 26 characters could otherwise hold more than 128 bits.
_PATTERN = re.compile(rf"(?:{'|'.join(PREFIXES)})_[0-7][0-9A-HJKMNP-TV-Z]{{25}}")


def new_id(prefix: str) -> str:
    """Make a new ID from the current time and the system's random source."""
    return _build(prefix, time.time_ns() // 1_000_000, secrets.token_bytes(10))


def is_valid_id(value: str) -> bool:
    """Say whether the value is a well-formed Pharos ID."""
    return value in (LOCAL_TENANT, LOCAL_USER) or _PATTERN.fullmatch(value) is not None


def _build(prefix: str, unix_ms: int, random: bytes) -> str:
    if prefix not in PREFIXES:
        raise ValueError(f"unknown ID prefix {prefix!r}")
    if not 0 <= unix_ms <= _MAX_UNIX_MS:
        raise ValueError(f"time {unix_ms} does not fit in an ID")
    if len(random) != 10:
        raise ValueError("an ID needs exactly 10 random bytes")
    value = unix_ms << 80 | int.from_bytes(random, "big")
    return f"{prefix}_" + "".join(_ALPHABET[value >> shift & 31] for shift in range(125, -1, -5))
