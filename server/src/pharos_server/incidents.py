"""Incidents: what the worker keeps, and what people do with it. See docs/contracts.md, section 14.

Every function works inside of `async with database.company(...) as connection`, which is
one transaction. No incident and no line of its history holds content of an event.
"""

from collections.abc import Iterable
from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, Literal

from . import evidence
from .api.callers import write_time
from .signin import Person

SEVERITIES = ("low", "medium", "high", "critical")
MOST_EVENTS = 200  # in one incident
MOST_SESSIONS = 50
MAX_TEXT = 2000  # characters of a note
Status = Literal["new", "working", "closed"]
Result = Literal["attack", "mistake", "false_alarm", "other"]

# The clock of a device decides last_at. A wrong one must not hide a new incident.
KEPT = "GREATEST(incident.last_at, incident.created_at) > now() - interval '1 year'"
FORGET = f"""
DELETE FROM incidents WHERE tenant_id = $1 AND incident_id IN (
    SELECT incident_id FROM incidents AS incident WHERE tenant_id = $1 AND NOT ({KEPT})
    FOR UPDATE SKIP LOCKED)"""  # noqa: S608

_INSERT = """
INSERT INTO incidents (tenant_id, incident_id, user_id, device_id, rules, severity, session_ids,
    event_ids, first_at, last_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)"""
# A closed one is new again. Who worked on it stays the owner.
_UPDATE = """
UPDATE incidents SET rules = $3, severity = $4, session_ids = $5, event_ids = $6, first_at = $7,
    last_at = $8, updated_at = now(), result = NULL, closed_at = NULL,
    status = CASE WHEN status = 'closed' THEN 'new' ELSE status END
WHERE tenant_id = $1 AND incident_id = $2"""
_NEWS = "INSERT INTO incident_news (tenant_id, incident_id, kind, severity) VALUES ($1, $2, $3, $4)"

_RANK = f"""(CASE WHEN incident.status = 'closed' THEN 0
    ELSE array_position(ARRAY{list(SEVERITIES)}, incident.severity) END)"""
# An incident of a device is about the person of this device.
_SELECT = f"""SELECT incident.incident_id, incident.rules, incident.severity, incident.status,
        incident.result, incident.session_ids, incident.event_ids, incident.first_at,
        incident.last_at, incident.created_at, incident.updated_at,
        incident.owner_id, owner.name AS owner_name,
        person.user_id AS about_id, person.name AS about_name, {_RANK} AS rank
    FROM incidents AS incident
    LEFT JOIN devices AS device
        ON device.tenant_id = incident.tenant_id AND device.device_id = incident.device_id
    LEFT JOIN users AS person ON person.tenant_id = incident.tenant_id
        AND person.user_id = COALESCE(incident.user_id, device.user_id)
    LEFT JOIN users AS owner
        ON owner.tenant_id = incident.tenant_id AND owner.user_id = incident.owner_id
    WHERE incident.tenant_id = $1 AND {KEPT}"""  # noqa: S608


class IncidentNotThereError(LookupError):
    """There is no such incident in this company."""


class AboutYourselfError(RuntimeError):
    """Nobody works on something that is about themself."""


class GrownError(RuntimeError):
    """Something was added that this person has not seen."""


class NotAnOwnerError(ValueError):
    """Only somebody of the security team can work on an incident."""


@dataclass
class Incident:
    """What was found, without any content. It has a person or a device."""

    incident_id: str
    user_id: str | None
    rules: list[str]
    severity: str
    session_ids: list[str]
    event_ids: list[str]
    first_at: datetime
    last_at: datetime
    status: str = "new"
    device_id: str | None = None
    # As it was in the database, or nothing for a new one
    before: "Incident | None" = field(default=None, compare=False, repr=False)
    # From which device each new event came
    sources: dict[str, str] = field(default_factory=dict, compare=False, repr=False)


async def forget(database: Any) -> None:
    """Delete what is old, also for companies that send nothing any more."""
    for tenant_id in await database.companies_with_old_incidents():
        async with database.company(tenant_id) as connection:
            await connection.execute(FORGET, tenant_id)


