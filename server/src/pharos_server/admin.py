"""Commands for the person who runs the server. Run them with: python -m pharos_server.admin

They use the owner of the databases, which the API and the worker never do.
"""

import argparse
import asyncio
import json
import sys
from datetime import UTC, datetime
from pathlib import Path

import asyncpg
import httpx

from .contracts import Bundle, ContractError, decode, encode
from .contracts import Settings as PolicySettings
from .database import migrate
from .envelopes import EnvelopeError, make_keys, read_keys
from .history import History, HistoryError
from .ids import new_id
from .queue import Queue, QueueError
from .settings import Settings, SettingsError, read_settings
from .signin import is_safe


class AdminError(RuntimeError):
    """The command cannot be done. The text is for the person who typed it."""


async def setup(settings: Settings) -> str:
    """Make or update every table and the queue."""
    settings.need("database_owner_url", "postgres_app_password", "nats_password")
    settings.need("clickhouse_password", "keys_file")
    keys = Path(settings.keys_file)
    if not keys.exists():
        make_keys(keys)
    read_keys(keys)
    new = await migrate(settings.database_owner_url, settings.postgres_app_password)
    history = History(
        settings.clickhouse_url, settings.clickhouse_user, settings.clickhouse_password
    )
    queue = Queue(settings.nats_url, settings.nats_user, settings.nats_password)
    try:
        await history.setup()
        await queue.setup()
    finally:
        await history.close()
        await queue.close()
    return f"ready, {len(new)} new migrations"


async def add_company(
    settings: Settings, name: str, issuer: str, client_id: str, audience: str
) -> str:
    """Register a company and its login service, and return its ID."""
    if not is_safe(issuer):
        raise AdminError("the issuer needs an https address")
    connection = await _owner(settings)
    try:
        found = await connection.fetchval("SELECT tenant_id FROM tenants WHERE issuer = $1", issuer)
        if found:
            return found
        tenant_id = new_id("ten")
        await connection.execute(
            """INSERT INTO tenants (tenant_id, name, issuer, client_id, audience)
               VALUES ($1, $2, $3, $4, $5)""",
            tenant_id,
            name,
            issuer,
            client_id,
            audience,
        )
        return tenant_id
    finally:
        await connection.close()


async def publish(settings: Settings, tenant_id: str, folder: Path, rules: Path) -> int:
    """Check, sign and publish the policies of a folder. Return the new number."""
    settings.need("decision_token", "keys_file")
    keys = read_keys(Path(settings.keys_file))
    policies = read_policies(folder)
    try:
        wanted = PolicySettings.model_validate_json(rules.read_bytes())
    except ValueError:
        raise AdminError(f"{rules.name} does not have the right form") from None
    connection = await _owner(settings)
    try:
        async with connection.transaction():
            # Two people who publish at the same time get two numbers.
            known = await connection.fetchval(
                "SELECT tenant_id FROM tenants WHERE tenant_id = $1 FOR UPDATE", tenant_id
            )
            if known is None:
                raise AdminError("there is no such company")
            last = await connection.fetchval(
                "SELECT max(bundle_version) FROM bundles WHERE tenant_id = $1", tenant_id
            )
            version = (last or 0) + 1
            created = datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"
            bundle = Bundle(
                schema_version="1.0",
                tenant_id=tenant_id,
                bundle_version=version,
                created_at=created,
                signing_keys=keys.public(),
                policies=policies,
                settings=wanted,
            )
            payload = encode(bundle)
            decode(Bundle, payload)
            words = await check_bundle(settings, payload)
            await connection.execute(
                "INSERT INTO bundles (tenant_id, bundle_version, envelope) VALUES ($1, $2, $3)",
                tenant_id,
                version,
                keys.sign_bundle(payload).decode("ascii"),
            )
            await connection.executemany(
                """INSERT INTO policy_words (tenant_id, policy_id, title, what, why, next)
                   VALUES ($1, $2, $3, $4, $5, $6)
                   ON CONFLICT (tenant_id, policy_id) DO UPDATE SET title = excluded.title,
                       what = excluded.what, why = excluded.why, next = excluded.next""",
                [
                    (tenant_id, one["id"], one["title"], one["what"], one["why"], one["next"])
                    for one in words
                ],
            )
        return version
    finally:
        await connection.close()


