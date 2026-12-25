"""Reports of people that a stop was wrong. A report changes nothing by itself."""

import asyncio
import re
from typing import Annotated, Any, Literal

from fastapi import APIRouter, Path, Query, Request, Response
from pydantic import BaseModel, ConfigDict, Field
from starlette.exceptions import HTTPException

from ..contracts import ActionId, ContractError, SessionId, from_value, parse
from ..detect.base import Part
from ..detect.secrets import Secrets
from ..ids import new_id
from .callers import Services, SignedIn, read_body, write_time
from .files import FromSecurity
from .sessions import REPORT_KEPT, list_cursor, short_report, write_cursor, write_down

router = APIRouter()

MAX_NOTE = 500  # characters
MOST = 50  # new reports of one person in 24 hours
_MAX_BODY = 16 << 10  # bytes
_MAX_PASSES = 8
_MARK = "[SECRET]"
_SECRETS = Secrets()
# Control characters except tab and new line, and the ones that change the reading direction.
_STRANGE = re.compile("[\x00-\x08\x0b-\x1f\x7f-\x9f\u202a-\u202e\u2066-\u2069]")

ReportId = Annotated[str, Path(pattern=r"^rep_[0-7][0-9A-HJKMNP-TV-Z]{25}$")]

_REPORT = """report.report_id, report.at, report.user_id, person.name, report.session_id,
    report.action_id, report.policy_ids, report.reason_code, report.tool_kind, report.tool_name,
    report.mcp_server, report.note, report.result, report.closed_at"""


class _Form(BaseModel):
    """What the dashboard sends. It is no message of its own, so it has no schema file."""

    model_config = ConfigDict(strict=True, frozen=True, extra="ignore")


class NewReport(_Form):
    """What a person sends."""

    session_id: SessionId
    action_id: ActionId
    note: Annotated[str, Field(max_length=MAX_NOTE)] | None = None


class Closing(_Form):
    """What the security team decided."""

    result: Literal["policy_changed", "stop_was_right", "other"]


def clean_note(note: str | None) -> str | None:
    """Return the note without passwords, keys and signs that nobody can see."""
    text = _STRANGE.sub("", (note or "").replace("\r\n", "\n")).strip()
    for _ in range(_MAX_PASSES):
        found = _SECRETS.look(Part("/note", "text", text)).found
        if not found:
            return text[:MAX_NOTE] or None
        for one in sorted(found, key=lambda one: one.start or 0, reverse=True):
            start = one.start or 0
            text = text[:start] + _MARK + text[start + (one.length or 0) :]
    return _MARK  # it never settles, so nothing of it is kept


def what_stopped(events: list[dict[str, Any]]) -> dict[str, Any]:
    """Say which policies stopped an action or a message, or asked the person about it.

    The events are those of one action, in their order. Its answer can be held back too.
    """
    stops = [one for one in events if (one["verdict"] or {}).get("decision") == "deny"]
    if not stops:
        if any(one["event_type"] == "action_finished" for one in events):
            raise HTTPException(409, "This action ran, and nobody was asked.")
        raise _not_there()
    tool = stops[-1]["tool"] or {}
    policies = dict.fromkeys(name for one in stops for name in one["verdict"]["policy_ids"])
    return {
        "policy_ids": list(policies)[:1000],
        "reason_code": stops[-1]["verdict"]["reason_code"],
        # PostgreSQL cannot keep a zero.
        **{
            name: value and value.replace("\0", "")
            for name, value in (
                ("tool_kind", tool.get("kind")),
                ("tool_name", tool.get("name")),
                ("mcp_server", tool.get("mcp_server")),
            )
        },
    }


@router.post("/reports", status_code=201)
async def report_stop(
    request: Request, response: Response, person: SignedIn, outside: Services
) -> dict[str, Any]:
    """Keep that a person says: this stop was wrong."""
    asked = await _read(NewReport, request)
    who = (person.tenant_id, person.user_id, asked.session_id)
    async with outside.database.company(person.tenant_id) as connection:
        known = await connection.fetchval(
            "SELECT 1 FROM sessions WHERE tenant_id = $1 AND user_id = $2 AND session_id = $3", *who
        )
    if not known:
        raise _not_there()
    events = await outside.history.action(
        person.tenant_id, asked.session_id, person.user_id, asked.action_id
    )
    stop = what_stopped(events)
    note = await asyncio.to_thread(clean_note, asked.note)
    async with outside.database.company(person.tenant_id) as connection:
        # Two requests of one person at the same time must not pass the limit together.
        await connection.execute(
            "SELECT pg_advisory_xact_lock(hashtextextended($1, 5))",
            f"{person.tenant_id}/{person.user_id}",
        )
        await _forget_old(connection, person.tenant_id)
        row = await connection.fetchrow(
            """UPDATE reports SET note = $5, policy_ids = $6, reason_code = $7,
                   result = NULL, closed_at = NULL
               WHERE tenant_id = $1 AND user_id = $2 AND session_id = $3 AND action_id = $4
               RETURNING report_id, result, at""",
            *who,
            asked.action_id,
            note,
            stop["policy_ids"],
            stop["reason_code"],
        )
        if row:
            response.status_code = 200
            return short_report(row)
        made = await connection.fetchval(
            """SELECT count(*) FROM reports
               WHERE tenant_id = $1 AND user_id = $2 AND at > now() - interval '24 hours'""",
            person.tenant_id,
            person.user_id,
        )
        if made >= MOST:
            raise HTTPException(429, f"You can send {MOST} reports in 24 hours. Try again later.")
        row = await connection.fetchrow(
            """INSERT INTO reports (tenant_id, user_id, session_id, action_id, note, policy_ids,
                   reason_code, report_id, tool_kind, tool_name, mcp_server)
               VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
               RETURNING report_id, result, at""",
            *who,
            asked.action_id,
            note,
            stop["policy_ids"],
            stop["reason_code"],
            new_id("rep"),
            stop["tool_kind"],
            stop["tool_name"],
            stop["mcp_server"],
        )
    return short_report(row)


