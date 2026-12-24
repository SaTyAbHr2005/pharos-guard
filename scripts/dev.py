"""Start and stop the services that Pharos needs on this machine.

py -3.11 scripts/dev.py up      starts them, keeps the data of last time
py -3.11 scripts/dev.py down    stops them
py -3.11 scripts/dev.py reset   stops them and deletes their data

The passwords are random and made at the first start. They are in
deploy/local/dev.json, which is not committed. It uses the standard library only.
"""

import json
import os
import secrets
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
LOCAL = ROOT / "deploy/local"
VALUES = LOCAL / "dev.json"
TIME_LIMIT = 600  # seconds. The first start downloads the images
PORTS = {
    "PHAROS_POSTGRES_PORT": 47610,
    "PHAROS_NATS_PORT": 47611,
    "PHAROS_CLICKHOUSE_PORT": 47612,
    "PHAROS_KEYCLOAK_PORT": 47613,
}
PASSWORDS = (
    "PHAROS_POSTGRES_OWNER_PASSWORD",
    "PHAROS_POSTGRES_APP_PASSWORD",
    "PHAROS_NATS_API_PASSWORD",
    "PHAROS_NATS_WORKER_PASSWORD",
    "PHAROS_CLICKHOUSE_OWNER_PASSWORD",
    "PHAROS_CLICKHOUSE_READER_PASSWORD",
    "PHAROS_CLICKHOUSE_WRITER_PASSWORD",
    "PHAROS_KEYCLOAK_ADMIN_PASSWORD",
    "PHAROS_DEV_PEOPLE_PASSWORD",
    "PHAROS_DECISION_TOKEN",
)


def values() -> dict[str, str]:
    """Return the passwords and ports, and make them the first time."""
    if VALUES.exists():
        return json.loads(VALUES.read_text(encoding="utf-8"))
    LOCAL.mkdir(parents=True, exist_ok=True)
    # NATS would read a password of digits as a number, so it starts with a letter.
    made = {name: "p" + secrets.token_hex(20) for name in PASSWORDS}
    made |= {name: os.environ.get(name, str(port)) for name, port in PORTS.items()}
    with os.fdopen(os.open(VALUES, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "w") as file:
        json.dump(made, file, indent=2)
    return made


def compose(*words: str) -> int:
    """Run Docker Compose with these values."""
    docker = shutil.which("docker")
    if docker is None:
        print("Docker is not installed or not on PATH")
        return 1
    command = [docker, "compose", "-f", str(ROOT / "deploy/compose.yaml"), *words]
    done = subprocess.run(  # noqa: S603 - fixed commands, no shell
        command, env={**os.environ, **values()}, timeout=TIME_LIMIT, check=False
    )
    return done.returncode


def main() -> int:
    """Run one command."""
    commands = {
        "up": ("up", "--detach", "--wait"),
        "down": ("down",),
        "reset": ("down", "--volumes"),
    }
    if len(sys.argv) != 2 or sys.argv[1] not in commands:
        print(__doc__)
        return 2
    return compose(*commands[sys.argv[1]])


if __name__ == "__main__":
    sys.exit(main())
