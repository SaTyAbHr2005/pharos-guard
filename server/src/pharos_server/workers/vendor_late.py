"""Open an incident when pharos-decision answered a vendor too late.

A vendor such as Copilot Studio waits for less than a second and can then run the tool. The
listener on the internet only counts such answers. It may not write an incident itself.
"""

from datetime import UTC, datetime
from typing import Any

from ..database import Database
from ..ids import new_id
from ..incidents import add_history, save
from . import sequences

_RULE = "gap.vendor_late"
_NOBODY = """
SELECT device_id FROM vendor_person($1, $2, '', NULL, NULL, $3, $4, NULL)"""
# One line in an hour, so that a bad day does not fill the incident.
_NEW = """
SELECT vendor, late_total, late_told FROM vendor_connections
WHERE tenant_id = $1 AND late_told < late_total
AND (late_told_at IS NULL OR late_told_at < now() - interval '1 hour')
ORDER BY vendor FOR UPDATE"""
_TOLD = """
UPDATE vendor_connections SET late_told = $3, late_told_at = now()
WHERE tenant_id = $1 AND vendor = $2"""


async def tell(database: Database, tenant_id: str) -> None:
    """Put what is new into the open incident of each vendor, or open one."""
    async with database.company(tenant_id) as connection:
        for row in await connection.fetch(_NEW, tenant_id):
            await _tell(connection, tenant_id, row)


async def _tell(connection: Any, tenant_id: str, row: Any) -> None:
    device_id = await connection.fetchval(
        _NOBODY, tenant_id, row["vendor"], new_id("usr"), new_id("dev")
    )
    # The same lock as for everything else about a device.
    await connection.execute(
        "SELECT pg_advisory_xact_lock(hashtextextended($1, 21))", f"{tenant_id}/{device_id}"
    )
    open_ones = await connection.fetch(sequences._OF_DEVICE, tenant_id, device_id, [])
    known = [sequences._loaded(one) for one in open_ones]
    rule = next(one for one in sequences.read_rules() if one.id == _RULE)
    fact = sequences.Fact(datetime.now(UTC), 0, "", 0, "", "", device_id)
    sequences.add_to_device(known, rule, fact)
    await save(connection, tenant_id, known)
    (incident,) = [one for one in known if f"{_RULE}@{rule.version}" in one.rules][:1]
    text = f"Answers that came too late: {row['late_total'] - row['late_told']} more"
    await add_history(connection, tenant_id, incident.incident_id, "grew", None, text)
    await connection.execute(_TOLD, tenant_id, row["vendor"], row["late_total"])
