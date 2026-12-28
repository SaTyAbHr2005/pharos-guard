"""Start and stop the server of Pharos on this machine, for development.

py -3.11 scripts/dev.py up      starts the services in Docker, and sets them up
py -3.11 scripts/dev.py serve   runs the API, the workers and pharos-decision until Ctrl+C
py -3.11 scripts/dev.py publish signs the built-in policies for both companies, while serve runs
py -3.11 scripts/dev.py dashboard  builds the dashboard and runs it until Ctrl+C, while serve runs
py -3.11 scripts/dev.py images  builds images of all programs and runs them in Docker
py -3.11 scripts/dev.py down    stops the services and keeps their data
py -3.11 scripts/dev.py reset   stops them and deletes their data

With PHAROS_CHAT_FILE set to a file like deploy/chat.example.json, serve and images also
send messages to Slack and Microsoft Teams. See docs/chat.md. With PHAROS_ALERTS_FILE they
send alerts by email and web request. See docs/alerts.md. With PHAROS_HISTORY_FILE set to a
file like deploy/history.example.json they read the records of a vendor.

pharos-decision also answers vendor clouds, on port 47607 and only from this machine. The
secret of the pretend company acme for it is in deploy/local/vendors.json.

The passwords are random and made at the first start. They are in
deploy/local/dev.json, which is not committed. It uses the standard library only.
"""

import base64
import json
import os
import secrets
import shutil
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
LOCAL = ROOT / "deploy/local"
VALUES = LOCAL / "dev.json"
KEYS = LOCAL / "server-keys.json"
VENDORS = LOCAL / "vendors.json"
TIME_LIMIT = 600  # seconds. The first start downloads the images
API_PORT = 47615
DASHBOARD_PORT = 47618
VENDOR_PORT = 47607
# The pretend cloud of testbed/ says this about itself.
ORGANIZATION = "11111111-1111-1111-1111-111111111111"
PORTS = {
    "PHAROS_POSTGRES_PORT": 47610,
    "PHAROS_NATS_PORT": 47611,
    "PHAROS_CLICKHOUSE_PORT": 47612,
    "PHAROS_KEYCLOAK_PORT": 47613,
    "PHAROS_STORE_PORT": 47614,
}
PASSWORDS = (
    "PHAROS_POSTGRES_OWNER_PASSWORD",
    "PHAROS_POSTGRES_APP_PASSWORD",
    "PHAROS_POSTGRES_CLEANER_PASSWORD",
    "PHAROS_POSTGRES_VENDOR_PASSWORD",
    "PHAROS_NATS_API_PASSWORD",
    "PHAROS_NATS_WORKER_PASSWORD",
    "PHAROS_CLICKHOUSE_OWNER_PASSWORD",
    "PHAROS_CLICKHOUSE_READER_PASSWORD",
    "PHAROS_CLICKHOUSE_WRITER_PASSWORD",
    "PHAROS_CLICKHOUSE_CLEANER_PASSWORD",
    "PHAROS_KEYCLOAK_ADMIN_PASSWORD",
    "PHAROS_DEV_PEOPLE_PASSWORD",
    "PHAROS_DECISION_TOKEN",
    "PHAROS_DASHBOARD_KEY",
    "PHAROS_DASHBOARD_CLIENT_SECRET",
    "PHAROS_FINGERPRINT_SECRET",
    "PHAROS_STORE_KEY",
    "PHAROS_STORE_SECRET",
    "PHAROS_STORE_ADMIN_SECRET",
    "PHAROS_EVIDENCE_SECRET",
    "PHAROS_VENDOR_TOKEN",
    "PHAROS_VENDOR_FINGERPRINT_KEY",
)


def values() -> dict[str, str]:
    """Return the passwords and ports, and make them the first time."""
    known = json.loads(VALUES.read_text(encoding="utf-8")) if VALUES.exists() else {}
    # NATS would read a password of digits as a number, so it starts with a letter.
    made = {name: "p" + secrets.token_hex(20) for name in PASSWORDS}
    made["PHAROS_DASHBOARD_KEY"] = secrets.token_hex(32)
    made["PHAROS_VENDOR_FINGERPRINT_KEY"] = base64.b64encode(secrets.token_bytes(32)).decode()
    made |= {name: os.environ.get(name, str(port)) for name, port in PORTS.items()}
    if made.keys() <= known.keys():
        return known
    made |= known  # an older file has no value for something new
    write_private(VALUES, made)
    return made


