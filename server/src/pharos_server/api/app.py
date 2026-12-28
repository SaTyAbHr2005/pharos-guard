"""Put the API together: its parts, its errors and its health checks."""

import asyncio
import logging
from collections.abc import AsyncIterator, Callable
from contextlib import asynccontextmanager
from http import HTTPStatus
from pathlib import Path
from typing import Any

import asyncpg
import httpx
from fastapi import FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse
from starlette.exceptions import HTTPException

from ..bundles import BundleError, DecisionError, Engine, PoliciesRefusedError
from ..chat.config import read_chat
from ..chat.slack import Slack
from ..chat.web import web_client
from ..database import Database
from ..detect.service import DetectorService, orders_service
from ..envelopes import ServerKeys, read_keys
from ..evidence import open_evidence
from ..files import Files
from ..history import History, HistoryError
from ..queue import Queue, QueueError
from ..settings import Settings, read_settings
from ..signin import LoginServiceError, NotSignedIn, SignIn
from . import (
    approvals,
    chat,
    datamap,
    detect,
    devices,
    evidence,
    files,
    incidents,
    internal,
    overview,
    policies,
    privacy,
    reports,
    sessions,
    stops,
    vendors,
)

_log = logging.getLogger("pharos.api")
_CHECK_TIME = 3.0


class Services:
    """Everything outside of this process."""

    def __init__(self, settings: Settings, keys: ServerKeys) -> None:
        self.keys = keys
        names = settings.decision_clients.split(",")
        self.decision_clients = frozenset(one.strip() for one in names if one.strip())
        self.dashboard_url = settings.dashboard_url
        self.vendor_token = settings.vendor_token  # without it nobody can call /internal
        self.detectors = DetectorService()
        self.orders = orders_service(settings.orders_model) if settings.orders_model else None
        self.database = Database(settings.database_url)
        self.files = Files(self.database, settings.fingerprint_secret)
        self.evidence = open_evidence(settings, self.database)
        self.queue = Queue(settings.nats_url, settings.nats_user, settings.nats_password)
        self.history = History(
            settings.clickhouse_url, settings.clickhouse_user, settings.clickhouse_password
        )
        self.engine = Engine(settings.decision_url, settings.decision_token)
        self._web = httpx.AsyncClient(timeout=5, follow_redirects=False)
        self.sign_in = SignIn(self.database, self._web)
        # Without this file, nobody can connect an account or decide in Slack.
        self.chat = (
            read_chat(Path(settings.chat_file), settings.dashboard_url)
            if settings.chat_file
            else None
        )
        self._chat_web = web_client()
        self.slack = Slack(self._chat_web)

    async def close(self) -> None:
        """Close every connection."""
        await self.detectors.close()
        if self.orders:
            await self.orders.close()
        if self.evidence:
            await self.evidence.close()
        await self.queue.close()
        await self.history.close()
        await self.engine.close()
        await self._web.aclose()
        await self._chat_web.aclose()
        await self.database.close()


