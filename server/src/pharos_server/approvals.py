"""Approvals: one yes for one exact action, once. See docs/contracts.md, sections 9 and 14.

Every function works inside of `async with database.company(...) as connection`, which is
one transaction. The time is always the time of the database, at the start of the query.
"""

import asyncio
import json
import re
from collections.abc import Iterable
from datetime import datetime
from typing import Any, Literal

from pydantic import BaseModel, ConfigDict

from .accesslog import write_down, write_list
from .api.callers import SECURITY, write_time
from .contracts import Approval, Effects, EventTool, Hours, Labels, Message, Name
from .envelopes import open_envelope
from .notes import clean_note
from .signin import Device, Person

MOST_OPEN = 20  # requests of one person that wait at the same time
MOST_NEW = 200  # requests of one person in 24 hours
APPROVAL_KEPT = "requested_at > statement_timestamp() - interval '400 days'"
Box = Literal["to_decide", "mine", "decided"]
SELF = ["self"]

# What could make a text look different from what it is: control characters except tab and
# new line, signs that change the reading direction, and signs without a width.
_STRANGE = re.compile(
    "[\x00-\x08\x0b-\x1f\x7f-\x9f\u061c\u200b\u200e\u200f\u2028-\u202e\u2060\u2066-\u2069\ufeff]"
)

_ANSWER = "approval_id, status, approvers, expires_at"

# In every query below, $2 is the person who looks and $3 are the groups of this person.
_FOR_MY_GROUP = """(approval.approvers <> ARRAY['self'] AND approval.requested_by <> $2
    AND approval.approvers && $3::text[])"""
_MAY_DECIDE = """(approval.status = 'pending' AND approval.expires_at > statement_timestamp() AND (
    (approval.approvers = ARRAY['self'] AND approval.requested_by = $2)
    OR (approval.approvers <> ARRAY['self'] AND approval.requested_by <> $2 AND EXISTS (
        SELECT 1 FROM unnest(approval.approvers) AS needed
        WHERE needed = ANY ($3::text[]) AND NOT EXISTS (
            SELECT 1 FROM approval_decisions AS done
            WHERE done.tenant_id = approval.tenant_id
            AND done.approval_id = approval.approval_id AND done.approver = needed)))))"""
_IS_SHOWN = f"(approval.requested_by = $2 OR {_FOR_MY_GROUP}) AND approval.{APPROVAL_KEPT}"
_BOXES: dict[Box, str] = {
    "to_decide": _MAY_DECIDE,
    "mine": "approval.requested_by = $2",
    "decided": """EXISTS (SELECT 1 FROM approval_decisions AS own
        WHERE own.tenant_id = approval.tenant_id
        AND own.approval_id = approval.approval_id AND own.user_id = $2)""",
}
_SELECT = f"""SELECT approval.approval_id, approval.requested_by, person.name, approval.session_id,
        approval.action_id, approval.summary, approval.context, approval.policy_ids,
        approval.approvers,
        approval.requested_at, approval.expires_at, approval.used_at,
        CASE WHEN approval.status IN ('pending', 'approved')
            AND approval.expires_at <= statement_timestamp()
            THEN 'expired' ELSE approval.status END AS status,
        {_MAY_DECIDE} AS may_decide
    FROM approvals AS approval JOIN users AS person
        ON person.tenant_id = approval.tenant_id AND person.user_id = approval.requested_by
    WHERE approval.tenant_id = $1 AND {_IS_SHOWN}"""  # noqa: S608


class ApprovalNotThereError(LookupError):
    """There is no such request, or this person has no right to know about it."""


class ApprovalClosedError(RuntimeError):
    """There is nothing left that this person could decide."""


class TooManyApprovalsError(RuntimeError):
    """This person has too many open or new requests."""


class ApprovalIdTakenError(ValueError):
    """Another request has this ID."""


class SameActionError(ValueError):
    """Two of the requests are about the same action."""