def write_private(path: Path, content: dict) -> None:
    """Write a new file that only this person can read."""
    LOCAL.mkdir(parents=True, exist_ok=True)
    path.unlink(missing_ok=True)
    with os.fdopen(os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "w") as file:
        json.dump(content, file, indent=2)


def environment(part: str) -> dict[str, str]:
    """Return the settings of one part: owner, api, worker, cleaner, chat, alerts, history,
    decision or dashboard."""
    made = values()
    if part == "dashboard":
        return {
            "PHAROS_DASHBOARD_KEY": made["PHAROS_DASHBOARD_KEY"],
            "PHAROS_DASHBOARD_CLIENT_SECRET": made["PHAROS_DASHBOARD_CLIENT_SECRET"],
            "PHAROS_DASHBOARD_URL": f"http://127.0.0.1:{DASHBOARD_PORT}",
            "PHAROS_API_URL": f"http://127.0.0.1:{API_PORT}",
            "NEXT_TELEMETRY_DISABLED": "1",
        }
    users = {
        "owner": ("pharos_owner", "POSTGRES_OWNER", "pharos_worker", "NATS_WORKER", "OWNER"),
        "api": ("pharos_app", "POSTGRES_APP", "pharos_api", "NATS_API", "READER"),
        "worker": ("pharos_app", "POSTGRES_APP", "pharos_worker", "NATS_WORKER", "WRITER"),
        "history": ("pharos_app", "POSTGRES_APP", "pharos_api", "NATS_API", "READER"),
    }
    common = {
        "PYTHONPATH": str(ROOT / "server/src"),
        "PHAROS_DECISION_TOKEN": made["PHAROS_DECISION_TOKEN"],
    }
    place = f"127.0.0.1:{made['PHAROS_POSTGRES_PORT']}/pharos"
    if part == "decision":
        if not (KEYS.exists() and VENDORS.exists()):  # before the first "up"
            return common
        secret = made["PHAROS_POSTGRES_VENDOR_PASSWORD"]
        return common | {
            "PHAROS_VENDOR_ADDRESS": f"127.0.0.1:{VENDOR_PORT}",
            "PHAROS_VENDORS_FILE": str(VENDORS),
            "PHAROS_VENDOR_DATABASE_URL": f"postgresql://pharos_vendor:{secret}@{place}",
            "PHAROS_API_URL": f"http://127.0.0.1:{API_PORT}",
            "PHAROS_VENDOR_TOKEN": made["PHAROS_VENDOR_TOKEN"],
            "PHAROS_VENDOR_FINGERPRINT_KEY": made["PHAROS_VENDOR_FINGERPRINT_KEY"],
            "PHAROS_SIGNING_KEYS": admin("signing-keys"),
        }
    if part in ("chat", "alerts"):  # it needs no queue and no history
        address = f"postgresql://pharos_app:{made['PHAROS_POSTGRES_APP_PASSWORD']}@{place}"
        page = f"http://127.0.0.1:{DASHBOARD_PORT}"
        return common | {"PHAROS_DATABASE_URL": address, "PHAROS_DASHBOARD_URL": page}
    if part == "cleaner":  # it needs no queue and no object store
        secret = made["PHAROS_POSTGRES_CLEANER_PASSWORD"]
        return common | {
            "PHAROS_DATABASE_URL": f"postgresql://pharos_cleaner:{secret}@{place}",
            "PHAROS_CLICKHOUSE_URL": f"http://127.0.0.1:{made['PHAROS_CLICKHOUSE_PORT']}",
            "PHAROS_CLICKHOUSE_USER": "pharos_cleaner",
            "PHAROS_CLICKHOUSE_PASSWORD": made["PHAROS_CLICKHOUSE_CLEANER_PASSWORD"],
        }
    user, database, queue_user, queue, history = users[part]
    address = f"postgresql://{user}:{made[f'PHAROS_{database}_PASSWORD']}@{place}"
    found = common | {
        "PHAROS_NATS_URL": f"nats://127.0.0.1:{made['PHAROS_NATS_PORT']}",
        "PHAROS_NATS_USER": queue_user,
        "PHAROS_NATS_PASSWORD": made[f"PHAROS_{queue}_PASSWORD"],
        "PHAROS_CLICKHOUSE_URL": f"http://127.0.0.1:{made['PHAROS_CLICKHOUSE_PORT']}",
        "PHAROS_CLICKHOUSE_USER": f"pharos_{history.lower()}",
        "PHAROS_CLICKHOUSE_PASSWORD": made[f"PHAROS_CLICKHOUSE_{history}_PASSWORD"],
        "PHAROS_KEYS_FILE": str(KEYS),
        "PHAROS_STORE_URL": f"http://127.0.0.1:{made['PHAROS_STORE_PORT']}",
        "PHAROS_STORE_KEY": made["PHAROS_STORE_KEY"],
        "PHAROS_STORE_SECRET": made["PHAROS_STORE_SECRET"],
    }
    if part == "owner":
        roles = {
            name: made[name]
            for name in (f"PHAROS_POSTGRES_{one}_PASSWORD" for one in ("APP", "CLEANER", "VENDOR"))
        }
        return found | {"PHAROS_DATABASE_OWNER_URL": address} | roles
    if part == "api":
        # The live tests sign in without a browser. No real server may have this.
        found["PHAROS_DECISION_CLIENTS"] = "pharos-dashboard,pharos-test"
        found["PHAROS_DASHBOARD_URL"] = f"http://127.0.0.1:{DASHBOARD_PORT}"
        found["PHAROS_FINGERPRINT_SECRET"] = made["PHAROS_FINGERPRINT_SECRET"]
        found["PHAROS_EVIDENCE_SECRET"] = made["PHAROS_EVIDENCE_SECRET"]
        found["PHAROS_VENDOR_TOKEN"] = made["PHAROS_VENDOR_TOKEN"]
        if (model := ROOT / "server/models/orders").joinpath("model.onnx").exists():
            found["PHAROS_ORDERS_MODEL"] = str(model)  # see scripts/get_model.py
    return found | {"PHAROS_DATABASE_URL": address}


