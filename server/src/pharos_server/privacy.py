"""What people may know and ask about their own data, and what the privacy officer does.
See docs/contracts.md section 14, from "My activity" to "The access log".

Every function works inside of `async with database.company(...) as connection`, which is
one transaction.
"""

from collections.abc import Iterable
from datetime import datetime
from typing import Any, Literal

from . import policies, retention
from .accesslog import IDS, LOOKS, write_down, write_list
from .api.callers import write_time
from .ids import new_id
from .signin import Person

LOOK_DAYS = 7  # a look appears so long after it
MOST_ASKED = 3  # requests of one person about the own data in 30 days
MOST_EXPORTS = 5  # of one person in 24 hours
_MOST_ABOUT = 20  # people whose names one line of the log shows
_MOST_FOUND = 20

# An incident of a device is about the person of this device. $1 is the company, $2 the person.
_OPEN_INCIDENTS = """FROM incidents AS incident
    WHERE incident.tenant_id = $1 AND incident.status <> 'closed' AND (incident.user_id = $2
        OR incident.device_id IN (
            SELECT device_id FROM devices WHERE tenant_id = $1 AND user_id = $2))"""
_ABOUT = "(line.owner_id = $2 OR line.people @> ARRAY[$2::text])"

# Since when an incident is open. Who saw a look before it was opened again still sees it.
_OPEN_SINCE = """COALESCE((SELECT max(history.at) FROM incident_history AS history
    WHERE history.tenant_id = $1 AND history.incident_id = incident.incident_id
    AND (history.kind = 'reopened' OR (history.kind = 'status' AND history.before = 'closed'))),
    incident.created_at)"""
# One query, so that an incident cannot come between two of them. Nothing in the answer may say
# that something was left out, so the limit counts only what can be shown.
_LOOKS = f"""SELECT line.at, line.action FROM access_log AS line
    WHERE line.tenant_id = $1 AND {_ABOUT} AND line.user_id <> $2 AND line.action = ANY ($3::text[])
    AND line.at <= now() - interval '{LOOK_DAYS} days'
    AND line.at < COALESCE((SELECT min({_OPEN_SINCE}) {_OPEN_INCIDENTS}), 'infinity')
    AND ($4::timestamptz IS NULL OR line.at <= $4)
    ORDER BY line.at DESC, line.access_id DESC LIMIT $5 OFFSET $6"""  # noqa: S608

_LINE = ", ".join(
    f"line.{name}"
    for name in ("at", "access_id", "user_id", "action", "owner_id", "people", "reason", *IDS)
)
# Nobody reads what others did with their own data. Otherwise the privacy officer would be the only
# one who can see an open incident about themself. A stop can name such an incident, too.
_NOT_ABOUT = """(line.user_id = {me} OR (line.owner_id IS DISTINCT FROM {me}
    AND line.people <> ARRAY[{me}::text] AND NOT EXISTS (
        SELECT FROM incidents AS mine WHERE mine.tenant_id = $1
        AND mine.incident_id = line.incident_id AND (mine.user_id = {me} OR mine.device_id IN (
            SELECT device_id FROM devices WHERE tenant_id = $1 AND user_id = {me})))))"""
_BEFORE = "($3::timestamptz IS NULL OR (line.at, line.access_id) < ($3, $4::bigint))"

_ERASURES = """SELECT erasure.erasure_id, erasure.user_id, person.name, erasure.asked_by,
        asker.name AS asked_by_name, erasure.asked_at, erasure.note, erasure.status,
        erasure.answer, erasure.decided_by, decider.name AS decided_by_name, erasure.decided_at,
        erasure.person_left, erasure.done_at
    FROM erasures AS erasure
    JOIN users AS person USING (tenant_id, user_id)
    JOIN users AS asker
        ON asker.tenant_id = erasure.tenant_id AND asker.user_id = erasure.asked_by
    LEFT JOIN users AS decider
        ON decider.tenant_id = erasure.tenant_id AND decider.user_id = erasure.decided_by
    WHERE erasure.tenant_id = $1"""
