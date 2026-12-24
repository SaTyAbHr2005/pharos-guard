"""Who is signed in, the numbers of the last days, and the agents."""

from datetime import UTC, datetime, timedelta
from typing import Annotated, Any

from fastapi import APIRouter, Query

from .callers import ADMIN, SECURITY, Services, SignedIn, write_time

router = APIRouter()

_MOST = 20
_DAY = timedelta(days=1)
_WHERE = """FROM sessions WHERE tenant_id = $1 AND ($2::text IS NULL OR user_id = $2)
    AND last_event_at >= $3 AND last_event_at < $4"""


@router.get("/me")
async def show_me(person: SignedIn, outside: Services) -> dict[str, Any]:
    """Say who is signed in."""
    async with outside.database.company(person.tenant_id) as connection:
        row = await connection.fetchrow(
            """SELECT person.name, company.name AS company
               FROM users AS person JOIN tenants AS company USING (tenant_id)
               WHERE person.tenant_id = $1 AND person.user_id = $2""",
            person.tenant_id,
            person.user_id,
        )
    return {
        "user": {"id": person.user_id, "name": row["name"]},
        "company": {"id": person.tenant_id, "name": row["company"]},
        "roles": [one for one in (ADMIN, SECURITY) if one in person.roles],
    }


@router.get("/overview")
async def show_overview(
    person: SignedIn, outside: Services, days: Annotated[int, Query(ge=1, le=90)] = 7
) -> dict[str, Any]:
    """Count sessions. No names of people, and nothing for each person."""
    everybody = SECURITY in person.roles
    end = datetime.now(UTC)
    start = end - days * _DAY
    asked = (person.tenant_id, None if everybody else person.user_id, start, end)
    async with outside.database.company(person.tenant_id) as connection:
        found = await connection.fetch(
            f"""SELECT floor(extract(epoch FROM last_event_at - $3) / 86400)::int AS day,
                    count(*) AS sessions, count(*) FILTER (WHERE stopped) AS stopped
                {_WHERE} GROUP BY 1""",  # noqa: S608
            *asked,
        )
        agents = await connection.fetch(
            f"""SELECT agent, count(*) AS sessions, count(*) FILTER (WHERE stopped) AS stopped
                {_WHERE} GROUP BY agent ORDER BY sessions DESC, agent LIMIT {_MOST}""",  # noqa: S608
            *asked,
        )
        labels = await connection.fetch(
            f"""SELECT label, count(*) AS sessions
                FROM (SELECT unnest(labels) AS label {_WHERE}) AS one
                GROUP BY label ORDER BY sessions DESC, label LIMIT {_MOST}""",  # noqa: S608
            *asked,
        )
    known = {row["day"]: row for row in found}
    return {
        "scope": "company" if everybody else "own",
        "from": write_time(start),
        "days": [
            {
                "from": write_time(start + day * _DAY),
                "sessions": known[day]["sessions"] if day in known else 0,
                "stopped": known[day]["stopped"] if day in known else 0,
            }
            for day in range(days)
        ],
        "agents": [dict(row) for row in agents],
        "labels": [dict(row) for row in labels],
    }


@router.get("/agents")
async def list_agents(person: SignedIn, outside: Services) -> dict[str, Any]:
    """List the connectors, and how many devices have which protection level."""
    everybody = bool({SECURITY, ADMIN} & set(person.roles))
    async with outside.database.company(person.tenant_id) as connection:
        rows = await connection.fetch(
            """SELECT connector, protection_level, count(*) AS devices,
                   max(device.last_seen_at) AS last_seen_at
               FROM connectors JOIN devices AS device USING (tenant_id, device_id)
               WHERE tenant_id = $1 AND ($2::text IS NULL OR device.user_id = $2)
               AND device.revoked_at IS NULL AND protection_level IS NOT NULL
               GROUP BY connector, protection_level ORDER BY connector""",
            person.tenant_id,
            None if everybody else person.user_id,
        )
    found: dict[str, dict[str, Any]] = {}
    for row in rows:
        one = found.setdefault(
            row["connector"],
            {
                "connector": row["connector"],
                "devices": {"protected": 0, "partly_protected": 0, "monitor_only": 0},
                "last_seen_at": None,
            },
        )
        one["devices"][row["protection_level"]] = row["devices"]
        seen = write_time(row["last_seen_at"]) if row["last_seen_at"] else None
        one["last_seen_at"] = max(filter(None, (one["last_seen_at"], seen)), default=None)
    return {"scope": "company" if everybody else "own", "connectors": list(found.values())}