def admin(*words: str, module: str = "admin") -> str:
    """Run a command of pharos_server.admin, or of another module, and return its answer."""
    done = subprocess.run(  # noqa: S603 - fixed commands, no shell
        [sys.executable, "-m", f"pharos_server.{module}", *words],
        env={**os.environ, **environment("owner")},
        stdout=subprocess.PIPE,
        text=True,
        timeout=120,
        check=True,
    )
    return done.stdout.strip()


def set_up() -> None:
    """Make the tables, the queue, the bucket and two pretend companies."""
    print(admin("setup"))
    print(admin(module="objects"))
    known = companies()
    for name, company in known.items():
        print(name, company)
    vendors(known["acme"])


def vendors(company: str) -> None:
    """Make the file with the secret of the pretend cloud, the first time."""
    if VENDORS.exists() and company in json.loads(VENDORS.read_text(encoding="utf-8")):
        return  # after "reset" the company has another ID
    secret = "whsec_" + base64.b64encode(secrets.token_bytes(32)).decode()
    connection = {"organization": ORGANIZATION, "signing_secrets": [secret], "header": None}
    write_private(VENDORS, {company: {"claude_enterprise": connection}})


def companies() -> dict[str, str]:
    """Return the IDs of the two pretend companies, and make them the first time."""
    port = values()["PHAROS_KEYCLOAK_PORT"]
    issuer = f"http://127.0.0.1:{port}/realms/"
    return {name: admin("add-company", name, issuer + name) for name in ("acme", "globex")}


def publish() -> int:
    """Publish the built-in policies with the example settings."""
    policies, rules = ROOT / "policies/builtin", ROOT / "deploy/settings.example.json"
    for name, company in companies().items():
        print(name, "has policies number", admin("publish", company, str(policies), str(rules)))
    return 0


