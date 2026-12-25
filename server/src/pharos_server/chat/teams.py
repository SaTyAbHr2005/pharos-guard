"""Microsoft Teams: a card with a link, sent to a workflow. Nobody can decide there.

Every field used here is in docs/connectors.md, section "Chat services".
"""

import re
from typing import Any

import httpx

from .config import Chat
from .message import Request, details, headline
from .web import SendError, post

_FAILED = b"Microsoft Teams endpoint returned HTTP error"


def _line(text: str) -> dict[str, Any]:
    # A TextRun has no markup, but it still fills in dates between two brackets.
    text = re.sub(r"\{(?=\{)", "{ ", text)
    return {"type": "RichTextBlock", "inlines": [{"type": "TextRun", "text": text}]}


def write(request: Request, chat: Chat, with_details: bool) -> dict[str, Any]:
    """Return the message for a new request."""
    lines = [headline(request), *(details(request) if with_details else [])]
    card = {
        "$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
        "type": "AdaptiveCard",
        "version": "1.2",
        "body": [_line(line) for line in lines],
        "actions": [
            {
                "type": "Action.OpenUrl",
                "title": "Open the page",
                "url": chat.page(request.approval_id),
            }
        ],
    }
    kind = "application/vnd.microsoft.card.adaptive"
    return {
        "type": "message",
        "attachments": [{"contentType": kind, "contentUrl": None, "content": card}],
    }


async def send(client: httpx.AsyncClient, webhook: str, message: dict[str, Any]) -> None:
    """Give the message to the workflow. That it took it does not prove that it is shown."""
    if _FAILED in await post(client, webhook, message):
        raise SendError("Teams did not take the message")
