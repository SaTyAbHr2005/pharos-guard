"""The stop switch: what may not go on, until somebody lifts it. See docs/contracts.md, section 14.

Every function works inside of `async with database.company(...) as connection`, which is
one transaction.
"""

from datetime import datetime
from typing import Any, Literal

from . import incidents
from .accesslog import write_down
from .api.callers import write_time
from .chat.message import _AGENTS as KNOWN_AGENTS
from .ids import new_id
from .signin import Person

MOST_OPEN = 1000  # of one company, so that all of them fit into the orders for a device
MIN_REASON, MAX_REASON = 10, 300  # characters
Kind = Literal["session", "agent"]

# Whether all devices of a session stand for accounts at a vendor that Pharos can only watch. The
# name of the app does not decide it, because an app gives itself any name.
ONLY_WATCHED = """(cardinality(device_ids) > 0 AND device_ids <@ ARRAY(
    SELECT device_id FROM vendor_people WHERE tenant_id = $1 AND vendor = 'chatgpt_logs'))"""

_SELECT = """SELECT stop.stop_id, stop.kind, stop.session_id, stop.user_id, person.name, stop.agent,
        stop.reason, stop.incident_id, stop.made_by, maker.name AS made_by_name, stop.made_at,
        stop.lifted_by, lifter.name AS lifted_by_name, stop.lifted_at
    FROM stops AS stop
    LEFT JOIN users AS person USING (tenant_id, user_id)
    JOIN users AS maker ON maker.tenant_id = stop.tenant_id AND maker.user_id = stop.made_by
    LEFT JOIN users AS lifter ON lifter.tenant_id = stop.tenant_id AND lifter.user_id = stop.lifted_by
    WHERE stop.tenant_id = $1"""  # noqa: E501


class NothingToStopError(LookupError):
    """There is no such session or person in this company."""


class UnknownAgentError(ValueError):
    """Nobody has seen an agent with this name."""


class OnlyWatchedError(ValueError):
    """Pharos reads afterwards what this agent did, so a stop would do nothing."""


class TooManyStopsError(RuntimeError):
    """This company has too many open stops."""


class StopNotThereError(LookupError):
    """There is no such stop in this company."""


def as_stop(row: Any) -> dict[str, Any]:
    """Return a stop as people see it."""
    return {
        "stop_id": row["stop_id"],
        "kind": row["kind"],
        "session_id": row["session_id"],
        "user": {"id": row["user_id"], "name": row["name"]} if row["user_id"] else None,
        "agent": row["agent"],
        "reason": row["reason"],
        "by": {"id": row["made_by"], "name": row["made_by_name"]},
        "at": write_time(row["made_at"]),
        "lifted_by": {"id": row["lifted_by"], "name": row["lifted_by_name"]}
        if row["lifted_by"]
        else None,
        "lifted_at": write_time(row["lifted_at"]) if row["lifted_at"] else None,
    }


async def make(
    connection: Any,
    person: Person,
    kind: Kind,
    session_id: str | None,
    user_id: str | None,
    agent: str | None,
    reason: str,
    incident_id: str | None,
) -> tuple[Any, bool]:
    """Stop a session or an agent. Return the stop, and whether it is new."""
    await _one_at_a_time(connection, person.tenant_id)
    if incident_id:
        await incidents.find_to_change(connection, person, incident_id)
    await _check_target(connection, person.tenant_id, kind, session_id, user_id, agent)
    what = (person.tenant_id, kind, session_id, user_id, agent)
    known = await connection.fetchrow(
        f"""{_SELECT} AND stop.lifted_at IS NULL AND stop.kind = $2
            AND stop.session_id IS NOT DISTINCT FROM $3::text
            AND stop.user_id IS NOT DISTINCT FROM $4::text
            AND stop.agent IS NOT DISTINCT FROM $5::text""",
        *what,
    )
    if known:
        await _write_down(connection, person, "list_stops", known)  # the answer shows it
        return known, False
    count = await connection.fetchval(
        "SELECT count(*) FROM stops WHERE tenant_id = $1 AND lifted_at IS NULL", person.tenant_id
    )
    if count >= MOST_OPEN:
        raise TooManyStopsError
    stop_id = new_id("stp")
    await connection.execute(
        """INSERT INTO stops (tenant_id, kind, session_id, user_id, agent, stop_id, reason,
               incident_id, made_by)
           VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)""",
        *what,
        stop_id,
        reason,
        incident_id,
        person.user_id,
    )
    made = await _find(connection, person.tenant_id, stop_id)
    await _write_down(connection, person, "make_stop", made, reason)
    if incident_id:
        await incidents.add_history(
            connection, person.tenant_id, incident_id, "stop", person.user_id, reason,
            None, session_id or agent,
        )  # fmt: skip
    return made, True