_STATUSES = {
    "waiting": ["waiting"],
    "decided": ["refused", "approved", "done"],
    "all": ["waiting", "withdrawn", "refused", "approved", "done"],
}


class PersonNotThereError(LookupError):
    """There is no such person in this company."""


class ErasureNotThereError(LookupError):
    """There is no such request."""


class ErasureOpenError(RuntimeError):
    """There is a request for this person already."""


class TooManyError(RuntimeError):
    """This person asked too often."""


class SomebodyElseError(PermissionError):
    """Two people are needed, and this is the same one."""


class ErasureDecidedError(RuntimeError):
    """Somebody decided already, or the person took it back."""


class StillNeededError(RuntimeError):
    """An incident or a stop is open. Only the privacy officer may hear this."""


# My activity


async def about(connection: Any, person: Person) -> dict[str, Any]:
    """Return what PostgreSQL knows for the page My activity."""
    who = (person.tenant_id, person.user_id)
    row = await connection.fetchrow(
        """SELECT person.name, person.email, person.groups, company.name AS company,
               company.notice_url
           FROM users AS person JOIN tenants AS company USING (tenant_id)
           WHERE person.tenant_id = $1 AND person.user_id = $2""",
        *who,
    )
    counts = await connection.fetchrow(
        """SELECT session.number AS sessions, session.oldest AS oldest_sessions,
               report.number AS reports, report.oldest AS oldest_reports,
               approval.number AS approvals, approval.oldest AS oldest_approvals
           FROM (SELECT count(*) AS number, min(stored_at) AS oldest FROM sessions
                   WHERE tenant_id = $1 AND user_id = $2) AS session,
               (SELECT count(*) AS number, min(at) AS oldest FROM reports
                   WHERE tenant_id = $1 AND user_id = $2) AS report,
               (SELECT count(*) AS number, min(requested_at) AS oldest FROM approvals
                   WHERE tenant_id = $1 AND requested_by = $2) AS approval""",
        *who,
    )
    return {
        "person": {
            "id": person.user_id,
            "name": row["name"],
            "email": row["email"],
            "groups": list(row["groups"]),
        },
        "company": {"id": person.tenant_id, "name": row["company"]},
        "devices": await devices(connection, *who),
        "counts": {
            name: {"count": counts[name], "oldest_at": _time(counts[f"oldest_{name}"])}
            for name in ("sessions", "reports", "approvals")
        },
        "days": await retention.days(connection, person.tenant_id),
        "erasure": await newest_erasure(connection, person),
        "notice_url": row["notice_url"],
    }


async def devices(connection: Any, tenant_id: str, user_id: str) -> list[dict[str, Any]]:
    """Return the computers of one person, the newest first. What stands for an account at a
    vendor is none."""
    rows = await connection.fetch(
        """SELECT device_id, enrolled_at, last_seen_at, revoked_at FROM devices
           WHERE tenant_id = $1 AND user_id = $2 AND kind = 'edge'
           ORDER BY enrolled_at DESC, device_id""",
        tenant_id,
        user_id,
    )
    return [
        {
            "device_id": row["device_id"],
            **{name: _time(row[name]) for name in ("enrolled_at", "last_seen_at", "revoked_at")},
        }
        for row in rows
    ]


async def looks(
    connection: Any, tenant_id: str, user_id: str, after: tuple[datetime, int] | None, limit: int
) -> tuple[list[dict[str, Any]], tuple[datetime, int] | None]:
    """Return who looked at the data of this person, the newest first, and the next place.

    A place is a time, and how many looks of exactly this time were shown. The number of the
    line would say how many others there are.
    """
    until, skip = after or (None, 0)
    rows = await connection.fetch(_LOOKS, tenant_id, user_id, sorted(LOOKS), until, limit + 1, skip)
    more, rows = len(rows) > limit, rows[:limit]
    return [
        {
            "at": write_time(row["at"]),
            **dict(zip(("what", "by"), LOOKS[row["action"]], strict=True)),
        }
        for row in rows
    ], _following(rows, until, skip) if more else None


