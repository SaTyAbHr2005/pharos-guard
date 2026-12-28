"""Read the settings of the server from the environment."""

import os
from dataclasses import dataclass, field, fields
from urllib.parse import urlsplit

_LEAST_TOKEN = 32  # characters


class SettingsError(RuntimeError):
    """A setting is missing or wrong. The text never holds its value."""


def _name(field_name: str) -> str:
    return "PHAROS_" + field_name.upper()


@dataclass(frozen=True)
class Settings:
    """Every value is named PHAROS_ and the field in capitals."""

    database_url: str = field(default="", repr=False)
    database_owner_url: str = field(default="", repr=False)  # only to set things up
    postgres_app_password: str = field(default="", repr=False)  # only to set things up
    postgres_cleaner_password: str = field(default="", repr=False)  # only to set things up
    postgres_vendor_password: str = field(default="", repr=False)  # only to set things up
    nats_url: str = "nats://127.0.0.1:47611"
    nats_user: str = "pharos_api"
    nats_password: str = field(default="", repr=False)
    clickhouse_url: str = "http://127.0.0.1:47612"
    clickhouse_user: str = "pharos_reader"
    clickhouse_password: str = field(default="", repr=False)
    decision_url: str = "http://127.0.0.1:47616"
    decision_token: str = field(default="", repr=False)
    keys_file: str = ""
    # Behind the fingerprints of registered files. Not the one in the keys file, because
    # devices get a key that is made from that one.
    fingerprint_secret: str = field(default="", repr=False)
    # The folder of the model for orders in a text. Without it nobody looks for them.
    orders_model: str = ""
    # Where people find the dashboard. The address of an approval starts with it.
    dashboard_url: str = ""
    # The names of the dashboard at the login services, with commas. Only a token that was made
    # for one of them can decide. An agent can open the sign-in of the edge by itself.
    decision_clients: str = "pharos-dashboard"
    # The file with the channels and passwords of Slack and Teams. Without it nothing is sent.
    chat_file: str = ""
    # The file with the addresses and passwords for alerts. Without it nothing is sent.
    alerts_file: str = ""
    # What pharos-decision shows to the routes under /internal. Without it there are none.
    vendor_token: str = field(default="", repr=False)
    # The file with the keys for the history of vendors. Only one worker may have it.
    history_file: str = ""
    # Another address for the history, only for tests and only on this computer.
    history_url: str = ""
    # The object store for evidence. Without its address, evidence is off for every company.
    store_url: str = ""
    store_region: str = "us-east-1"
    store_bucket: str = "pharos-evidence"
    store_key: str = field(default="", repr=False)
    store_secret: str = field(default="", repr=False)
    # The one host that may be asked without https, such as a service of the same compose file.
    # This computer always may. What is stored is encrypted before.
    store_http_host: str = ""
    # Behind the keys of evidence. The old ones, with commas, can only read. An old one is
    # needed for a year after it was replaced.
    evidence_secret: str = field(default="", repr=False)
    evidence_old_secrets: str = field(default="", repr=False)

    def __post_init__(self) -> None:
        """Refuse an address that somebody on the way could change."""
        if self.dashboard_url and not _is_origin(self.dashboard_url):
            raise SettingsError(
                "PHAROS_DASHBOARD_URL needs an https address without a path. "
                "Only for this computer it can be http"
            )
        if self.store_url and not _is_origin(self.store_url, self.store_http_host):
            raise SettingsError(
                "PHAROS_STORE_URL needs an https address without a path. It can be http for "
                "this computer, and for the host that PHAROS_STORE_HTTP_HOST names"
            )

        if self.vendor_token and len(self.vendor_token) < _LEAST_TOKEN:
            raise SettingsError(f"PHAROS_VENDOR_TOKEN needs at least {_LEAST_TOKEN} characters")
        if self.history_url and not (
            _is_origin(self.history_url) and self.history_url.startswith("http:")
        ):
            raise SettingsError("PHAROS_HISTORY_URL can only be an http address of this computer")

    def need(self, *names: str) -> "Settings":
        """Stop when one of these is empty."""
        missing = [_name(name) for name in names if not getattr(self, name)]
        if missing:
            raise SettingsError(f"not set: {', '.join(missing)}")
        return self


def _is_origin(address: str, http_host: str = "") -> bool:
    try:
        parts = urlsplit(address)
        host, port = parts.hostname, parts.port
    except ValueError:
        return False
    here = host in ("127.0.0.1", "::1", "localhost") or (http_host and host == http_host)
    if not host or not (parts.scheme == "https" or (parts.scheme == "http" and here)):
        return False
    # Built again from its parts, it has to be the same. So nothing else is in it.
    name = f"[{host}]" if ":" in host else host
    if not all(one.isascii() and (one.isalnum() or one in "-.:[]") for one in name):
        return False
    return address == f"{parts.scheme}://{name}" + (f":{port}" if port is not None else "")


def read_settings() -> Settings:
    """Return the settings of this process."""
    found = {
        one.name: os.environ[_name(one.name)]
        for one in fields(Settings)
        if _name(one.name) in os.environ
    }
    return Settings(**found)