def read_policies(folder: Path) -> list[dict[str, str]]:
    """Read a folder with one policy in each file."""
    found = sorted(folder.iterdir())
    if not found or any(one.suffix != ".cedar" or not one.is_file() for one in found):
        raise AdminError("the folder needs policies, and only .cedar files belong in it")
    return [
        {"id": one.name.removesuffix(".cedar"), "mode": "enforce", "cedar": one.read_text("utf-8")}
        for one in found
    ]


async def check_bundle(settings: Settings, payload: bytes) -> list[dict[str, str | None]]:
    """Ask pharos-decision, and return what the policies say to people.

    Only the engine that uses a policy can say that it is right.
    """
    async with httpx.AsyncClient(timeout=30, trust_env=False) as client:
        try:
            answer = await client.post(
                settings.decision_url.rstrip("/") + "/v1/bundles/check",
                content=payload,
                headers={
                    "Authorization": f"Bearer {settings.decision_token}",
                    "Content-Type": "application/json",
                },
            )
            found = answer.json()
        except (httpx.HTTPError, ValueError) as problem:
            raise AdminError(f"pharos-decision does not answer: {type(problem).__name__}") from None
    if answer.status_code != httpx.codes.OK:
        raise AdminError(f"pharos-decision answered {answer.status_code}")
    if found["problems"]:
        raise AdminError("these policies cannot be used:\n" + "\n".join(found["problems"]))
    return found["policies"]


async def revoke(settings: Settings, tenant_id: str, device_id: str) -> str:
    """Take a device out. The server does not accept anything from it any more."""
    connection = await _owner(settings)
    try:
        found = await connection.fetchval(
            """UPDATE devices SET revoked_at = COALESCE(revoked_at, now())
               WHERE tenant_id = $1 AND device_id = $2 RETURNING device_id""",
            tenant_id,
            device_id,
        )
    finally:
        await connection.close()
    if found is None:
        raise AdminError("there is no such device")
    return found


async def set_evidence(settings: Settings, tenant_id: str, hours: int) -> str:
    """Say for how many hours the devices of a company keep the full content. 0 is off."""
    connection = await _owner(settings)
    try:
        found = await connection.fetchval(
            "UPDATE tenants SET evidence_hours = $2 WHERE tenant_id = $1 RETURNING tenant_id",
            tenant_id,
            hours,
        )
    finally:
        await connection.close()
    if found is None:
        raise AdminError("there is no such company")
    return f"evidence: {hours} hours" if hours else "evidence: off"


async def _owner(settings: Settings) -> asyncpg.Connection:
    settings.need("database_owner_url")
    return await asyncpg.connect(settings.database_owner_url, timeout=5, command_timeout=30)


def main(words: list[str] | None = None) -> int:
    """Run one command."""
    parser = argparse.ArgumentParser(prog="pharos_server.admin")
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("setup", help="make or update the tables and the queue")
    company = commands.add_parser("add-company", help="register a company and its login service")
    company.add_argument("name")
    company.add_argument("issuer")
    company.add_argument("--client-id", default="pharos")
    company.add_argument("--audience", default="pharos-api")
    bundle = commands.add_parser("publish", help="publish the policies of a folder")
    bundle.add_argument("company")
    bundle.add_argument("policies", type=Path)
    bundle.add_argument("settings", type=Path)
    device = commands.add_parser("revoke-device", help="take a device out")
    device.add_argument("company")
    device.add_argument("device")
    evidence = commands.add_parser("evidence", help="keep the full content on the devices")
    evidence.add_argument("company")
    evidence.add_argument("hours", type=int, choices=range(73), metavar="hours")
    given = parser.parse_args(words)
    settings = read_settings()
    work = {
        "setup": lambda: setup(settings),
        "add-company": lambda: add_company(
            settings, given.name, given.issuer, given.client_id, given.audience
        ),
        "publish": lambda: publish(settings, given.company, given.policies, given.settings),
        "revoke-device": lambda: revoke(settings, given.company, given.device),
        "evidence": lambda: set_evidence(settings, given.company, given.hours),
    }[given.command]
    try:
        answer = asyncio.run(work())
    except (AdminError, SettingsError, EnvelopeError, ContractError) as problem:
        print(f"error: {problem}", file=sys.stderr)
        return 1
    except (HistoryError, QueueError, asyncpg.PostgresError, OSError) as problem:
        print(f"error: {type(problem).__name__}: {problem}", file=sys.stderr)
        return 1
    print(json.dumps(answer) if not isinstance(answer, str) else answer)
    return 0


if __name__ == "__main__":
    sys.exit(main())