class Context(BaseModel):
    """What the people who decide see. It holds no input and no content of files."""

    model_config = ConfigDict(strict=True, frozen=True, extra="ignore", allow_inf_nan=False)

    agent: Name
    tool: EventTool
    effects: Effects
    labels: Labels
    message: Message


class _BundleHours(BaseModel):
    model_config = ConfigDict(strict=True, extra="ignore")

    approval_request_hours: Hours = 24
    approval_use_hours: Hours = 8


def is_plain(text: str) -> bool:
    """Say whether everything in this text can be seen."""
    return _STRANGE.search(text) is None


def show_strange(value: Any) -> Any:
    """Put a sign that can be seen in the place of each one that could deceive.

    It is not taken out, because the one who decides should see that something was there.
    """
    if isinstance(value, str):
        return _STRANGE.sub("\ufffd", value)
    if isinstance(value, dict):
        return {name: show_strange(one) for name, one in value.items()}
    if isinstance(value, list):
        return [show_strange(one) for one in value]
    return value


# What a device asks


async def ask(
    connection: Any, device: Device, wanted: Approval, context: Context, use: bool = True
) -> Any:
    """Use an approval of this device once, or find or store the request.

    Return approval_id, status, approvers and expires_at. The status is `used`, `pending`
    or `rejected`. Only without use it can be `approved`, and then nothing was used.
    """
    who = (device.tenant_id, device.user_id)
    # All requests of one person wait for each other here, until the transaction ends. The
    # queries after it see everything that the one before has stored. So two requests never
    # both find nothing, and they cannot pass a limit together.
    await connection.execute("SELECT pg_advisory_xact_lock(hashtextextended($1, 6))", "/".join(who))
    # A no counts on every device of the person, also when another device has asked for the
    # same action in the meantime. So it is looked for first.
    refused = await connection.fetchrow(
        f"""SELECT {_ANSWER} FROM approvals
            WHERE tenant_id = $1 AND requested_by = $2 AND action_hash = $3
            AND status = 'rejected' AND expires_at > statement_timestamp()
            ORDER BY requested_at DESC, approval_id DESC LIMIT 1""",  # noqa: S608
        *who,
        wanted.action_hash,
    )
    if refused:
        return refused
    # Only the device that asked can use an approval. The lock on the row makes a decision at
    # the same moment come before or after.
    newest = await connection.fetchval(
        """SELECT approval_id FROM approvals
           WHERE tenant_id = $1 AND requested_by = $2 AND action_hash = $3
           AND device_id = $4
           ORDER BY requested_at DESC, approval_id DESC LIMIT 1 FOR UPDATE""",
        *who,
        wanted.action_hash,
        device.device_id,
    )
    if newest:
        # This one step decides who gets the approval. PostgreSQL lets only one transaction
        # change a row, and the next one looks at the condition again. By then the status
        # is `used`, so it changes nothing and gets no row.
        ready = """WHERE tenant_id = $1 AND requested_by = $2 AND action_hash = $3
            AND device_id = $4 AND approval_id = $5 AND status = 'approved'
            AND expires_at > statement_timestamp()"""
        change = f"""UPDATE approvals SET status = 'used', used_at = statement_timestamp()
            {ready} RETURNING {_ANSWER}"""  # noqa: S608
        used = await connection.fetchrow(
            change if use else f"SELECT {_ANSWER} FROM approvals {ready}",  # noqa: S608
            *who,
            wanted.action_hash,
            device.device_id,
            newest,
        )
        if used:
            return used
        waiting = await connection.fetchrow(
            f"""SELECT {_ANSWER} FROM approvals
                WHERE tenant_id = $1 AND approval_id = $2 AND status IN ('pending', 'rejected')
                AND expires_at > statement_timestamp()""",  # noqa: S608
            device.tenant_id,
            newest,
        )
        if waiting:
            return waiting
    return await _store(connection, device, wanted, context)


