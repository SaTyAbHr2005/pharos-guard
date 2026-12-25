"""Read the file with the addresses and passwords for alerts.

An error names the place in the file and never a value, because most values are secrets.
"""

import hashlib
from dataclasses import dataclass
from pathlib import Path
from typing import Annotated, Literal

from pydantic import BaseModel, ConfigDict, Field, TypeAdapter, model_validator

from ..chat.config import TenantName, Token, Webhook, read_private

SEVERITIES = ("critical", "high", "medium", "low")  # the worst one first

_NAME = r"[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?"
_HOST = rf"{_NAME}(\.{_NAME})*"
_WORD = r"[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+"
Host = Annotated[str, Field(pattern=rf"^{_HOST}$", max_length=253)]
# So strict that no address can add a header or a second address.
Address = Annotated[str, Field(pattern=rf"^{_WORD}(\.{_WORD})*@{_HOST}$", max_length=254)]


class _Part(BaseModel):
    model_config = ConfigDict(strict=True, frozen=True, extra="forbid", hide_input_in_errors=True)


class EmailSettings(_Part):
    """The mail server of one company, and who gets its alerts."""

    host: Host
    port: Annotated[int, Field(ge=1, le=65535)]
    user: Annotated[str, Field(pattern=r"^[ -~]{1,254}$", repr=False)]
    password: Annotated[str, Field(pattern=r"^[ -~]{1,500}$", repr=False)]
    sender: Address = Field(alias="from")
    to: Annotated[list[Address], Field(min_length=1, max_length=20)]


class WebhookSettings(_Part):
    """One address that gets web requests. The address can be a secret too."""

    url: Webhook = Field(repr=False)
    secret: Token


@dataclass(frozen=True)
class Destination:
    """One address that gets every alert once."""

    name: str  # in the database. A hash, so it is the same after a restart and says nothing
    place: str  # for the log, as counted in the file
    email: str | None = None
    webhook: WebhookSettings | None = None


class Company(_Part):
    """What one company uses."""

    min_severity: Literal["low", "medium", "high", "critical"]
    details: bool = False
    email: EmailSettings | None = None
    webhooks: Annotated[list[WebhookSettings], Field(max_length=10)] = []

    @model_validator(mode="after")
    def _is_clear(self) -> "Company":
        names = [one.name for one in self.destinations("")]
        if not names or len(names) != len(set(names)):
            raise ValueError("no address, or one is there twice")
        return self

    @property
    def severities(self) -> list[str]:
        """Return the severities that lead to an alert."""
        return list(SEVERITIES[: SEVERITIES.index(self.min_severity) + 1])

    def destinations(self, tenant_id: str) -> list[Destination]:
        """Return every address, each with a name that does not tell the address."""

        def name(kind: str, address: str) -> str:
            made = hashlib.sha256(f"{tenant_id}\n{kind}\n{address}".encode())
            return f"{kind}:{made.hexdigest()[:32]}"

        return [
            Destination(name("email", one.lower()), f"email {number}", email=one)
            for number, one in enumerate(self.email.to if self.email else (), 1)
        ] + [
            Destination(name("webhook", one.url), f"webhook {number}", webhook=one)
            for number, one in enumerate(self.webhooks, 1)
        ]


_FILE = TypeAdapter(dict[TenantName, Company])
_KNOWN = {"min_severity", "details", "email", "webhooks", "url", "secret"} | {
    "host", "port", "user", "password", "from", "to",
}  # fmt: skip


def read_alerts(path: Path) -> dict[str, Company]:
    """Read and check the file."""
    return read_private(path, "alerts", _FILE, _KNOWN)
