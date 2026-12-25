"""Slack: check that a request comes from there, write messages and send them.

Every field used here is in docs/connectors.md, section "Chat services".
"""

import hashlib
import hmac
import json
import re
from typing import Any
from urllib.parse import urlsplit

import httpx

from .config import Chat, SlackSettings
from .message import MARK, Request, details, headline, is_whole, result
from .web import SendError, post

APPROVE, REJECT, OPEN = "pharos_approve", "pharos_reject", "pharos_open"
CONNECT, CODE_BLOCK, CODE = "pharos_connect", "pharos_code_block", "pharos_code"
_API = "https://slack.com/api/"
_ANSWERS = "hooks.slack.com"  # the only place where an answer to a press may go
_MAX_AGE = 5 * 60  # seconds
_MAX_TEXT = 3000
_NAME = re.compile(r"[a-z_]{1,64}")
# An update can never work after one of these.
_HOPELESS = {"message_not_found", "cant_update_message", "edit_window_closed"}


def is_signed(
    settings: SlackSettings, timestamp: str, signature: str, body: bytes, now: float
) -> bool:
    """Say whether Slack made this request for the app of this company, just now."""
    if not re.fullmatch(r"[0-9]{1,12}", timestamp) or abs(now - int(timestamp)) > _MAX_AGE:
        return False
    text = b"v0:" + timestamp.encode() + b":" + body
    made = hmac.new(settings.signing_secret.encode(), text, hashlib.sha256).hexdigest()
    return hmac.compare_digest(f"v0={made}".encode(), signature.encode("utf-8", "replace"))


def _plain(text: str) -> dict[str, Any]:
    """Return a text without markup. Slack wants these three signs replaced everywhere."""
    signs = {"&": "&amp;", "<": "&lt;", ">": "&gt;"}
    parts, size = [], 0
    for one in text:
        part = signs.get(one, one)
        size += len(part)
        if size > _MAX_TEXT - len(MARK):
            parts.append(MARK)
            break
        parts.append(part)
    return {"type": "plain_text", "text": "".join(parts), "emoji": False}


def _button(name: str, words: str, **more: str) -> dict[str, Any]:
    return {"type": "button", "action_id": name, "text": _plain(words), **more}


def write(request: Request, chat: Chat, with_details: bool, group: str | None) -> dict[str, Any]:
    """Return the message. Only with a group it has the buttons for deciding."""
    lines = [headline(request)]
    if with_details:
        lines += details(request)
    over = result(request)
    # With several groups, the ones that still have to decide keep their buttons.
    decided = request.status != "pending" or any(one[0] == group for one in request.decisions)
    texts = [_plain(line) for line in ([*lines, over] if over else lines)]
    buttons = [_button(OPEN, "Open the page", url=chat.page(request.approval_id))]
    # Nobody decides about a part.
    whole = is_whole(request) and not any(one["text"].endswith(MARK) for one in texts)
    if with_details and group and not decided and whole:
        value = request.approval_id
        buttons = [
            _button(APPROVE, "Approve", value=value, style="primary"),
            _button(REJECT, "Reject", value=value, style="danger"),
            *buttons,
        ]
    return {
        # For notifications. It holds nothing from outside.
        "text": "Pharos: somebody asks for an approval."
        if not decided
        else "Pharos: this request was decided.",
        "blocks": [
            *({"type": "section", "text": one} for one in texts),
            {"type": "actions", "elements": buttons},
        ],
    }


def connect_view(chat: Chat) -> dict[str, Any]:
    """Return the dialog that asks for the code."""
    words = (
        "Pharos does not know yet who you are. Open the dashboard, sign in and get a code. "
        f"It is on this page: {chat.connect_page}"
    )
    return {
        "type": "modal",
        "callback_id": CONNECT,
        "title": _plain("Connect with Pharos"),
        "submit": _plain("Connect"),
        "blocks": [
            {"type": "section", "text": _plain(words)},
            {
                "type": "input",
                "block_id": CODE_BLOCK,
                "label": _plain("Code"),
                "element": {"type": "plain_text_input", "action_id": CODE, "max_length": 40},
            },
        ],
    }


def connected_view(name: str) -> dict[str, Any]:
    """Return what the dialog says at the end. The name shows when a code was not the own one."""
    words = (
        f"This Slack account now decides as {name}. If that is not you, remove it in the "
        "dashboard. Nothing was decided yet. Press the button again."
    )
    return {
        "type": "modal",
        "title": _plain("Connect with Pharos"),
        "blocks": [{"type": "section", "text": _plain(words)}],
    }


class Slack:
    """Sends to Slack."""

    def __init__(self, client: httpx.AsyncClient) -> None:
        self._client = client

    async def _call(self, method: str, token: str, content: dict[str, Any]) -> dict[str, Any]:
        data = await post(self._client, _API + method, content, token)
        try:
            found = json.loads(data)
        except (ValueError, RecursionError):
            raise SendError("the answer is not JSON") from None
        if not isinstance(found, dict) or found.get("ok") is not True:
            error = found.get("error") if isinstance(found, dict) else None
            known = error if isinstance(error, str) and _NAME.fullmatch(error) else "no reason"
            raise SendError(f"Slack said {known}", hopeless=known in _HOPELESS)
        return found

    async def send(
        self, settings: SlackSettings, channel: str, message: dict[str, Any]
    ) -> tuple[str, str]:
        """Post a message, and return where it is."""
        content = {
            "channel": channel,
            **message,
            "mrkdwn": False,
            "parse": "none",
            "unfurl_links": False,
            "unfurl_media": False,
        }
        found = await self._call("chat.postMessage", settings.bot_token, content)
        place = found.get("channel"), found.get("ts")
        if not all(isinstance(one, str) and 0 < len(one) <= 64 for one in place):
            raise SendError("Slack did not say where the message is")
        return place

    async def update(
        self, settings: SlackSettings, channel: str, ts: str, message: dict[str, Any]
    ) -> None:
        """Change a message."""
        content = {"channel": channel, "ts": ts, **message, "parse": "none"}
        await self._call("chat.update", settings.bot_token, content)

    async def open(self, settings: SlackSettings, trigger_id: str, view: dict[str, Any]) -> None:
        """Open a dialog for the person who pressed."""
        content = {"trigger_id": trigger_id, "view": view}
        await self._call("views.open", settings.bot_token, content)

    async def tell(self, response_url: Any, words: str) -> None:
        """Say something that only the person who pressed can see."""
        content = {
            "response_type": "ephemeral",
            "replace_original": "false",
            "text": words,
            "blocks": [{"type": "section", "text": _plain(words)}],
        }
        await self._answer(response_url, content)

    async def replace(self, response_url: Any, message: dict[str, Any]) -> None:
        """Change the message with the button."""
        await self._answer(response_url, {"replace_original": "true", **message})

    async def _answer(self, response_url: Any, content: dict[str, Any]) -> None:
        try:
            parts = urlsplit(response_url if isinstance(response_url, str) else "")
            good = parts.scheme == "https" and parts.netloc == _ANSWERS
        except ValueError:
            good = False
        if not good:
            raise SendError("the address for the answer is not one of Slack")
        await post(self._client, response_url, content)