async def ask_all(
    connection: Any, device: Device, wanted: list[tuple[Approval, Context]]
) -> list[Any]:
    """Do the same for the calls that run together or not at all. All approvals are used, or none.

    When one is missing, the approved ones keep the status `approved`.
    """
    if len({one.action_hash for one, _ in wanted}) < len(wanted):
        raise SameActionError  # one yes is for one run
    rows = [await ask(connection, device, *one, use=False) for one in wanted]
    if any(row["status"] != "approved" for row in rows):
        return rows
    # The first look has locked the rows, so only the time can have changed.
    rows = [await ask(connection, device, *one) for one in wanted]
    if any(row["status"] != "used" for row in rows):
        raise ApprovalClosedError  # the transaction takes back what was used
    return rows


async def _store(connection: Any, device: Device, wanted: Approval, context: Context) -> Any:
    made = await connection.fetchrow(
        # A request waits for 168 hours at most, so an older one cannot be open.
        """SELECT count(*) FILTER (WHERE status = 'pending'
                   AND expires_at > statement_timestamp()) AS open,
               count(*) FILTER (WHERE requested_at
                   > statement_timestamp() - interval '24 hours') AS new
           FROM approvals WHERE tenant_id = $1 AND requested_by = $2
           AND requested_at > statement_timestamp() - interval '8 days'
           -- A vendor and the own computers must not take each other's places.
           AND device_id IN (SELECT device_id FROM devices WHERE tenant_id = $1 AND kind = (
               SELECT kind FROM devices WHERE tenant_id = $1 AND device_id = $3))""",
        device.tenant_id,
        device.user_id,
        device.device_id,
    )
    if made["open"] >= MOST_OPEN or made["new"] >= MOST_NEW:
        raise TooManyApprovalsError
    hours = await _hours(connection, device.tenant_id)
    row = await connection.fetchrow(
        f"""INSERT INTO approvals (tenant_id, approval_id, requested_by, device_id, session_id,
                action_id, action_hash, summary, context, policy_ids, approvers,
                requested_at, expires_at)
            VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10, $11, statement_timestamp(),
                statement_timestamp() + $12::integer * interval '1 hour')
            ON CONFLICT (tenant_id, approval_id) DO NOTHING
            RETURNING {_ANSWER}""",  # noqa: S608
        device.tenant_id,
        wanted.approval_id,
        device.user_id,
        device.device_id,
        wanted.session_id,
        wanted.action_id,
        wanted.action_hash,
        show_strange(wanted.summary),
        json.dumps(show_strange(context.model_dump()), ensure_ascii=False),
        wanted.policy_ids,
        wanted.approvers,
        hours.approval_request_hours,
    )
    if row is None:
        raise ApprovalIdTakenError
    await _tell(connection, device.tenant_id, wanted.approval_id, wanted.approvers, "requested")
    return row


async def _tell(
    connection: Any, tenant_id: str, approval_id: str, approvers: list[str], kind: str
) -> None:
    """Leave a line for each group. The chat worker sends it."""
    if approvers == SELF:
        return
    await connection.execute(
        """INSERT INTO approval_news (tenant_id, approval_id, approver, kind)
           SELECT $1::text, $2::text, approver, $3::text FROM unnest($4::text[]) AS approver""",
        tenant_id,
        approval_id,
        kind,
        approvers,
    )


_known_hours: dict[str, tuple[int, _BundleHours]] = {}  # by company, with the bundle version


async def _hours(connection: Any, tenant_id: str) -> _BundleHours:
    """Return how long a request and an approval live, from the newest bundle."""
    version = await connection.fetchval(
        "SELECT max(bundle_version) FROM bundles WHERE tenant_id = $1", tenant_id
    )
    if version is None:
        return _BundleHours()
    known = _known_hours.get(tenant_id)
    if known is None or known[0] != version:  # a bundle never changes, and it can be large
        envelope = await connection.fetchval(
            "SELECT envelope FROM bundles WHERE tenant_id = $1 AND bundle_version = $2",
            tenant_id,
            version,
        )
        known = _known_hours[tenant_id] = (version, await asyncio.to_thread(_read_hours, envelope))
    return known[1]


def _read_hours(envelope: str) -> _BundleHours:
    # The signature is for the devices. Only the owner of the database can write a bundle,
    # and the owner could write an approval as well.
    payload = json.loads(open_envelope(envelope.encode()).unverified_payload())
    return _BundleHours.model_validate(payload["settings"])