async def save(connection: Any, tenant_id: str, found: Iterable[Incident]) -> None:
    """Keep what is new, with its history, its news and the wish for evidence."""
    for one in found:
        before = one.before
        if one == before:
            continue
        news = []
        if before is None:
            await connection.execute(
                _INSERT, tenant_id, one.incident_id, one.user_id, one.device_id, one.rules,
                one.severity, one.session_ids, one.event_ids, one.first_at, one.last_at,
            )  # fmt: skip
            await add_history(
                connection, tenant_id, one.incident_id, "opened", None, after=one.severity
            )
            news.append("opened")
        else:
            await connection.execute(
                _UPDATE, tenant_id, one.incident_id, one.rules, one.severity, one.session_ids,
                one.event_ids, one.first_at, one.last_at,
            )  # fmt: skip
            worse = one.severity != before.severity
            # A full incident takes no more events. Then only its time changes, and an attack
            # that goes on for hours does not fill the history.
            if text := _growth(before, one):
                levels = (before.severity, one.severity) if worse else (None, None)
                await add_history(
                    connection, tenant_id, one.incident_id, "grew", None, text, *levels
                )
            if before.status == "closed":
                await add_history(
                    connection, tenant_id, one.incident_id, "reopened", None, None, "closed", "new"
                )
                news.append("reopened")
            if worse:
                news.append("worse")
        for kind in news:
            await connection.execute(_NEWS, tenant_id, one.incident_id, kind, one.severity)
        known = set(before.event_ids) if before else set()
        # What a device reports about itself has no content that somebody could ask for.
        wanted = [
            (event_id, one.user_id, one.sources[event_id])
            for event_id in one.event_ids
            if one.user_id and event_id not in known and one.sources.get(event_id)
        ]
        if wanted:
            await evidence.want(connection, tenant_id, one.incident_id, wanted)


def _growth(before: Incident, now: Incident) -> str | None:
    """Say in words what is new."""
    parts = []
    for name, old, new in (
        ("event", before.event_ids, now.event_ids),
        ("session", before.session_ids, now.session_ids),
    ):
        if more := len(new) - len(old):
            parts.append(f"{more} {name}{'s' if more > 1 else ''}")
    parts += [f"the rule {one}" for one in now.rules if one not in before.rules]
    if not parts:
        return None
    # Only once, so that nobody takes the list for everything that happened.
    full = ". It is full now, so it does not name what follows"
    return f"Added: {', '.join(parts)}{full if _is_full(now) and not _is_full(before) else ''}"


def _is_full(one: Incident) -> bool:
    return len(one.event_ids) >= MOST_EVENTS or len(one.session_ids) >= MOST_SESSIONS


async def add_history(
    connection: Any,
    tenant_id: str,
    incident_id: str,
    kind: str,
    by: str | None,
    text: str | None = None,
    before: str | None = None,
    after: str | None = None,
) -> None:
    """Add a line. by is the ID of a person, or None when Pharos did it."""
    await connection.execute(
        """INSERT INTO incident_history (tenant_id, incident_id, kind, user_id, text, before, after)
           VALUES ($1, $2, $3, $4, $5, $6, $7)""",
        tenant_id,
        incident_id,
        kind,
        by,
        text,
        before,
        after,
    )


async def write_down(
    connection: Any,
    person: Person,
    action: str,
    incident_id: str | None = None,
    stop_id: str | None = None,
    session_id: str | None = None,
    about: str | None = None,
    reason: str | None = None,
) -> None:
    """Write into the access log who did something, and whom it is about."""
    await connection.execute(
        """INSERT INTO access_log
               (tenant_id, user_id, action, incident_id, stop_id, session_id, owner_id, reason)
           VALUES ($1, $2, $3, $4, $5, $6, $7, $8)""",
        person.tenant_id,
        person.user_id,
        action,
        incident_id,
        stop_id,
        session_id,
        about,
        reason,
    )


async def count_open(connection: Any, tenant_id: str) -> int:
    """Count what nobody has closed."""
    return await connection.fetchval(
        f"""SELECT count(*) FROM incidents AS incident
            WHERE incident.tenant_id = $1 AND incident.status <> 'closed' AND {KEPT}""",  # noqa: S608
        tenant_id,
    )


async def listed(
    connection: Any,
    person: Person,
    status: Literal["open", "closed", "all"],
    mine: bool,
    after: tuple[int, datetime, str] | None,
    limit: int,
) -> list[Any]:
    """Return the most severe open incidents first, then the newest."""
    return await connection.fetch(
        f"""{_SELECT}
            AND ($2::boolean IS NULL OR (incident.status <> 'closed') = $2)
            AND ($3::text IS NULL OR incident.owner_id = $3)
            AND ($4::integer IS NULL
                OR ({_RANK}, incident.created_at, incident.incident_id) < ($4, $5, $6))
            ORDER BY {_RANK} DESC, incident.created_at DESC, incident.incident_id DESC LIMIT $7""",
        person.tenant_id,
        None if status == "all" else status == "open",
        person.user_id if mine else None,
        *(after or (None, None, None)),
        limit,
    )