def create_app(settings: Settings | None = None) -> FastAPI:
    """Make the API."""
    settings = (settings or read_settings()).need(
        "database_url",
        "nats_password",
        "clickhouse_password",
        "keys_file",
        "fingerprint_secret",
        "dashboard_url",
        "decision_token",
    )
    services = Services(settings, read_keys(Path(settings.keys_file)))

    @asynccontextmanager
    async def life(_: FastAPI) -> AsyncIterator[None]:
        await services.database.open()
        try:
            services.detectors.start()
            if services.orders:
                services.orders.start()
            yield
        finally:
            await services.close()

    app = FastAPI(title="Pharos", lifespan=life, docs_url=None, redoc_url=None, openapi_url=None)
    app.state.services = services
    app.include_router(devices.router, prefix="/api/v1")
    app.include_router(detect.router, prefix="/api/v1")
    app.include_router(files.router, prefix="/api/v1")
    app.include_router(sessions.router, prefix="/api/v1")
    app.include_router(overview.router, prefix="/api/v1")
    app.include_router(datamap.router, prefix="/api/v1")
    app.include_router(reports.router, prefix="/api/v1")
    app.include_router(approvals.router, prefix="/api/v1")
    app.include_router(chat.router, prefix="/api/v1")
    app.include_router(incidents.router, prefix="/api/v1")
    app.include_router(stops.router, prefix="/api/v1")
    app.include_router(evidence.router, prefix="/api/v1")
    app.include_router(privacy.router, prefix="/api/v1")
    app.include_router(policies.router, prefix="/api/v1")
    app.include_router(vendors.router, prefix="/api/v1")
    app.include_router(internal.router)

    @app.get("/health/live")
    async def live() -> dict[str, str]:
        return {"status": "ok"}

    @app.get("/health/ready")
    async def ready() -> dict[str, str]:
        checks = (services.database.check(), services.queue.check(), services.history.check())
        try:
            async with asyncio.timeout(_CHECK_TIME):
                await asyncio.gather(*checks)
        except Exception as problem:  # noqa: BLE001 - every reason means the same here
            _log.warning("not ready: %s", type(problem).__name__)
            raise HTTPException(503) from None
        return {"status": "ok"}

    _add_errors(app)
    app.add_middleware(_Headers)
    return app


def _add_errors(app: FastAPI) -> None:
    def problem(status: int, title: str, **more: Any) -> JSONResponse:
        headers = {"WWW-Authenticate": "Bearer"} if status == HTTPStatus.UNAUTHORIZED else None
        return JSONResponse(
            {"title": title, "status": status, **more},
            status,
            headers,
            media_type="application/problem+json",
        )

    def on(error: type[Exception], answer: Callable[[Any], tuple[int, str]]) -> None:
        async def handle(_: Request, found: Exception) -> JSONResponse:
            status, title = answer(found)
            if status >= HTTPStatus.INTERNAL_SERVER_ERROR:
                _log.error("request failed: status %d, %s", status, type(found).__name__)
            return problem(status, title)

        app.add_exception_handler(error, handle)

    away = "A part of Pharos does not answer. Try again later."
    # The text of a validation error can hold the input.
    on(RequestValidationError, lambda _: (422, "The request does not have the right form."))
    on(NotSignedIn, lambda _: (401, "Sign in first."))
    on(LoginServiceError, lambda _: (503, "The login service of the company does not answer."))
    # A value from outside that PostgreSQL cannot take, such as a time in the year 0
    on(asyncpg.DataError, lambda _: (422, "The request does not have the right form."))
    for error in (QueueError, HistoryError, asyncpg.PostgresError, asyncpg.InterfaceError, OSError):
        on(error, lambda _: (503, away))  # TimeoutError is an OSError
    on(DecisionError, lambda _: (503, away))

    async def damaged(_: Request, found: BundleError) -> JSONResponse:
        _log.error("the signature of a bundle: %s", found)  # it has only IDs and numbers
        return problem(503, "The stored policies are damaged. An operator has to publish again.")

    async def refused(_: Request, found: PoliciesRefusedError) -> JSONResponse:
        # Only here an answer repeats a part of the input, for the person who wrote it.
        return problem(422, "These policies cannot be used.", problems=found.problems)

    app.add_exception_handler(BundleError, damaged)
    app.add_exception_handler(PoliciesRefusedError, refused)
    on(HTTPException, _title)
    on(Exception, lambda _: (500, "Something went wrong."))


def _title(error: HTTPException) -> tuple[int, str]:
    standard = HTTPStatus(error.status_code).phrase
    return error.status_code, error.detail if isinstance(error.detail, str) else standard


class _Headers:
    """Private answers must not stay in a cache, and are never a web page."""

    def __init__(self, app: Any) -> None:
        self._app = app

    async def __call__(self, scope: Any, receive: Any, send: Any) -> None:
        async def with_headers(message: Any) -> None:
            if message["type"] == "http.response.start":
                message["headers"] = [
                    *message["headers"],
                    (b"cache-control", b"no-store"),
                    (b"x-content-type-options", b"nosniff"),
                    (b"content-security-policy", b"default-src 'none'"),
                ]
            await send(message)

        await self._app(scope, receive, with_headers)
