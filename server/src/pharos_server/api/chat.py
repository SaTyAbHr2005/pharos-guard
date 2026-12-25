"""Connect the own Slack account, and take presses on buttons in Slack.

A connected account can decide. So connecting one needs the same sign-in at the dashboard as
deciding there.
"""

import asyncio
import json
import logging
import time
from typing import Any
from urllib.parse import parse_qs

import asyncpg
from fastapi import APIRouter, BackgroundTasks, Request, Response
from starlette.exceptions import HTTPException

from .. import approvals
from ..chat import accounts, slack
from ..chat.accounts import SignInAgainError
from ..chat.config import SlackSettings
from ..chat.message import from_answer
from ..chat.web import SendError
from ..ids import is_valid_id
from ..signin import NotSignedIn
from .callers import AtDashboard, Services, SignedIn, read_body, write_time

router = APIRouter()
_log = logging.getLogger("pharos.chat")

_MAX_BODY = 256 << 10  # bytes. It holds the whole message with the button
_ANSWER_TIME = 2.5  # seconds. Slack waits 3
_DECISIONS = {slack.APPROVE: "approved", slack.REJECT: "rejected"}
_WRONG = {
    "wrong": "This code is wrong or too old. Get a new one from the dashboard.",
    "too_many": "Too many wrong codes. Try again in an hour.",
    "taken": "This Slack account is connected already. Close this and press the button again.",
}
_AWAY = "Pharos does not answer right now. Try again later."


def _slack_of(outside: Any, tenant_id: str) -> SlackSettings | None:
    """Return the Slack app of a company where people can decide in Slack."""
    found = outside.chat.slack(tenant_id) if outside.chat else None
    return found if found and found.details else None


@router.get("/chat-account")
async def show_account(person: SignedIn, outside: Services) -> dict[str, Any]:
    """Say which Slack account belongs to the caller."""
    async with outside.database.company(person.tenant_id) as connection:
        row = await accounts.account(connection, person)
    return {
        "available": _slack_of(outside, person.tenant_id) is not None,
        "slack": row and {"name": row["name"], "connected_at": write_time(row["connected_at"])},
    }


@router.post("/chat-account/code")
async def make_code(person: AtDashboard, outside: Services) -> dict[str, Any]:
    """Make a code that connects a Slack account with the caller."""
    if _slack_of(outside, person.tenant_id) is None:
        raise HTTPException(409, "Your company does not decide in Slack.")
    async with outside.database.company(person.tenant_id) as connection:
        code, ends = await accounts.new_code(connection, person)
    return {"code": code, "expires_at": write_time(ends)}


@router.delete("/chat-account", status_code=204)
async def remove_account(person: AtDashboard, outside: Services) -> None:
    """Forget the Slack account of the caller."""
    async with outside.database.company(person.tenant_id) as connection:
        await accounts.remove(connection, person)


@router.post("/slack/actions")
async def slack_action(request: Request, outside: Services, later: BackgroundTasks) -> Response:
    """Take a press on a button, or a code. Only Slack can call this."""
    if outside.chat is None:  # there is no secret that could have signed it
        raise NotSignedIn
    body = await read_body(request, _MAX_BODY)
    signed = _signed_for(outside, request, body)
    payload = _payload(body)
    # A company can only speak for the team whose secret signed this request.
    tenant_id = signed.get(_text(payload, "team", "id"))
    user_id = _text(payload, "user", "id")
    if tenant_id is None or not user_id:
        raise NotSignedIn
    settings = outside.chat.slack(tenant_id)
    # In a shared channel, somebody from another company can press as well.
    stranger = _text(payload, "user", "team_id") not in ("", settings.team_id)
    kind = payload.get("type")
    if kind == "view_submission" and _text(payload, "view", "callback_id") == slack.CONNECT:
        if stranger:
            raise NotSignedIn
        return await _connect(outside, tenant_id, settings, payload)
    pressed = _pressed(payload) if kind == "block_actions" else None
    if pressed:
        # Slack gets its answer first, because a decision can take longer than it waits.
        press = _press(outside, tenant_id, settings, payload, *pressed, stranger)
        later.add_task(_carefully, press)
    return Response(status_code=200)


def _signed_for(outside: Any, request: Request, body: bytes) -> dict[str, str]:
    """Return the teams whose secret signed this body, each with its company."""
    times = request.headers.getlist("x-slack-request-timestamp")
    signatures = request.headers.getlist("x-slack-signature")
    if len(times) != 1 or len(signatures) != 1:
        raise NotSignedIn
    found, now = {}, time.time()
    for tenant_id, company in outside.chat.companies.items():
        settings = company.slack
        if settings and slack.is_signed(settings, times[0], signatures[0], body, now):
            found[settings.team_id] = tenant_id
    if not found:
        raise NotSignedIn
    return found


