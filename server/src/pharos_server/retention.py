"""For how long a company keeps its data. See docs/contracts.md section 14, "How long data is
kept". An operator chooses the days, and workers/cleaner.py deletes."""

from typing import Any

from .api.callers import write_time

_ALL = {  # by default, at least, at most
    "previews": (30, 1, 30),
    "events": (400, 30, 3650),
    "reports": (180, 30, 180),
    "approvals": (400, 30, 400),
    "incidents": (365, 30, 365),
    "access_log": (730, 365, 3650),
    "people": (730, 30, 3650),
}
KINDS = tuple(_ALL)
DEFAULTS = {kind: one[0] for kind, one in _ALL.items()}
BOUNDS = {kind: one[1:] for kind, one in _ALL.items()}


async def days(connection: Any, tenant_id: str) -> dict[str, int]:
    """Return the days of every kind."""
    return {one["kind"]: one["days"] for one in await listed(connection, tenant_id)}


async def listed(connection: Any, tenant_id: str) -> list[dict[str, Any]]:
    """Return every kind with its days, when it was tidied up last, and how much went then."""
    rows = await connection.fetch(
        "SELECT kind, days, ran_at, deleted FROM retention WHERE tenant_id = $1", tenant_id
    )
    known = {row["kind"]: row for row in rows}
    found = []
    for kind in KINDS:
        row = known.get(kind) or {"days": None, "ran_at": None, "deleted": None}
        found.append(
            {
                "kind": kind,
                "days": row["days"] or DEFAULTS[kind],
                "ran_at": row["ran_at"] and write_time(row["ran_at"]),
                "deleted": row["deleted"],
            }
        )
    return found
