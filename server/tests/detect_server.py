"""POST /detect as a real program with the real detectors, for one device and without a
database. guard/internal/detect/real_test.go starts it to see that both sides agree.

Arguments: the company, the device and its public key as base64. It prints its port.
"""

import base64
import contextlib
import socket
import sys
import threading
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).parents[1] / "src"))

import uvicorn  # noqa: E402
from fastapi import FastAPI  # noqa: E402

from pharos_server.api import detect  # noqa: E402
from pharos_server.api.app import _add_errors  # noqa: E402
from pharos_server.detect.service import DetectorService, orders_service  # noqa: E402
from pharos_server.ids import new_id  # noqa: E402
from pharos_server.signin import SignIn  # noqa: E402

COMPANY, DEVICE, KEY = sys.argv[1:]


class Database:
    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        yield self

    async def fetchrow(self, _, tenant_id, device_id):
        if (tenant_id, device_id) != (COMPANY, DEVICE):
            return None
        return {"user_id": new_id("usr"), "public_key": base64.b64decode(KEY), "groups": []}


class Files:
    """No files are registered here, because they live in the database."""

    async def compare(self, tenant_id, parts):
        return [], True


@contextlib.asynccontextmanager
async def life(app):
    detectors = DetectorService()
    orders = orders_service(str(Path(__file__).parents[1] / "models/orders"))
    app.state.services = SimpleNamespace(
        sign_in=SignIn(Database(), None), detectors=detectors, orders=orders, files=Files()
    )
    detectors.start()
    orders.start()
    yield
    await detectors.close()
    await orders.close()


def end_with_the_test(server):
    """Stop when the test is gone. On Windows it only ends the launcher of Python."""
    sys.stdin.read()
    server.should_exit = True


app = FastAPI(lifespan=life)
app.include_router(detect.router, prefix="/api/v1")
_add_errors(app)

if __name__ == "__main__":
    listening = socket.create_server(("127.0.0.1", 0))
    print(listening.getsockname()[1], flush=True)
    program = uvicorn.Server(uvicorn.Config(app, log_level="error"))
    threading.Thread(target=end_with_the_test, args=(program,), daemon=True).start()
    program.run([listening])
