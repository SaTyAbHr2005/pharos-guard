"""Replace secrets and personal data in a text with clear placeholders.

The same value always gets the same placeholder within one text, so that the text still
makes sense: "[PERSON 1] wrote to [PERSON 2]". The steps are repeated until the detectors
find nothing more.

A value that was found in one place is also replaced everywhere else in the text: with other
upper and lower case, in the encoded forms below, and in longer parts of it. A detector
could have missed those, because the word next to it was not there.
"""

import base64
import html
import re
from bisect import bisect_left
from dataclasses import dataclass, field
from urllib.parse import quote

from .base import Found, Part
from .personal import TYPES, PersonalData
from .secrets import Secrets

MAX_PASSES = 8
MAX_TEXT = 1 << 20
PART = 8  # so many signs of a value in a row must not stay
LETTERS = 12  # the same for a part that is only letters

HIDDEN = "[REMOVED]"
_PLACEHOLDERS = {one.note: one.placeholder for one in TYPES.values()}
_MARK = re.compile(r"\[(?:SECRET|" + "|".join(_PLACEHOLDERS.values()) + r") \d+\]")
_SECRETS, _PERSONAL = Secrets(), PersonalData()


@dataclass(frozen=True)
class Cleaned:
    """A text without the values.

    counts says how many different values of each kind were replaced. complete is False when
    a detector could not read everything, so something can be left.
    """

    text: str
    counts: dict[str, int] = field(default_factory=dict)
    complete: bool = True


def _forms(value: str) -> set[str]:
    """Return the other spellings of a value: for web addresses, HTML, JSON and Base64."""
    raw = value.encode("utf-8", "surrogatepass")
    forms = {
        value,
        quote(raw, safe=""),
        quote(raw),
        html.escape(value),
        value.encode("ascii", "backslashreplace").decode(),
        raw.hex(),
    }
    if "@" in value:
        forms |= {value.replace("@", one) for one in ("%40", "\\u0040", "&#64;", "&#x40;")}
    if value.replace(" ", "").replace("-", "").isalnum():
        forms.add(re.sub("[ -]", "", value))  # 1234 5678 and 12345678
    # Base64 looks different at each of three places. The signs at the ends depend on the
    # text around the value.
    for shift in range(3):
        coded = base64.b64encode(b"\0" * shift + raw).decode().rstrip("=")
        coded = coded[(0, 2, 3)[shift] : -1 if (len(raw) + shift) % 3 else None]
        forms |= {coded, coded.translate(str.maketrans("+/", "-_"))}
    return forms


class _Values:
    """The values that were found, and their placeholders."""

    def __init__(self) -> None:
        self.names: dict[str, str] = {}
        self.counts: dict[str, int] = {}
        # All in lower case. words are replaced only as whole words.
        self.words: dict[str, str] = {}
        self.anywhere: dict[str, str] = {}
        self.parts: dict[str, str] = {}

    def name(self, value: str, kind: str) -> str:
        """Return the placeholder of a value. A new value gets the next number."""
        key = re.sub(r"[\s\u00a0().-]", "", value).lower() or value
        if key in self.names:
            return self.names[key]
        self.counts[kind] = self.counts.get(kind, 0) + 1
        mark = self.names[key] = f"[{kind} {self.counts[kind]}]"
        low = value.lower()
        for form in _forms(value):
            form = form.lower()
            if len(form) >= PART and (form != low or not form.isalpha()):
                self.anywhere.setdefault(form, mark)
            elif len(form) >= 4:  # shorter ones, such as the password "a", are in every text
                self.words.setdefault(form, mark)
        if kind == "PERSON":
            for word in low.split():
                if len(word) >= 3:
                    self.words.setdefault(word, mark)
                    self.names.setdefault(word, mark)
        else:
            for i in range(len(low) - PART + 1):
                part = low[i : i + PART]
                if len(set(part)) > 2:
                    self.parts.setdefault(part, mark)
        return mark

    def spread(self, text: str) -> str:
        """Replace the values, their other spellings and their longer parts."""
        # Some letters get longer in lower case. Then the places would not fit.
        low = "".join(c if len(c.lower()) > 1 else c.lower() for c in text)
        spans: list[tuple[int, int, str]] = [(*m.span(), "") for m in _MARK.finditer(text)]
        for values, form in ((self.words, r"(?<![^\W_])(?:{})(?![^\W_])"), (self.anywhere, "{}")):
            longest = sorted(values, key=len, reverse=True)
            for at in range(0, len(longest), 500):
                pattern = "|".join(re.escape(one) for one in longest[at : at + 500])
                found = re.finditer(form.format(pattern), low)
                spans += [(*m.span(), values[m.group()]) for m in found]
        i = 0
        while self.parts and i <= len(low) - PART:
            mark = self.parts.get(low[i : i + PART])
            if mark is None:
                i += 1
                continue
            end = i + 1
            while end <= len(low) - PART and low[end : end + PART] in self.parts:
                end += 1
            part = low[i : end + PART - 1]
            # A shorter part that is only letters is mostly an ordinary word.
            if len(part) >= LETTERS or not part.isalpha():
                spans.append((i, end + PART - 1, mark))
            i = end
        return _replace(text, spans)


def _replace(text: str, spans: list[tuple[int, int, str]]) -> str:
    """Put the marks in. Of spans that overlap, the first and longest gives the mark.

    A span without a mark is a placeholder that is already there. It stays as it is.
    """
    out, last = [], 0
    kept = [(start, end) for start, end, mark in spans if not mark]
    for start, end, mark in sorted((s for s in spans if s[2]), key=lambda s: (s[0], -s[1])):
        at = bisect_left(kept, (start, 0))
        if at < len(kept) and kept[at][0] < end or at and kept[at - 1][1] > start:
            continue
        if start < last:
            last = max(last, end)
            continue
        out += [text[last:start], mark]
        last = end
    return "".join([*out, text[last:]])


def redact(text: str, field: str = "") -> Cleaned:
    """Replace every secret and every personal detail in a text.

    field is its JSON Pointer in the action, because {"password": "x"} is only a secret
    together with its name.
    """
    if len(text) > MAX_TEXT:
        return Cleaned(HIDDEN, complete=False)
    values = _Values()
    for _ in range(MAX_PASSES):
        part = Part(field, "text", text)
        # There is no time limit here, so names are looked for in the whole text.
        reports = (_SECRETS.look(part), _PERSONAL.look_at(part, 2 * MAX_TEXT))
        found = [one for report in reports for one in report.found if one.start is not None]
        if not found:
            return Cleaned(text, values.counts, all(report.complete for report in reports))
        text = values.spread(_replace(text, _marks(text, found, values)))
    # Each pass can join two harmless parts into something that looks like a secret. A text
    # that never settles is hidden completely.
    return Cleaned(HIDDEN, values.counts, complete=False)


def _marks(text: str, found: list[Found], values: _Values) -> list[tuple[int, int, str]]:
    spans: list[tuple[int, int, str]] = []
    # A secret goes first, because it can look like something else as well.
    for one in sorted(found, key=lambda f: (f.category != "secret", f.start or 0)):
        start = one.start or 0
        end = start + (one.length or 0)
        if any(start < b and end > a for a, b, _ in spans if one.category != "secret"):
            continue  # what is left of it is found in the next pass
        kind = "SECRET" if one.category == "secret" else _PLACEHOLDERS[one.note]
        spans.append((start, end, values.name(text[start:end], kind)))
    return spans