def _following(rows: list[Any], until: datetime | None, skip: int) -> tuple[datetime, int]:
    last = rows[-1]["at"]
    return last, sum(row["at"] == last for row in rows) + (skip if last == until else 0)


# Requests to delete the data of a person


def as_erasure(row: Any, viewer: str) -> dict[str, Any]:
    """Return a request as people see it. Nobody hears who decided about themself."""
    decider = row["decided_by"] if row["user_id"] != viewer else None
    return {
        "erasure_id": row["erasure_id"],
        "user": {"id": row["user_id"], "name": row["name"]},
        "asked_by": {"id": row["asked_by"], "name": row["asked_by_name"]},
        "asked_at": write_time(row["asked_at"]),
        "note": row["note"],
        "status": row["status"],
        "answer": row["answer"],
        "decided_by": {"id": decider, "name": row["decided_by_name"]} if decider else None,
        "decided_at": _time(row["decided_at"]),
        "person_left": row["person_left"],
        "done_at": _time(row["done_at"]),
    }


def _own(row: Any) -> dict[str, Any]:
    found = as_erasure(row, row["user_id"])
    del found["decided_by"]
    return found


async def newest_erasure(connection: Any, person: Person) -> dict[str, Any] | None:
    """Return the newest request about the caller."""
    row = await connection.fetchrow(
        f"""{_ERASURES} AND erasure.user_id = $2
            ORDER BY erasure.asked_at DESC, erasure.erasure_id DESC LIMIT 1""",
        person.tenant_id,
        person.user_id,
    )
    return _own(row) if row else None


async def ask_erasure(
    connection: Any, person: Person, user_id: str, note: str | None
) -> dict[str, Any]:
    """Keep that the data of somebody should be deleted. The note is never in the access log."""
    who = (person.tenant_id, user_id)
    if not await is_there(connection, *who):
        raise PersonNotThereError
    # Two requests at the same time must not pass a limit together.
    await connection.execute(
        "SELECT pg_advisory_xact_lock(hashtextextended($1, 21))", f"erasure/{'/'.join(who)}"
    )
    made = await connection.fetchrow(
        """SELECT count(*) FILTER (WHERE status IN ('waiting', 'approved')) AS open,
               count(*) FILTER (WHERE asked_by = user_id
                   AND asked_at > now() - interval '30 days') AS own
           FROM erasures WHERE tenant_id = $1 AND user_id = $2""",
        *who,
    )
    if made["open"]:
        raise ErasureOpenError
    if user_id == person.user_id and made["own"] >= MOST_ASKED:
        raise TooManyError
    erasure_id = new_id("ers")
    await connection.execute(
        """INSERT INTO erasures (tenant_id, erasure_id, user_id, asked_by, note)
           VALUES ($1, $2, $3, $4, $5)""",
        person.tenant_id,
        erasure_id,
        user_id,
        person.user_id,
        note,
    )
    await write_down(connection, person, "ask_erasure", owner_id=user_id, erasure_id=erasure_id)
    row = await _find(connection, person.tenant_id, erasure_id)
    return _own(row) if user_id == person.user_id else as_erasure(row, person.user_id)


async def withdraw_erasure(connection: Any, person: Person) -> None:
    """Take back the request about the caller, while nobody has decided."""
    erasure_id = await connection.fetchval(
        """UPDATE erasures SET status = 'withdrawn'
           WHERE tenant_id = $1 AND user_id = $2 AND status = 'waiting' RETURNING erasure_id""",
        person.tenant_id,
        person.user_id,
    )
    if erasure_id is None:
        if await connection.fetchval(
            """SELECT 1 FROM erasures
               WHERE tenant_id = $1 AND user_id = $2 AND status = 'approved'""",
            person.tenant_id,
            person.user_id,
        ):
            raise ErasureDecidedError
        raise ErasureNotThereError
    await write_down(
        connection, person, "withdraw_erasure", owner_id=person.user_id, erasure_id=erasure_id
    )


