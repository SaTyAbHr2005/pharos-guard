"""Which Slack account belongs to which person."""

import hashlib
import secrets
from datetime import datetime
from typing import Any, Literal

from ..signin import SECURITY_ROLE, Person
from .message import clean

_ALPHABET = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"  # as in an ID: no I, L, O or U
_LENGTH = 12  # 60 random bits
_ALIKE = str.maketrans({"O": "0", "I": "1", "L": "1", "-": None, " ": None})
MOST_WRONG = 5  # codes in an hour, for each Slack account


class SignInAgainError(RuntimeError):
    """Nobody knows whether the groups of this person are still right."""


async def account(connection: Any, person: Person) -> Any:
    """Return the name and the time of the connected account, or nothing."""
    return await connection.fetchrow(
        """SELECT name, connected_at FROM chat_accounts WHERE tenant_id = $1 AND user_id = $2""",
        person.tenant_id,
        person.user_id,
    )


async def new_code(connection: Any, person: Person) -> tuple[str, datetime]:
    """Make a code for this person. The one before does not count any more."""
    code = "".join(secrets.choice(_ALPHABET) for _ in range(_LENGTH))
    ends = await connection.fetchval(
        """INSERT INTO chat_codes (tenant_id, user_id, code_hash, expires_at)
           VALUES ($1, $2, $3, now() + interval '10 minutes')
           ON CONFLICT (tenant_id, user_id) DO UPDATE
           SET code_hash = excluded.code_hash, expires_at = excluded.expires_at
           RETURNING expires_at""",
        person.tenant_id,
        person.user_id,
        _hash(person.tenant_id, code),
    )
    return "-".join(code[at : at + 4] for at in range(0, _LENGTH, 4)), ends


async def remove(connection: Any, person: Person) -> None:
    """Forget the account and an open code."""
    who = (person.tenant_id, person.user_id)
    await connection.execute("DELETE FROM chat_codes WHERE tenant_id = $1 AND user_id = $2", *who)
    gone = await connection.fetchrow(
        """DELETE FROM chat_accounts WHERE tenant_id = $1 AND user_id = $2
           RETURNING team_id, slack_user_id""",
        *who,
    )
    if gone:
        account_name = (gone["team_id"], gone["slack_user_id"])
        await _write_down(connection, *who, "disconnect_chat", *account_name)


async def connect(
    connection: Any, tenant_id: str, team_id: str, slack_user_id: str, name: Any, code: str
) -> Literal["connected", "wrong", "too_many", "taken"]:
    """Connect a Slack account with the person who got this code.

    A wrong code has to be counted, so it is an answer and no error.
    """
    slack = (tenant_id, team_id, slack_user_id)
    await connection.execute(
        """INSERT INTO chat_accounts (tenant_id, team_id, slack_user_id)
           VALUES ($1, $2, $3) ON CONFLICT DO NOTHING""",
        *slack,
    )
    # The lock makes many tries at once wait for each other.
    row = await connection.fetchrow(
        """SELECT user_id, CASE WHEN wrong_at > now() - interval '1 hour' THEN wrong_codes ELSE 0
               END AS wrong
           FROM chat_accounts WHERE tenant_id = $1 AND team_id = $2 AND slack_user_id = $3
           FOR UPDATE""",
        *slack,
    )
    if row["user_id"] is not None:
        return "taken"
    if row["wrong"] >= MOST_WRONG:
        return "too_many"
    user_id = await connection.fetchval(
        """DELETE FROM chat_codes WHERE tenant_id = $1 AND code_hash = $2 AND expires_at > now()
           RETURNING user_id""",
        tenant_id,
        _hash(tenant_id, code),
    )
    if user_id is None:
        await connection.execute(
            """UPDATE chat_accounts SET wrong_codes = $4, wrong_at = now()
               WHERE tenant_id = $1 AND team_id = $2 AND slack_user_id = $3""",
            *slack,
            row["wrong"] + 1,
        )
        return "wrong"
    # A person has one account. The new one takes the place of the old one.
    await connection.execute(
        "DELETE FROM chat_accounts WHERE tenant_id = $1 AND user_id = $2", tenant_id, user_id
    )
    await connection.execute(
        """UPDATE chat_accounts SET user_id = $4, name = $5, connected_at = now(),
               wrong_codes = 0, wrong_at = NULL
           WHERE tenant_id = $1 AND team_id = $2 AND slack_user_id = $3""",
        *slack,
        user_id,
        clean(name, 80) or slack_user_id,
    )
    await _write_down(connection, tenant_id, user_id, "connect_chat", team_id, slack_user_id)
    return "connected"


async def name_of(connection: Any, tenant_id: str, team_id: str, slack_user_id: str) -> str:
    """Return the name of the person with this account, or an empty text."""
    name = await connection.fetchval(
        """SELECT person.name FROM chat_accounts JOIN users AS person USING (tenant_id, user_id)
           WHERE tenant_id = $1 AND team_id = $2 AND slack_user_id = $3""",
        tenant_id,
        team_id,
        slack_user_id,
    )
    return clean(name, 100)


async def person_of(
    connection: Any, tenant_id: str, team_id: str, slack_user_id: str
) -> Person | None:
    """Return the person with this account, with the groups of the last sign-in."""
    row = await connection.fetchrow(
        """SELECT user_id, person.groups, person.security_role,
               COALESCE(person.groups_seen_at > now() - interval '7 days', false) AS fresh
           FROM chat_accounts JOIN users AS person USING (tenant_id, user_id)
           WHERE tenant_id = $1 AND team_id = $2 AND slack_user_id = $3""",
        tenant_id,
        team_id,
        slack_user_id,
    )
    if row is None:
        return None
    if not row["fresh"]:
        raise SignInAgainError
    roles = frozenset({SECURITY_ROLE} if row["security_role"] else ())
    return Person(tenant_id, row["user_id"], tuple(row["groups"]), roles)


def _hash(tenant_id: str, code: str) -> bytes:
    plain = code.upper().translate(_ALIKE)
    return hashlib.sha256(f"{tenant_id}/{plain}".encode("utf-8", "replace")).digest()


async def _write_down(
    connection: Any, tenant_id: str, user_id: str, action: str, team_id: str, slack_user_id: str
) -> None:
    await connection.execute(
        "INSERT INTO access_log (tenant_id, user_id, action, reason) VALUES ($1, $2, $3, $4)",
        tenant_id,
        user_id,
        action,
        f"Slack account {slack_user_id} of {team_id}",
    )