def _payload(body: bytes) -> dict[str, Any]:
    try:
        values = parse_qs(body.decode("ascii"), strict_parsing=True, errors="strict")["payload"]
        payload = json.loads(values[0]) if len(values) == 1 else None
    except (ValueError, KeyError, RecursionError):
        payload = None
    if not isinstance(payload, dict):
        raise HTTPException(400)
    return payload


def _text(value: Any, *names: str) -> str:
    """Return a short text from deep inside, or an empty one."""
    for name in names:
        value = value.get(name) if isinstance(value, dict) else None
    good = isinstance(value, str) and len(value) <= 256 and value.isprintable()
    return value if good else ""


def _pressed(payload: dict[str, Any]) -> tuple[str, str] | None:
    """Return the request and the decision of a press. A press on the link is none."""
    actions = payload.get("actions")
    if not isinstance(actions, list) or len(actions) != 1:
        return None
    decision = _DECISIONS.get(_text(actions[0], "action_id"))
    approval_id = _text(actions[0], "value")
    if not decision or not approval_id.startswith("apr_") or not is_valid_id(approval_id):
        return None
    return approval_id, decision


async def _connect(
    outside: Any, tenant_id: str, settings: SlackSettings, payload: dict[str, Any]
) -> Response:
    code = _text(payload, "view", "state", "values", slack.CODE_BLOCK, slack.CODE, "value")
    user = (settings.team_id, _text(payload, "user", "id"), _text(payload, "user", "username"))
    try:
        async with (
            asyncio.timeout(_ANSWER_TIME),
            outside.database.company(tenant_id) as connection,
        ):
            result = await accounts.connect(connection, tenant_id, *user, code)
            person = await accounts.name_of(connection, tenant_id, *user[:2])
    except (asyncpg.PostgresError, asyncpg.InterfaceError, OSError) as problem:
        _log.error("no account was connected: %s", type(problem).__name__)
        result = "away"
    if result == "connected":
        answer = {"response_action": "update", "view": slack.connected_view(person)}
    else:
        words = _WRONG.get(result, _AWAY)
        answer = {"response_action": "errors", "errors": {slack.CODE_BLOCK: words}}
    return Response(json.dumps(answer), media_type="application/json")


async def _press(
    outside: Any,
    tenant_id: str,
    settings: SlackSettings,
    payload: dict[str, Any],
    approval_id: str,
    decision: str,
    stranger: bool,
) -> None:
    """Decide, and say what happened."""
    answer_at, page = payload.get("response_url"), outside.chat.page(approval_id)
    slack_user_id = _text(payload, "user", "id")

    async def tell(words: str) -> None:
        await outside.slack.tell(answer_at, words)

    if stranger:
        return await tell("Only people of the company can decide here.")
    if not settings.details:  # this message is from before somebody switched them off
        return await tell(f"Nobody can decide in Slack any more. Open the page: {page}")
    try:
        async with outside.database.company(tenant_id) as connection:
            person = await accounts.person_of(
                connection, tenant_id, settings.team_id, slack_user_id
            )
            if person:
                found = await approvals.decide(
                    connection, approval_id, person, decision, None, "slack"
                )
    except SignInAgainError:
        return await tell(
            f"Your last sign-in is more than 7 days ago. Sign in at the dashboard first: {page}"
        )
    except approvals.ApprovalNotThereError:
        return await tell("You cannot decide about this request, or it is not there any more.")
    except approvals.ApprovalClosedError:
        return await tell("There is nothing left to decide for you. Nothing was changed.")
    except Exception as problem:  # noqa: BLE001 - whatever it was, the person has to hear it
        _log.error("a press in Slack failed: %s", type(problem).__name__)
        return await tell(f"{_AWAY} Look at the page before you do: {page}")
    if person is None:
        trigger_id = _text(payload, "trigger_id")
        try:
            return await outside.slack.open(settings, trigger_id, slack.connect_view(outside.chat))
        except SendError:  # it only works for 3 seconds
            await tell("Pharos could not ask for your code. Press the button again.")
            raise
    # Several groups can share a channel. The buttons stay for one that still has to decide.
    done = {one["approver"] for one in found["decisions"]}
    group = next((one for one in found["approvers"] if one not in done), None)
    message = slack.write(from_answer(found), outside.chat, settings.details, group)
    await outside.slack.replace(answer_at, message)


async def _carefully(press: Any) -> None:
    """Nobody waits for this any more, so a problem can only go to the log."""
    try:
        await press
    except SendError as problem:
        _log.warning("no answer to a press in Slack: %s", problem)
    except Exception as problem:  # noqa: BLE001 - its text could hold something private
        _log.error("no answer to a press in Slack: %s", type(problem).__name__)