# What a person sees and decides


def groups_of(person: Person) -> list[str]:
    """Return the groups that this person decides for."""
    more = {"security"} if SECURITY in person.roles else set()
    # `self` is no group, also when a login service has one with this name.
    return sorted({*person.groups, *more} - {*SELF})


async def show(connection: Any, approval_id: str, person: Person) -> dict[str, Any]:
    """Return one request, and write down when it is the one of somebody else."""
    row = await _find(connection, approval_id, person)
    if row["requested_by"] != person.user_id:
        await _write_down(connection, person, "open_approval", row)
    return (await _write(connection, person.tenant_id, [row]))[0]


async def listed(
    connection: Any,
    person: Person,
    box: Box,
    after: tuple[datetime | None, str | None],
    limit: int,
) -> tuple[list[dict[str, Any]], int, tuple[datetime, str] | None]:
    """Return the newest requests, how many wait for this person, and the place of the next."""
    who = (person.tenant_id, person.user_id, groups_of(person))
    if limit == 0:  # only the number, for the navigation of each page. Nobody sees a request
        return [], await _waiting(connection, who), None
    rows = await connection.fetch(
        f"""{_SELECT} AND {_BOXES[box]}
            AND ($4::timestamptz IS NULL
                OR (approval.requested_at, approval.approval_id) < ($4, $5::text))
            ORDER BY approval.requested_at DESC, approval.approval_id DESC LIMIT $6""",
        *who,
        *after,
        limit + 1,
    )
    waiting = await _waiting(connection, who)
    more, rows = len(rows) > limit, rows[:limit]
    if rows:
        await write_list(
            connection, person, "list_approvals", [one["requested_by"] for one in rows]
        )
    place = (rows[-1]["requested_at"], rows[-1]["approval_id"]) if more else None
    return await _write(connection, person.tenant_id, rows), waiting, place


async def _waiting(connection: Any, who: tuple[str, str, list[str]]) -> int:
    return await connection.fetchval(
        f"""SELECT count(*) FROM approvals AS approval
            WHERE approval.tenant_id = $1 AND {_IS_SHOWN} AND {_MAY_DECIDE}""",  # noqa: S608
        *who,
    )


async def decide(
    connection: Any,
    approval_id: str,
    person: Person,
    decision: str,
    reason: str | None,
    source: str,
) -> dict[str, Any]:
    """Approve or reject for every group of this person that is still open."""
    if decision not in ("approved", "rejected"):
        raise ValueError("a decision is approved or rejected")
    reason = await asyncio.to_thread(clean_note, reason)
    row = await _find(connection, approval_id, person)
    mine = SELF if row["requested_by"] == person.user_id else groups_of(person)
    if not {*mine} & {*row["approvers"]}:  # the person who asked, when others have to decide
        raise ApprovalNotThereError
    # Two people who decide at the same moment come one after the other. The second one
    # reads everything again, and then sees what the first one did.
    await connection.execute(
        "SELECT 1 FROM approvals WHERE tenant_id = $1 AND approval_id = $2 FOR UPDATE",
        person.tenant_id,
        approval_id,
    )
    row = await _find(connection, approval_id, person)
    decided = {
        one["approver"]
        for one in await connection.fetch(
            "SELECT approver FROM approval_decisions WHERE tenant_id = $1 AND approval_id = $2",
            person.tenant_id,
            approval_id,
        )
    }
    still_open = [one for one in row["approvers"] if one not in decided]
    now_mine = [one for one in still_open if one in mine]
    if not row["may_decide"] or not now_mine:
        raise ApprovalClosedError
    await connection.execute(
        """INSERT INTO approval_decisions
               (tenant_id, approval_id, approver, user_id, decision, reason, source, decided_at)
           SELECT $1::text, $2::text, approver, $3::text, $4::text, $5::text, $6::text,
               statement_timestamp()
           FROM unnest($7::text[]) AS approver""",
        person.tenant_id,
        approval_id,
        person.user_id,
        decision,
        reason,
        source,
        now_mine,
    )
    if decision == "rejected":
        # expires_at stays. Until then the same action is not asked again.
        await connection.execute(
            "UPDATE approvals SET status = 'rejected' WHERE tenant_id = $1 AND approval_id = $2",
            person.tenant_id,
            approval_id,
        )
    elif still_open == now_mine:
        hours = await _hours(connection, person.tenant_id)
        await connection.execute(
            """UPDATE approvals SET status = 'approved',
                   expires_at = statement_timestamp() + $3::integer * interval '1 hour'
               WHERE tenant_id = $1 AND approval_id = $2""",
            person.tenant_id,
            approval_id,
            hours.approval_use_hours,
        )
    if decision == "rejected" or still_open == now_mine:
        await _tell(connection, person.tenant_id, approval_id, row["approvers"], "closed")
    await _write_down(connection, person, "decide_approval", row)
    row = await _find(connection, approval_id, person)
    return (await _write(connection, person.tenant_id, [row]))[0]