@router.get("/reports")
async def list_reports(
    person: FromSecurity,
    outside: Services,
    status: Literal["open", "closed", "all"] = "open",
    cursor: Annotated[str | None, Query(max_length=200)] = None,
    limit: Annotated[int, Query(ge=1, le=200)] = 50,
) -> dict[str, Any]:
    """List the newest reports of the company, and which policies they are about."""
    last_at, _, last_id = list_cursor(cursor)
    async with outside.database.company(person.tenant_id) as connection:
        await _forget_old(connection, person.tenant_id)
        await write_down(connection, person, "list_reports")
        rows = await connection.fetch(
            f"""SELECT {_REPORT}
                FROM reports AS report JOIN users AS person USING (tenant_id, user_id)
                WHERE report.tenant_id = $1
                AND ($2::boolean IS NULL OR (report.result IS NULL) = $2)
                AND ($3::timestamptz IS NULL OR (report.at, report.report_id) < ($3, $4))
                ORDER BY report.at DESC, report.report_id DESC LIMIT $5""",  # noqa: S608
            person.tenant_id,
            None if status == "all" else status == "open",
            last_at,
            last_id,
            limit + 1,
        )
        policies = await connection.fetch(
            """SELECT policy_id, count(*) AS open
               FROM reports CROSS JOIN unnest(policy_ids) AS policy_id
               WHERE tenant_id = $1 AND result IS NULL
               GROUP BY policy_id ORDER BY open DESC, policy_id LIMIT 20""",
            person.tenant_id,
        )
    more = len(rows) > limit
    rows = rows[:limit]
    last = rows[-1] if rows else None
    return {
        "reports": [_report(row) for row in rows],
        "policies": [dict(row) for row in policies],
        "next_cursor": write_cursor(last["at"].isoformat(), last["session_id"], last["report_id"])
        if more
        else None,
    }


@router.patch("/reports/{report_id}")
async def close_report(
    report_id: ReportId, request: Request, person: FromSecurity, outside: Services
) -> dict[str, Any]:
    """Close a report with what came out of it."""
    asked = await _read(Closing, request)
    async with outside.database.company(person.tenant_id) as connection:
        row = await connection.fetchrow(
            f"""WITH report AS (
                    UPDATE reports SET result = $3, closed_at = now()
                    WHERE tenant_id = $1 AND report_id = $2 AND {REPORT_KEPT} RETURNING *)
                SELECT {_REPORT} FROM report JOIN users AS person USING (tenant_id, user_id)""",  # noqa: S608
            person.tenant_id,
            report_id,
            asked.result,
        )
        if row is None:
            raise HTTPException(404, "There is no such report.")
        await connection.execute(
            """INSERT INTO access_log
                   (tenant_id, user_id, action, session_id, owner_id, report_id)
               VALUES ($1, $2, 'close_report', $3, $4, $5)""",
            person.tenant_id,
            person.user_id,
            row["session_id"],
            row["user_id"],
            report_id,
        )
    return _report(row)


def _report(row: Any) -> dict[str, Any]:
    tool = {"kind": row["tool_kind"], "name": row["tool_name"], "mcp_server": row["mcp_server"]}
    return {
        **short_report(row),
        "user": {"id": row["user_id"], "name": row["name"]},
        "session_id": row["session_id"],
        "action_id": row["action_id"],
        "policy_ids": row["policy_ids"],
        "reason_code": row["reason_code"],
        "tool": tool if row["tool_kind"] else None,
        "note": row["note"],
        "closed_at": write_time(row["closed_at"]) if row["closed_at"] else None,
    }


async def _read(kind: Any, request: Request) -> Any:
    body = await read_body(request, _MAX_BODY)
    try:
        return from_value(kind, parse("request", body))
    except ContractError:
        raise HTTPException(422, "The request does not have the right form.") from None


async def _forget_old(connection: Any, tenant_id: str) -> None:
    await connection.execute(
        f"DELETE FROM reports WHERE tenant_id = $1 AND NOT {REPORT_KEPT}",  # noqa: S608
        tenant_id,
    )


def _not_there() -> HTTPException:
    return HTTPException(404, "There is no such action.")