async def decide_erasure(
    connection: Any,
    person: Person,
    erasure_id: str,
    decision: Literal["approved", "refused"],
    answer: str,
    person_left: bool,
) -> dict[str, Any]:
    """Approve or refuse a request. Two people are needed."""
    row = await _find(connection, person.tenant_id, erasure_id)
    if row is None:
        raise ErasureNotThereError
    # Before everything else, so that nobody learns something about an incident about themself.
    if person.user_id in (row["user_id"], row["asked_by"]):
        raise SomebodyElseError
    # Two people who decide at the same moment come one after the other. The second one looks at
    # the status again and finds nothing.
    if not await connection.fetchval(
        """SELECT 1 FROM erasures
           WHERE tenant_id = $1 AND erasure_id = $2 AND status = 'waiting' FOR UPDATE""",
        person.tenant_id,
        erasure_id,
    ):
        raise ErasureDecidedError
    if decision == "approved" and await connection.fetchval(
        f"""SELECT EXISTS (SELECT 1 {_OPEN_INCIDENTS}) OR EXISTS (SELECT 1 FROM stops
            WHERE tenant_id = $1 AND user_id = $2 AND lifted_at IS NULL)""",  # noqa: S608
        person.tenant_id,
        row["user_id"],
    ):
        raise StillNeededError
    await connection.execute(
        """UPDATE erasures SET status = $3, decided_by = $4, decided_at = statement_timestamp(),
               answer = $5, person_left = $6
           WHERE tenant_id = $1 AND erasure_id = $2""",
        person.tenant_id,
        erasure_id,
        decision,
        person.user_id,
        answer,
        person_left,
    )
    await write_down(
        connection, person, "decide_erasure", owner_id=row["user_id"], erasure_id=erasure_id
    )
    return as_erasure(await _find(connection, person.tenant_id, erasure_id), person.user_id)


async def _find(connection: Any, tenant_id: str, erasure_id: str) -> Any:
    return await connection.fetchrow(
        f"{_ERASURES} AND erasure.erasure_id = $2", tenant_id, erasure_id
    )


async def list_erasures(
    connection: Any,
    person: Person,
    status: Literal["waiting", "decided", "all"],
    after: tuple[datetime | None, str | None],
    limit: int,
) -> tuple[list[dict[str, Any]], int, tuple[datetime, str] | None]:
    """Return the newest requests, how many wait, and the place of the next one."""
    rows = await connection.fetch(
        f"""{_ERASURES} AND erasure.status = ANY ($2::text[])
            AND ($3::timestamptz IS NULL
                OR (erasure.asked_at, erasure.erasure_id) < ($3, $4::text))
            ORDER BY erasure.asked_at DESC, erasure.erasure_id DESC LIMIT $5""",
        person.tenant_id,
        _STATUSES[status],
        *after,
        limit + 1,
    )
    waiting = await connection.fetchval(
        "SELECT count(*) FROM erasures WHERE tenant_id = $1 AND status = 'waiting'",
        person.tenant_id,
    )
    more, rows = len(rows) > limit, rows[:limit]
    await write_list(connection, person, "list_erasures", [row["user_id"] for row in rows])
    following = (rows[-1]["asked_at"], rows[-1]["erasure_id"]) if more else None
    return [as_erasure(row, person.user_id) for row in rows], waiting, following


# What only the privacy officer sees


