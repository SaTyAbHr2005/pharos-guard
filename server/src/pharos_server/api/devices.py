"""What a device needs: enrolment, bundles and a place for its events."""

import json
from datetime import UTC, datetime, timedelta
from typing import Any

from fastapi import APIRouter, Request
from fastapi.responses import Response
from pydantic import BaseModel, ConfigDict, Field, ValidationError
from starlette.exceptions import HTTPException

from ..contracts import ContractError, DeviceId, Event, PublicKey, TenantId, Time, decode, encode
from ..envelopes import ENROLLMENT, EVENT_BATCH, EnvelopeError, open_envelope, public_key, to_base64
from ..ids import is_valid_id, new_id
from ..queue import Batch
from ..signin import NotSignedIn, device_name
from .callers import FromDevice, Services, SignedIn, read_body

router = APIRouter()

_MAX_ENROLLMENT = 16 << 10
_MAX_BATCH = 8 << 20
_MAX_EVENTS = 500
_CLOCKS = timedelta(minutes=10)


class _Strict(BaseModel):
    model_config = ConfigDict(strict=True, extra="ignore")


class _Enrollment(_Strict):
    tenant_id: TenantId
    public_key: PublicKey
    requested_at: Time


class _EventBatch(_Strict):
    tenant_id: TenantId
    device_id: DeviceId
    events: list[dict[str, Any]] = Field(max_length=_MAX_EVENTS)


def _now() -> str:
    return datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"


@router.get("/companies/{tenant_id}/sign-in")
async def sign_in(tenant_id: str, outside: Services) -> dict[str, str]:
    """Say where the people of a company sign in."""
    if is_valid_id(tenant_id):
        async with outside.database.company(tenant_id) as connection:
            row = await connection.fetchrow(
                "SELECT issuer, client_id FROM tenants WHERE tenant_id = $1", tenant_id
            )
        if row is not None:
            return dict(row)
    raise HTTPException(404, "There is no such company.")


@router.post("/devices/enroll")
async def enroll(request: Request, person: SignedIn, outside: Services) -> dict[str, Any]:
    """Register a device for the person who signed in."""
    try:
        envelope = open_envelope(await read_body(request, _MAX_ENROLLMENT))
        wanted = _Enrollment.model_validate_json(envelope.unverified_payload())
        key = public_key(wanted.public_key)
        # The device proves that it has the private key.
        envelope.verify(ENROLLMENT, [key])
    except (EnvelopeError, ValidationError, ValueError):
        raise HTTPException(400, "This is not a valid enrolment.") from None
    if wanted.tenant_id != person.tenant_id:
        raise HTTPException(403, "You signed in at another company.")
    asked = datetime.strptime(wanted.requested_at, "%Y-%m-%dT%H:%M:%S.%fZ").replace(tzinfo=UTC)
    if abs(datetime.now(UTC) - asked) > _CLOCKS:
        raise HTTPException(400, "The clock of this device is wrong.")
    async with outside.database.company(person.tenant_id) as connection:
        await connection.execute(
            """INSERT INTO devices (tenant_id, device_id, user_id, public_key)
               VALUES ($1, $2, $3, $4)
               ON CONFLICT (tenant_id, public_key) DO NOTHING""",
            person.tenant_id,
            new_id("dev"),
            person.user_id,
            key,
        )
        device_id = await connection.fetchval(
            """SELECT device_id FROM devices
               WHERE tenant_id = $1 AND public_key = $2 AND user_id = $3 AND revoked_at IS NULL""",
            person.tenant_id,
            key,
            person.user_id,
        )
    if device_id is None:
        raise HTTPException(409, "This key belongs to another device.")
    return {
        "tenant_id": person.tenant_id,
        "user_id": person.user_id,
        "device_id": device_id,
        "groups": list(person.groups),
        "signing_keys": outside.keys.public(),
        "fingerprint_key": to_base64(outside.keys.fingerprint_key(person.tenant_id)),
    }


@router.get("/bundles/latest")
async def latest_bundle(device: FromDevice, outside: Services) -> Response:
    """Return the newest bundle, exactly as it was signed."""
    async with outside.database.company(device.tenant_id) as connection:
        envelope = await connection.fetchval(
            """SELECT envelope FROM bundles WHERE tenant_id = $1
               ORDER BY bundle_version DESC LIMIT 1""",
            device.tenant_id,
        )
    if envelope is None:
        raise HTTPException(404, "There are no policies yet.")
    return Response(envelope, media_type="application/json")


@router.post("/event-batches")
async def add_events(request: Request, outside: Services) -> dict[str, Any]:
    """Take the events of a device. After this answer it may forget them."""
    body = await read_body(request, _MAX_BATCH)
    try:
        envelope = open_envelope(body)
    except EnvelopeError:
        raise HTTPException(400, "This is not a signed batch.") from None
    if len(envelope.signatures) != 1:
        raise HTTPException(400, "This is not a signed batch.")
    device, key = await outside.sign_in.find_device(*device_name(envelope.signatures[0][0]))
    try:
        payload = envelope.verify(EVENT_BATCH, [key])
    except EnvelopeError:
        raise NotSignedIn from None
    try:
        batch = _EventBatch.model_validate(json.loads(payload))
    except (ValidationError, ValueError, RecursionError):
        raise HTTPException(422, "The batch does not have the right form.") from None
    if (batch.tenant_id, batch.device_id) != (device.tenant_id, device.device_id):
        raise HTTPException(422, "The batch belongs to another device.")
    received_at = _now()
    events = [_check(event, device, received_at) for event in batch.events]
    if events:
        await outside.queue.put(Batch(device.tenant_id, received_at, events))
    async with outside.database.company(device.tenant_id) as connection:
        version = await connection.fetchval(
            "SELECT max(bundle_version) FROM bundles WHERE tenant_id = $1", device.tenant_id
        )
        await connection.execute(
            "UPDATE devices SET last_seen_at = now() WHERE tenant_id = $1 AND device_id = $2",
            device.tenant_id,
            device.device_id,
        )
    return {"accepted": len(events), "bundle_version": version or 0, "groups": list(device.groups)}


def _check(value: dict[str, Any], device: Any, received_at: str) -> dict[str, Any]:
    """Refuse an event that is broken or in the name of somebody else."""
    try:
        event = decode(Event, json.dumps(value).encode())
    except (ContractError, ValueError):
        raise HTTPException(422, "An event does not have the right form.") from None
    named = (
        event.tenant_id,
        event.actor.device_id,
        event.actor.user_id,
        event.actor.identity_source,
    )
    if named != (device.tenant_id, device.device_id, device.user_id, "enrolled"):
        raise HTTPException(422, "An event belongs to somebody else.")
    if "\\u0000" in json.dumps(value):
        raise HTTPException(422, "An event holds a character that cannot be stored.")
    return {**json.loads(encode(event)), "received_at": received_at}