def serve() -> int:
    """Run the programs of the server until one ends or somebody presses Ctrl+C."""
    LOCAL.mkdir(parents=True, exist_ok=True)
    engine = LOCAL / ("pharos-decision.exe" if sys.platform == "win32" else "pharos-decision")
    go = shutil.which("go")
    if go is None:
        print("Go is not installed or not on PATH")
        return 1
    subprocess.run(  # noqa: S603
        [go, "build", "-o", str(engine), "./cmd/pharos-decision"], cwd=ROOT / "guard", check=True
    )
    app = "pharos_server.api.app:create_app"
    web = ["--factory", "--host", "127.0.0.1", "--port", str(API_PORT), "--no-access-log"]
    commands = {
        "decision": [str(engine)],
        "worker": [sys.executable, "-m", "pharos_server.workers.store"],
        "cleaner": [sys.executable, "-m", "pharos_server.workers.cleaner"],
        "api": [sys.executable, "-m", "uvicorn", app, *web],
    }
    if os.environ.get("PHAROS_CHAT_FILE"):
        commands["chat"] = [sys.executable, "-m", "pharos_server.workers.chat"]
    if os.environ.get("PHAROS_ALERTS_FILE"):
        commands["alerts"] = [sys.executable, "-m", "pharos_server.workers.alerts"]
    if os.environ.get("PHAROS_HISTORY_FILE"):
        commands["history"] = [sys.executable, "-m", "pharos_server.workers.vendor_history"]
    running = [
        subprocess.Popen(command, env={**os.environ, **environment(part)})  # noqa: S603
        for part, command in commands.items()
    ]
    print(f"The API is on http://127.0.0.1:{API_PORT}. Press Ctrl+C to stop.")
    try:
        while all(one.poll() is None for one in running):
            time.sleep(0.5)
    except KeyboardInterrupt:
        return 0
    finally:
        for one in running:
            one.terminate()
    print("One part ended by itself, so all were stopped.")
    return 1


def dashboard() -> int:
    """Build the dashboard, and run it until somebody presses Ctrl+C."""
    npm = shutil.which("npm")
    if npm is None:
        print("Node.js is not installed or not on PATH")
        return 1
    folder, env = ROOT / "dashboard", {**os.environ, **environment("dashboard")}
    if not (folder / "node_modules").exists():
        subprocess.run([npm, "ci", "--ignore-scripts"], cwd=folder, check=True)  # noqa: S603
    subprocess.run([npm, "run", "build"], cwd=folder, env=env, check=True)  # noqa: S603
    print(f"The dashboard is on http://127.0.0.1:{DASHBOARD_PORT}. Press Ctrl+C to stop.")
    try:
        return subprocess.run([npm, "start"], cwd=folder, env=env, check=False).returncode  # noqa: S603
    except KeyboardInterrupt:
        return 0


def compose(*words: str) -> int:
    """Run Docker Compose with these values."""
    docker = shutil.which("docker")
    if docker is None:
        print("Docker is not installed or not on PATH")
        return 1
    command = [docker, "compose", "-f", str(ROOT / "deploy/compose.yaml"), *words]
    user = {} if sys.platform == "win32" else {"PHAROS_USER": str(os.getuid())}
    for name in ("PHAROS_CHAT_FILE", "PHAROS_ALERTS_FILE", "PHAROS_HISTORY_FILE"):
        if file := os.environ.get(name):  # Compose would look for it in deploy/
            user[name] = str(Path(file).resolve())
    if KEYS.exists():
        user["PHAROS_SIGNING_KEYS"] = admin("signing-keys")
    done = subprocess.run(  # noqa: S603 - fixed commands, no shell
        command, env={**os.environ, **values(), **user}, timeout=TIME_LIMIT, check=False
    )
    return done.returncode


def main() -> int:
    """Run one command."""
    extra = ("--profile", "chat") if os.environ.get("PHAROS_CHAT_FILE") else ()
    extra += ("--profile", "alerts") if os.environ.get("PHAROS_ALERTS_FILE") else ()
    extra += ("--profile", "history") if os.environ.get("PHAROS_HISTORY_FILE") else ()
    every = ("--profile", "images", "--profile", "chat", "--profile", "alerts")
    every += ("--profile", "history")
    commands = {
        "up": ("up", "--detach", "--wait"),
        "images": ("--profile", "images", *extra, "up", "--build", "--detach", "--wait"),
        "down": (*every, "down"),
        "reset": (*every, "down", "--volumes"),
    }
    programs = {"serve": serve, "publish": publish, "dashboard": dashboard}
    if len(sys.argv) == 2 and sys.argv[1] in programs:  # noqa: PLR2004
        return programs[sys.argv[1]]()
    if len(sys.argv) != 2 or sys.argv[1] not in commands:
        print(__doc__)
        return 2
    code = compose(*commands[sys.argv[1]])
    if code == 0 and sys.argv[1] == "up":
        set_up()
    if code == 0 and sys.argv[1] == "images":
        print("The API is on http://127.0.0.1:47617, the dashboard on http://127.0.0.1:47620")
    return code


if __name__ == "__main__":
    sys.exit(main())