async def find_people(connection: Any, person: Person, text: str) -> list[dict[str, Any]]:
    """Return the people with this text in their name or email, by name."""
    rows = await connection.fetch(
        """SELECT person.user_id, person.name, person.email,
               GREATEST(person.groups_seen_at, (SELECT max(device.last_seen_at)
                   FROM devices AS device WHERE device.tenant_id = person.tenant_id
                   AND device.user_id = person.user_id)) AS last_seen_at
           FROM users AS person
           WHERE person.tenant_id = $1 AND (strpos(lower(person.name), lower($2::text)) > 0
               OR strpos(lower(person.email), lower($2::text)) > 0)
           ORDER BY person.name, person.user_id LIMIT $3""",
        person.tenant_id,
        text,
        _MOST_FOUND,
    )
    await write_list(connection, person, "find_people", [row["user_id"] for row in rows])
    return [
        {
            "id": row["user_id"],
            "name": row["name"],
            "email": row["email"],
            "last_seen_at": _time(row["last_seen_at"]),
        }
        for row in rows
    ]


async def access_log(
    connection: Any,
    person: Person,
    by: str | None,
    about: str | None,
    action: str | None,
    first: datetime | None,
    end: datetime | None,
    after: tuple[datetime, int] | None,
    limit: int,
) -> tuple[list[dict[str, Any]], tuple[datetime, int] | None]:
    """Return the newest lines, and the place of the next one. Nothing is counted.

    What others did with the data of the caller is left out. A place is like in looks(), so that
    it does not say how many lines that were.
    """
    until, skip = after or (None, 0)
    rows = await connection.fetch(
        f"""SELECT {_LINE} FROM access_log AS line
            WHERE line.tenant_id = $1 AND ($2::text IS NULL OR {_ABOUT})
            AND ($3::timestamptz IS NULL OR line.at <= $3) AND {_NOT_ABOUT.format(me="$10")}
            AND ($5::text IS NULL OR line.user_id = $5)
            AND ($6::text IS NULL OR line.action = $6)
            AND ($7::timestamptz IS NULL OR line.at >= $7)
            AND ($8::timestamptz IS NULL OR line.at < $8)
            ORDER BY line.at DESC, line.access_id DESC LIMIT $9 OFFSET $4""",  # noqa: S608
        person.tenant_id,
        about,
        until,
        skip,
        by,
        action,
        first,
        end,
        limit + 1,
        person.user_id,
    )
    more, rows = len(rows) > limit, rows[:limit]
    me = person.user_id
    shown = [[one for one in _people_of(row) if one != me or row["user_id"] == me] for row in rows]
    everybody = {row["user_id"] for row in rows}
    everybody |= {one for people in shown for one in people[:_MOST_ABOUT]}
    names = await _names(connection, person.tenant_id, everybody)
    await write_list(connection, person, "show_access_log", everybody)
    lines = [
        {
            **as_line(row, names),
            "about": [{"id": one, "name": names.get(one)} for one in people[:_MOST_ABOUT]],
            "about_more": max(0, len(people) - _MOST_ABOUT),
        }
        for row, people in zip(rows, shown, strict=True)
    ]
    return lines, _following(rows, until, skip) if more else None


async def lines_about(
    connection: Any,
    tenant_id: str,
    user_id: str,
    asker: str,
    after: tuple[datetime | None, int | None],
    limit: int,
) -> list[tuple[Any, dict[str, Any]]]:
    """Return each look of others at the data of one person, for the export of the privacy
    officer, next to its row. It does not say who else was in the same list, and leaves out what
    is about the one who asks."""
    rows = await connection.fetch(
        f"""SELECT {_LINE} FROM access_log AS line
            WHERE line.tenant_id = $1 AND {_ABOUT} AND line.user_id <> $2 AND {_BEFORE}
            AND {_NOT_ABOUT.format(me="$6")}
            ORDER BY line.at DESC, line.access_id DESC LIMIT $5""",  # noqa: S608
        tenant_id,
        user_id,
        *after,
        limit,
        asker,
    )
    names = await _names(connection, tenant_id, {row["user_id"] for row in rows})
    return [(row, as_line(row, names)) for row in rows]


