"""Texts that people type, such as the note of a report or the reason of a decision."""

import re

from .detect.base import Part
from .detect.secrets import Secrets

MAX_NOTE = 500  # characters
_MAX_PASSES = 8
_MARK = "[SECRET]"
_SECRETS = Secrets()
# Control characters except tab and new line, and the ones that change the reading direction.
_STRANGE = re.compile("[\x00-\x08\x0b-\x1f\x7f-\x9f\u202a-\u202e\u2066-\u2069]")


def clean_note(note: str | None, most: int = MAX_NOTE) -> str | None:
    """Return the note without passwords, keys and signs that nobody can see."""
    text = _STRANGE.sub("", (note or "").replace("\r\n", "\n")).strip()
    for _ in range(_MAX_PASSES):
        found = _SECRETS.look(Part("/note", "text", text)).found
        if not found:
            return text[:most] or None
        for one in sorted(found, key=lambda one: one.start or 0, reverse=True):
            start = one.start or 0
            text = text[:start] + _MARK + text[start + (one.length or 0) :]
    return _MARK  # it never settles, so nothing of it is kept
