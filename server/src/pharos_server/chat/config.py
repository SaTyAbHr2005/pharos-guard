"""Read the file with the channels and passwords of the chat services.

An error names the place in the file and never a value, because most values are secrets.
"""

import json
from pathlib import Path
from typing import Annotated, Any
from urllib.parse import urlsplit

from pydantic import AfterValidator, BaseModel, ConfigDict, Field, TypeAdapter, ValidationError

_MAX_FILE = 1 << 20


class ChatConfigError(RuntimeError):
    """The file cannot be used. The text never holds a value from it."""


def _webhook(address: str) -> str:
    try:
        parts = urlsplit(address)
        _ = parts.port  # fails when it is no number
        good = (
            parts.scheme == "https"
            and parts.hostname
            and parts.username is None
            and not parts.fragment
        )
    except ValueError:
        good = False
    if not good or not address.isascii() or not address.isprintable() or " " in address:
        raise ValueError("this is no https address")
    return address


def _group(name: str) -> str:
    if name == "self":
        raise ValueError("a request with the approver self is never sent")
    return name


Group = Annotated[str, Field(min_length=1, max_length=256), AfterValidator(_group)]
# Header values, so no spaces or signs that nobody can see.
Token = Annotated[str, Field(pattern=r"^[!-~]{16,500}$", repr=False)]
Webhook = Annotated[str, Field(max_length=4000), AfterValidator(_webhook)]


class _Part(BaseModel):
    model_config = ConfigDict(strict=True, frozen=True, extra="forbid", hide_input_in_errors=True)


class SlackSettings(_Part):
    """The Slack app of one company."""

    team_id: Annotated[str, Field(pattern=r"^T[A-Z0-9]{1,30}$")]
    bot_token: Token
    signing_secret: Token
    channels: dict[Group, Annotated[str, Field(pattern=r"^[CG][A-Z0-9]{1,30}$")]]
    details: bool = False


class TeamsSettings(_Part):
    """The workflows of one company in Teams, one for each channel."""

    channels: dict[Group, Webhook] = Field(repr=False)
    details: bool = False


class Company(_Part):
    """What one company uses."""

    slack: SlackSettings | None = None
    teams: TeamsSettings | None = None


TenantName = Annotated[str, Field(pattern=r"^ten_[0-7][0-9A-HJKMNP-TV-Z]{25}$")]
_FILE = TypeAdapter(dict[TenantName, Company])
_KNOWN = {"slack", "teams", "team_id", "bot_token", "signing_secret", "channels", "details"}


class Chat:
    """The checked file, and where the pages of the dashboard are."""

    def __init__(self, companies: dict[str, Company], dashboard_url: str) -> None:
        self.companies = companies
        self._pages = dashboard_url  # Settings has checked it

    def page(self, approval_id: str) -> str:
        """Return the address of the page of a request."""
        return f"{self._pages}/approvals/{approval_id}"

    @property
    def connect_page(self) -> str:
        """Return the address of the page that shows the code."""
        return f"{self._pages}/chat"

    def slack(self, tenant_id: str) -> SlackSettings | None:
        """Return the Slack app of this company."""
        company = self.companies.get(tenant_id)
        return company.slack if company else None


def read_chat(path: Path, dashboard_url: str) -> Chat:
    """Read and check the file."""
    companies = read_private(path, "chat", _FILE, _KNOWN)
    teams = [one.slack.team_id for one in companies.values() if one.slack]
    if len(teams) != len(set(teams)):
        # Otherwise nobody could say for which company somebody pressed a button.
        raise ChatConfigError("two companies in the chat file have the same team_id")
    return Chat(companies, dashboard_url)


def read_private(path: Path, name: str, shape: TypeAdapter, known: set[str]) -> Any:
    """Read a JSON file that holds passwords. An error only names places that are known."""
    try:
        with path.open("rb") as file:
            data = file.read(_MAX_FILE + 1)
    except OSError as problem:
        raise ChatConfigError(f"no {name} file: {type(problem).__name__}") from None
    if len(data) > _MAX_FILE:
        raise ChatConfigError(f"the {name} file is too large")
    try:
        value = json.loads(data.decode("utf-8"), object_pairs_hook=_once)
    except (ValueError, RecursionError):
        raise ChatConfigError(f"the {name} file is not JSON, or has a name twice") from None
    try:
        return shape.validate_python(value)
    except ValidationError as problem:
        raise ChatConfigError(f"the {name} file is wrong at: {_places(problem, known)}") from None


def _once(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
    found = dict(pairs)
    if len(found) != len(pairs):
        raise ValueError("a name is there twice")
    return found


def _places(problem: ValidationError, known: set[str]) -> str:
    """Name the wrong places. A name that is not ours could be a secret in the wrong place."""
    found = {
        ".".join(
            str(one) if one in known or str(one).startswith("ten_") else "?" for one in error["loc"]
        )
        for error in problem.errors(include_input=False, include_url=False, include_context=False)
    }
    return ", ".join(sorted(found)[:10])