async def find(connection: Any, tenant_id: str, incident_id: str) -> Any:
    """Return one incident."""
    row = await connection.fetchrow(
        f"{_SELECT} AND incident.incident_id = $2", tenant_id, incident_id
    )
    if row is None:
        raise IncidentNotThereError
    return row


async def find_to_change(connection: Any, person: Person, incident_id: str) -> Any:
    """Return one that this person may change, and let nobody else change it until the end."""
    row = await connection.fetchrow(
        f"{_SELECT} AND incident.incident_id = $2 FOR UPDATE OF incident",
        person.tenant_id,
        incident_id,
    )
    if row is None:
        raise IncidentNotThereError
    if row["about_id"] == person.user_id:
        raise AboutYourselfError
    return row


async def history_of(connection: Any, tenant_id: str, incident_id: str) -> list[dict[str, Any]]:
    """Return every line, oldest first."""
    rows = await connection.fetch(
        """SELECT line.at, line.user_id, person.name, line.kind, line.text,
               COALESCE(old.name, line.before) AS before, COALESCE(new.name, line.after) AS after
           FROM incident_history AS line
           LEFT JOIN users AS person USING (tenant_id, user_id)
           LEFT JOIN users AS old ON line.kind = 'owner'
               AND old.tenant_id = line.tenant_id AND old.user_id = line.before
           LEFT JOIN users AS new ON line.kind = 'owner'
               AND new.tenant_id = line.tenant_id AND new.user_id = line.after
           WHERE line.tenant_id = $1 AND line.incident_id = $2 ORDER BY line.line_id""",
        tenant_id,
        incident_id,
    )
    return [
        {
            "at": write_time(row["at"]),
            "by": {"id": row["user_id"], "name": row["name"]} if row["user_id"] else None,
            "kind": row["kind"],
            "text": row["text"],
            "from": row["before"],
            "to": row["after"],
        }
        for row in rows
    ]


async def change(
    connection: Any,
    person: Person,
    incident_id: str,
    status: Status | None,
    result: Result | None,
    owner: tuple[str | None] | None,
    seen: str | None = None,
) -> Any:
    """Change the status, the owner or both. owner is (None,) to say that nobody works on it.

    seen is updated_at of the incident that this person looked at.
    """
    row = await find_to_change(connection, person, incident_id)
    if seen and seen != write_time(row["updated_at"]):
        raise GrownError
    who = (connection, person.tenant_id, incident_id)
    changed = False
    if owner and owner[0] != row["owner_id"]:
        await _check_owner(connection, person.tenant_id, owner[0], row["about_id"])
        await connection.execute(
            "UPDATE incidents SET owner_id = $3 WHERE tenant_id = $1 AND incident_id = $2",
            person.tenant_id,
            incident_id,
            owner[0],
        )
        await add_history(*who, "owner", person.user_id, None, row["owner_id"], owner[0])
        changed = True
    if status and (status, result) != (row["status"], row["result"]):
        await connection.execute(
            """UPDATE incidents SET status = $3, result = $4,
                   closed_at = CASE WHEN $3::text = 'closed' THEN now() END
               WHERE tenant_id = $1 AND incident_id = $2""",
            person.tenant_id,
            incident_id,
            status,
            result,
        )
        await add_history(*who, "status", person.user_id, result, row["status"], status)
        changed = True
    if not changed:
        return row
    await write_down(
        connection, person, "change_incident", incident_id=incident_id, about=row["about_id"]
    )
    return await find(connection, person.tenant_id, incident_id)


async def _check_owner(
    connection: Any, tenant_id: str, owner_id: str | None, about_id: str | None
) -> None:
    if owner_id is None:
        return
    if owner_id == about_id:
        raise AboutYourselfError
    may = await connection.fetchval(
        "SELECT security_role FROM users WHERE tenant_id = $1 AND user_id = $2", tenant_id, owner_id
    )
    if not may:
        raise NotAnOwnerError


async def add_note(connection: Any, person: Person, incident_id: str, text: str) -> None:
    """Add what somebody wrote. The passwords in it are gone already."""
    row = await find_to_change(connection, person, incident_id)
    await add_history(connection, person.tenant_id, incident_id, "note", person.user_id, text)
    await write_down(
        connection, person, "change_incident", incident_id=incident_id, about=row["about_id"]
    )
