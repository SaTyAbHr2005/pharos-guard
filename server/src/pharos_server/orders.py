"""The orders for a device: what is stopped, and which evidence is wanted.

They go back with the answer to every batch, so this has to be fast. It works inside of
`async with database.company(...) as connection`, which is one transaction.
"""

import json
from typing import Any

from . import evidence
from .api.callers import write_time
from .envelopes import ServerKeys
from .signin import Device
from .stops import MOST_OPEN

MOST_WANTED = 50  # evidence at a time

# Every answer writes last_seen_at anyway, so the time of the orders costs no second write.
# The row stays locked until the transaction ends. So of two answers for one device, also from
# two servers, the second one waits here, then gets a newer time, and reads the stops after
# the first one did. A newer time therefore never comes with an older list. When the clock
# goes back, the time still goes on by a millisecond.
_SEEN = """
UPDATE devices SET last_seen_at = now(), orders_at = GREATEST(
    date_trunc('milliseconds', clock_timestamp()), orders_at + interval '1 millisecond')
WHERE tenant_id = $1 AND device_id = $2
RETURNING orders_at, (SELECT evidence_hours FROM tenants WHERE tenant_id = $1) AS evidence_hours"""
# The newest one is there even when there are more than allowed.
_STOPS = f"""
SELECT stop_id, kind, session_id, agent FROM stops
WHERE tenant_id = $1 AND (user_id = $2 OR user_id IS NULL) AND lifted_at IS NULL
ORDER BY made_at DESC, stop_id LIMIT {MOST_OPEN}"""  # noqa: S608


async def collect(connection: Any, device: Device) -> dict[str, Any]:
    """Note that this device was here, and return its orders."""
    seen = await connection.fetchrow(_SEEN, device.tenant_id, device.device_id)
    stops = await connection.fetch(_STOPS, device.tenant_id, device.user_id)
    hours = seen["evidence_hours"] if evidence.is_on() else 0  # without a store there is no place
    # While it is off, the device keeps nothing that it could send.
    wanted = await evidence.wanted(connection, device.tenant_id, device.device_id) if hours else []
    return {
        "tenant_id": device.tenant_id,
        "device_id": device.device_id,
        "issued_at": write_time(seen["orders_at"]),
        "stops": [dict(row) for row in stops],
        "evidence_hours": hours,
        "evidence_wanted": [
            {"evidence_id": one["evidence_id"], "event_id": one["event_id"]}
            for one in wanted[:MOST_WANTED]
        ],
    }


def sign(keys: ServerKeys, orders: dict[str, Any]) -> dict[str, Any]:
    """Return the envelope that goes into the answer."""
    return json.loads(keys.sign_orders(json.dumps(orders, ensure_ascii=False).encode()))
