"""The full content behind an event of an incident: a device sends it, and somebody reads it."""

import logging
from typing import Annotated, Any, Literal

from fastapi import APIRouter, Path, Request
from pydantic import BaseModel, ConfigDict, ValidationError
from starlette.exceptions import HTTPException

from ..contracts import ContractError, parse
from ..evidence import MAX_TEXT, EvidenceError, NotWantedError
from ..incidents import add_history
from .callers import (
    SECURITY,
    AtDashboard,
    FromDevice,
    Services,
    read_body,
    read_reason,
    write_time,
)

router = APIRouter()
_log = logging.getLogger("pharos.api")
_MAX_BODY = 6 * MAX_TEXT + 4096  # JSON can need six bytes for one

EvidenceId = Annotated[str, Path(pattern=r"^evd_[0-7][0-9A-HJKMNP-TV-Z]{25}$")]
IncidentId = Annotated[str, Path(pattern=r"^inc_[0-7][0-9A-HJKMNP-TV-Z]{25}$")]


class _Answer(BaseModel):
    model_config = ConfigDict(strict=True, frozen=True, extra="ignore")

    held: bool


class _Content(_Answer):
    kind: Literal["input", "answer", "message"]
    text: str
    cut: bool


@router.post("/evidence/{evidence_id}")
async def send_evidence(
    evidence_id: EvidenceId, request: Request, device: FromDevice, outside: Services
) -> dict[str, str]:
    """Take the content that this device was asked for, or hear that it has none."""
    if outside.evidence is None:
        raise _not_wanted()
    try:
        # Before anything is read: only an answer that somebody waits for is worth it.
        row = await outside.evidence.asked(device, evidence_id)
        content = _read(await read_body(request, _MAX_BODY))
        if content is None:
            await outside.evidence.nothing(device, row)
            return {"status": "not_held"}
        await outside.evidence.keep(device, row, content.kind, content.text, content.cut)
    except NotWantedError:
        raise _not_wanted() from None
    except EvidenceError as problem:
        raise HTTPException(500, str(problem)) from None
    return {"status": "stored"}


def _read(body: bytes) -> _Content | None:
    try:
        value = parse("evidence", body)
        if not _Answer.model_validate(value).held:
            return None
        content = _Content.model_validate(value)
    except (ContractError, ValidationError):
        raise HTTPException(422, "The request does not have the right form.") from None
    if len(content.text.encode()) > MAX_TEXT:
        raise HTTPException(413, "The text is too large.")
    return content


def _not_wanted() -> HTTPException:
    return HTTPException(404, "Nobody waits for this evidence.")


@router.get("/incidents/{incident_id}/evidence/{evidence_id}")
async def open_evidence(
    incident_id: IncidentId,
    evidence_id: EvidenceId,
    request: Request,
    person: AtDashboard,
    outside: Services,
) -> dict[str, Any]:
    """Show the content behind one event to somebody who says why."""
    if SECURITY not in person.roles:
        raise HTTPException(403, "Only the security group can do this.")
    reason = read_reason(request)
    if outside.evidence is None:
        raise HTTPException(404, "There is no such evidence.")
    async with outside.database.company(person.tenant_id) as connection:
        row = await connection.fetchrow(
            """SELECT one.evidence_id, one.incident_id, one.event_id, one.user_id, one.status,
                   one.wrapped_key, one.stored_at, incident.user_id AS about
               FROM evidence AS one JOIN incidents AS incident USING (tenant_id, incident_id)
               WHERE one.tenant_id = $1 AND one.incident_id = $2 AND one.evidence_id = $3""",
            person.tenant_id,
            incident_id,
            evidence_id,
        )
        if row is None:
            raise HTTPException(404, "There is no such evidence.")
        if person.user_id in (row["about"], row["user_id"]):
            raise HTTPException(403, "Somebody else has to look at an incident about you.")
        if row["status"] != "stored":
            raise HTTPException(409, "This evidence is not stored.")
        # Saved before anything is read, so nobody can look without a trace.
        await connection.execute(
            """INSERT INTO access_log (tenant_id, user_id, action, owner_id, reason, evidence_id)
               VALUES ($1, $2, 'open_evidence', $3, $4, $5)""",
            person.tenant_id,
            person.user_id,
            row["user_id"],
            reason,
            evidence_id,
        )
    try:
        content = await outside.evidence.read(person.tenant_id, row)
    except EvidenceError as problem:
        _log.error("evidence %s cannot be shown: %s", evidence_id, problem)
        raise HTTPException(500, str(problem)) from None
    async with outside.database.company(person.tenant_id) as connection:
        await add_history(
            connection,
            person.tenant_id,
            incident_id,
            "evidence_seen",
            person.user_id,
            text=row["event_id"],
        )
    return {
        "evidence_id": evidence_id,
        "event_id": row["event_id"],
        "kind": content["kind"],
        "text": content["text"],
        "cut": content["cut"],
        "stored_at": write_time(row["stored_at"]),
    }
