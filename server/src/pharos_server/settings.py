"""Read the settings of the server from the environment."""

import os
from dataclasses import dataclass, field, fields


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

    def need(self, *names: str) -> "Settings":
        """Stop when one of these is empty."""
        missing = [_name(name) for name in names if not getattr(self, name)]
        if missing:
            raise SettingsError(f"not set: {', '.join(missing)}")
        return self


def read_settings() -> Settings:
    """Return the settings of this process."""
    found = {
        one.name: os.environ[_name(one.name)]
        for one in fields(Settings)
        if _name(one.name) in os.environ
    }
    return Settings(**found)