async def _find(connection: Any, approval_id: str, person: Person) -> Any:
    row = await connection.fetchrow(
        f"{_SELECT} AND approval.approval_id = $4",
        person.tenant_id,
        person.user_id,
        groups_of(person),
        approval_id,
    )
    if row is None:
        raise ApprovalNotThereError
    return row


async def _write_down(connection: Any, person: Person, action: str, row: Any) -> None:
    await write_down(
        connection,
        person,
        action,
        owner_id=row["requested_by"],
        session_id=row["session_id"],
        approval_id=row["approval_id"],
    )


async def _write(connection: Any, tenant_id: str, rows: list[Any]) -> list[dict[str, Any]]:
    """Return the requests as the API shows them. The hash and the device are left out."""
    if not rows:
        return []
    decisions = await connection.fetch(
        """SELECT decided.approval_id, decided.approver, decided.user_id, person.name,
               decided.decision, decided.reason, decided.decided_at, decided.source
           FROM approval_decisions AS decided JOIN users AS person USING (tenant_id, user_id)
           WHERE decided.tenant_id = $1 AND decided.approval_id = ANY ($2::text[])
           ORDER BY decided.decided_at, decided.approver""",
        tenant_id,
        [row["approval_id"] for row in rows],
    )
    words = await connection.fetch(
        """SELECT policy_id, title FROM policy_words
           WHERE tenant_id = $1 AND policy_id = ANY ($2::text[])""",
        tenant_id,
        sorted({one for row in rows for one in row["policy_ids"]}),
    )
    titles = {one["policy_id"]: one["title"] for one in words}
    hours = await _hours(connection, tenant_id)
    return [
        {**_request(row, decisions, titles), "use_hours": hours.approval_use_hours} for row in rows
    ]


def _request(row: Any, decisions: Iterable[Any], titles: dict[str, str]) -> dict[str, Any]:
    context = json.loads(row["context"])
    return {
        "approval_id": row["approval_id"],
        "status": row["status"],
        "person": {"id": row["requested_by"], "name": row["name"]},
        "session_id": row["session_id"],
        "action_id": row["action_id"],
        "summary": row["summary"],
        **{name: context[name] for name in ("agent", "tool", "effects", "labels", "message")},
        # A policy that this server never published has no title, so its ID stands there.
        "policies": [{"id": one, "title": titles.get(one, one)} for one in row["policy_ids"]],
        "approvers": row["approvers"],
        "decisions": [
            {
                "approver": one["approver"],
                "person": {"id": one["user_id"], "name": one["name"]},
                "decision": one["decision"],
                "reason": one["reason"],
                "decided_at": write_time(one["decided_at"]),
                "from": one["source"],
            }
            for one in decisions
            if one["approval_id"] == row["approval_id"]
        ],
        "requested_at": write_time(row["requested_at"]),
        "expires_at": write_time(row["expires_at"]),
        "used_at": write_time(row["used_at"]) if row["used_at"] else None,
        "may_decide": row["may_decide"],
    }