def as_line(row: Any, names: dict[str, str]) -> dict[str, Any]:
    """Return who did what, without the people whose data it was."""
    return {
        "at": write_time(row["at"]),
        "by": {"id": row["user_id"], "name": names.get(row["user_id"])},
        "action": row["action"],
        "reason": row["reason"],
        **{name: row[name] for name in IDS},
    }


def _people_of(row: Any) -> list[str]:
    return list(dict.fromkeys([*filter(None, [row["owner_id"]]), *row["people"]]))


async def _names(connection: Any, tenant_id: str, people: Iterable[str]) -> dict[str, str]:
    rows = await connection.fetch(
        "SELECT user_id, name FROM users WHERE tenant_id = $1 AND user_id = ANY ($2::text[])",
        tenant_id,
        sorted(people),
    )
    return {row["user_id"]: row["name"] for row in rows}


async def vendor_accounts(connection: Any, tenant_id: str, user_id: str) -> list[dict[str, Any]]:
    """Return which accounts at vendors belong to this person, for the export."""
    rows = await connection.fetch(
        """SELECT vendor, vendor_user_id AS account FROM vendor_people
           WHERE tenant_id = $1 AND user_id = $2 ORDER BY vendor, vendor_user_id""",
        tenant_id,
        user_id,
    )
    return [dict(row) for row in rows]


async def own_work(
    connection: Any, tenant_id: str, user_id: str, full: bool
) -> list[dict[str, Any]]:
    """Return small things for the export: what this person decided, their work on policies, the
    requests to delete their data, and for the privacy officer the stops only for this person."""
    who = (tenant_id, user_id)
    decided = await connection.fetch(
        """SELECT approval_id, approver, decision, reason, decided_at FROM approval_decisions
           WHERE tenant_id = $1 AND user_id = $2 ORDER BY decided_at, approval_id, approver""",
        *who,
    )
    asked = await connection.fetch(
        f"{_ERASURES} AND erasure.user_id = $2 ORDER BY erasure.asked_at, erasure.erasure_id", *who
    )
    stops = []
    if full:
        stops = await connection.fetch(
            """SELECT stop_id, kind, session_id, agent, reason, made_at, lifted_at FROM stops
               WHERE tenant_id = $1 AND user_id = $2 ORDER BY made_at, stop_id""",
            *who,
        )
    return [
        *(
            {"type": "decision", **row, "decided_at": write_time(row["decided_at"])}
            for row in map(dict, decided)
        ),
        *await policies.own_changes(connection, tenant_id, user_id, full),
        *({"type": "erasure", **_own(row)} for row in asked),
        *(
            {
                "type": "stop",
                **row,
                "made_at": write_time(row["made_at"]),
                "lifted_at": _time(row["lifted_at"]),
            }
            for row in map(dict, stops)
        ),
    ]


async def begin_export(connection: Any, person: Person, user_id: str, reason: str | None) -> None:
    """Check the limit and write the export down. The caller has the turn of this person, so
    two exports cannot pass the limit together."""
    count = await connection.fetchval(
        """SELECT count(*) FROM access_log WHERE tenant_id = $1 AND user_id = $2
           AND action IN ('export_own', 'export_person') AND at > now() - interval '24 hours'""",
        person.tenant_id,
        person.user_id,
    )
    if count >= MOST_EXPORTS:
        raise TooManyError
    action = "export_own" if user_id == person.user_id else "export_person"
    await write_down(connection, person, action, owner_id=user_id, reason=reason)


async def is_there(connection: Any, tenant_id: str, user_id: str) -> bool:
    """Say whether this person is known in the company."""
    query = "SELECT 1 FROM users WHERE tenant_id = $1 AND user_id = $2"
    return bool(await connection.fetchval(query, tenant_id, user_id))


def _time(moment: datetime | None) -> str | None:
    return write_time(moment) if moment else None
