"""How the connections to vendor clouds are doing. It shows no person."""

import json
from datetime import UTC, datetime
from typing import Any

from fastapi import APIRouter

from .. import bundles
from .callers import Services, write_time
from .policies import Reader

router = APIRouter()

_MOST_TOOLS = 50
_NUMBERS = ("requests", "denied", "refused", "unknown_types", "late")
_VENDORS = """
SELECT COALESCE(one.vendor, history.vendor) AS vendor, one.last_request_at, one.last_verdict_ms,
    one.day, one.requests, one.denied, one.refused, one.unknown_types, one.late, one.tools_unknown,
    history.vendor IS NOT NULL AS has_history, history.last_run_at, history.problem, history.events
FROM (SELECT * FROM vendor_connections WHERE tenant_id = $1) AS one
FULL JOIN (SELECT * FROM vendor_imports WHERE tenant_id = $1) AS history USING (vendor)
ORDER BY 1"""


@router.get("/vendors")
async def list_vendors(person: Reader, outside: Services) -> dict[str, Any]:
    """Say how each connection is doing, and which tools nobody has described yet."""
    async with outside.database.company(person.tenant_id) as connection:
        rows = await connection.fetch(_VENDORS, person.tenant_id)
        newest = await bundles.read(connection, outside.keys, person.tenant_id) if rows else None
    described = {(one.server, one.tool) for one in newest.settings.mcp_tools} if newest else set()
    today = datetime.now(UTC).date()
    return {"vendors": [_vendor(row, described, today) for row in rows]}


def _vendor(row: Any, described: set[tuple[str, str]], today: Any) -> dict[str, Any]:
    # The numbers are about the day of the last request.
    fresh = row["day"] == today
    return {
        "vendor": row["vendor"],
        "last_request_at": _time(row["last_request_at"]),
        "last_verdict_ms": row["last_verdict_ms"],
        "today": {name: row[name] if fresh else 0 for name in _NUMBERS},
        "tools_unknown": tools(row["tools_unknown"], described),
        "history": {
            "last_run_at": _time(row["last_run_at"]),
            "problem": row["problem"],
            "events": row["events"],
        }
        if row["has_history"]
        else None,
    }


def tools(kept: str | None, described: set[tuple[str, str]]) -> list[dict[str, Any]]:
    """Return the tools that are used most, without those that somebody has described since.

    They are kept as {server: {tool: count}}.
    """
    found = [
        {"server": server, "tool": tool, "count": count}
        for server, names in json.loads(kept or "{}").items()
        for tool, count in names.items()
        if (server, tool) not in described
    ]
    return sorted(found, key=lambda one: (-one["count"], one["server"], one["tool"]))[:_MOST_TOOLS]


def _time(moment: datetime | None) -> str | None:
    return write_time(moment) if moment else None
