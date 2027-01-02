"""Read the records of vendors, for every company that wants it.

Run it with: python -m pharos_server.workers.vendor_records
PHAROS_HISTORY_FILE names a file like deploy/history.example.json. vendor_history.py reads
conversations and activities, and vendor_logs.py reads log files.
"""

import asyncio
import logging
from pathlib import Path

from pydantic import TypeAdapter, model_validator

from ..bundles import Engine
from ..chat.config import TenantName, _Part, read_private
from ..compliance import LogFiles, Records
from ..database import Database
from ..queue import Queue
from ..settings import read_settings
from . import vendor_history, vendor_logs
from .loop import serve, stop_signal

_log = logging.getLogger("pharos.history")


class Company(_Part):
    """The vendors of one company."""

    claude_enterprise: vendor_history.Source | None = None
    chatgpt_logs: vendor_logs.Source | None = None

    @model_validator(mode="after")
    def _one_at_least(self) -> "Company":
        if self.claude_enterprise is None and self.chatgpt_logs is None:
            raise ValueError("no vendor")
        return self


_FILE = TypeAdapter(dict[TenantName, Company])
_KNOWN = {
    *Company.model_fields,
    *vendor_history.Source.model_fields,
    *vendor_logs.Source.model_fields,
}


def read_companies(path: Path) -> dict[str, Company]:
    """Read and check the file."""
    return read_private(path, "history", _FILE, _KNOWN)


async def _main() -> None:
    settings = read_settings().need(
        "database_url", "nats_password", "decision_token", "history_file"
    )
    companies = read_companies(Path(settings.history_file))
    talks = {name: one.claude_enterprise for name, one in companies.items()}
    talks = {name: one for name, one in talks.items() if one}
    logs = {name: one.chatgpt_logs for name, one in companies.items()}
    logs = {name: one for name, one in logs.items() if one}
    stop = stop_signal()
    database = Database(settings.database_url)
    queue = Queue(settings.nats_url, settings.nats_user, settings.nats_password)
    engine = Engine(settings.decision_url, settings.decision_token)
    shared = (database, queue, engine)
    here = settings.history_url

    def talks_of(one: vendor_history.Source) -> Records:
        return Records(one.key, here)

    def logs_of(one: vendor_logs.Source) -> LogFiles:
        return LogFiles(one.key, one.workspace, here)

    workers = (
        (talks, vendor_history.Worker(*shared, talks, talks_of, stop)),
        (logs, vendor_logs.Worker(*shared, logs, logs_of, stop)),
    )
    await database.open()
    try:
        await asyncio.gather(*(serve(names, one.once, stop, _log) for names, one in workers))
    finally:
        for _, one in workers:
            await one.close()
        await engine.close()
        await queue.close()
        await database.close()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(name)s %(levelname)s %(message)s")
    logging.getLogger("httpx").setLevel(logging.WARNING)  # it would write down every request
    asyncio.run(_main())