async def _write_down(
    connection: Any, person: Person, action: str, row: Any, reason: str | None = None
) -> None:
    await write_down(
        connection,
        person,
        action,
        owner_id=row["user_id"],
        reason=reason,
        incident_id=row["incident_id"],
        stop_id=row["stop_id"],
        session_id=row["session_id"],
    )


async def _one_at_a_time(connection: Any, tenant_id: str) -> None:
    """Let nobody else of this company make or lift a stop until the end.

    Two requests must not pass the limit or make the same stop twice. And nobody may hear
    "it is stopped already" about a stop that somebody lifts at this moment.
    """
    await connection.execute("SELECT pg_advisory_xact_lock(hashtextextended($1, 20))", tenant_id)


async def _check_target(
    connection: Any,
    tenant_id: str,
    kind: Kind,
    session_id: str | None,
    user_id: str | None,
    agent: str | None,
) -> None:
    if kind == "session":
        query = f"""SELECT {ONLY_WATCHED} FROM sessions
            WHERE tenant_id = $1 AND user_id = $2 AND session_id = $3"""  # noqa: S608
        watched = await connection.fetchval(query, tenant_id, user_id, session_id)
        if watched is None:
            raise NothingToStopError
        if watched:
            raise OnlyWatchedError
        return
    if user_id and not await connection.fetchval(
        "SELECT 1 FROM users WHERE tenant_id = $1 AND user_id = $2", tenant_id, user_id
    ):
        raise NothingToStopError
    # With a typing mistake, nothing would be stopped, and nobody would notice.
    if agent in KNOWN_AGENTS:
        return
    watched = await connection.fetchval(
        f"SELECT bool_and({ONLY_WATCHED}) FROM sessions WHERE tenant_id = $1 AND agent = $2",  # noqa: S608
        tenant_id,
        agent,
    )
    if watched is None:
        raise UnknownAgentError
    if watched:
        raise OnlyWatchedError


async def lift(connection: Any, person: Person, stop_id: str, reason: str) -> Any:
    """Let it go on. A stop for the whole company is about everybody, so it can be lifted
    by each member of the security team. One about this person cannot."""
    await _one_at_a_time(connection, person.tenant_id)
    row = await connection.fetchrow(
        f"{_SELECT} AND stop.stop_id = $2 FOR UPDATE OF stop", person.tenant_id, stop_id
    )
    if row is None:
        raise StopNotThereError
    if row["user_id"] == person.user_id:
        raise incidents.AboutYourselfError
    if row["lifted_at"]:
        await _write_down(connection, person, "list_stops", row)  # the answer shows it
        return row
    await connection.execute(
        """UPDATE stops SET lifted_by = $3, lifted_at = now(), lift_reason = $4
           WHERE tenant_id = $1 AND stop_id = $2""",
        person.tenant_id,
        stop_id,
        person.user_id,
        reason,
    )
    await _write_down(connection, person, "lift_stop", row, reason)
    if row["incident_id"]:
        await _tell_incident(connection, person, row, reason)
    return await _find(connection, person.tenant_id, stop_id)


async def _tell_incident(connection: Any, person: Person, row: Any, reason: str) -> None:
    # The incident can be deleted by now. The lock keeps it until the line is written.
    there = await connection.fetchval(
        "SELECT 1 FROM incidents WHERE tenant_id = $1 AND incident_id = $2 FOR UPDATE",
        person.tenant_id,
        row["incident_id"],
    )
    if there:
        await incidents.add_history(
            connection, person.tenant_id, row["incident_id"], "lift", person.user_id, reason,
            row["session_id"] or row["agent"],
        )  # fmt: skip


async def _find(connection: Any, tenant_id: str, stop_id: str) -> Any:
    return await connection.fetchrow(f"{_SELECT} AND stop.stop_id = $2", tenant_id, stop_id)


async def listed(
    connection: Any,
    tenant_id: str,
    status: Literal["open", "lifted", "all"],
    after: tuple[datetime | None, str | None],
    limit: int,
) -> list[Any]:
    """Return the newest stops."""
    return await connection.fetch(
        f"""{_SELECT} AND ($2::boolean IS NULL OR (stop.lifted_at IS NULL) = $2)
            AND ($3::timestamptz IS NULL OR (stop.made_at, stop.stop_id) < ($3, $4))
            ORDER BY stop.made_at DESC, stop.stop_id DESC LIMIT $5""",
        tenant_id,
        None if status == "all" else status == "open",
        *after,
        limit,
    )


async def of_incident(connection: Any, tenant_id: str, incident: Any) -> list[dict[str, Any]]:
    """Return the stops that were made for an incident, or that stop one of its sessions."""
    rows = await connection.fetch(
        f"""{_SELECT} AND (stop.incident_id = $2
                OR (stop.user_id = $3 AND stop.session_id = ANY ($4::text[])))
            ORDER BY stop.made_at, stop.stop_id""",
        tenant_id,
        incident["incident_id"],
        incident["about_id"],
        incident["session_ids"],
    )
    return [as_stop(row) for row in rows]
