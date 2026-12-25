"""Replace secrets and personal data in a text with clear placeholders.

The same value always gets the same placeholder within one text, so that the text still
makes sense: "[PERSON 1] wrote to [PERSON 2]". The steps are repeated until the detectors
find nothing more.

A value that was found in one place is also replaced everywhere else in the text: with other
upper and lower case, in the encoded forms below, and in longer parts of it. A number is
found with any short separators between its digits. A detector could have missed those,
because the word next to it was not there.
"""

import base64
import html
import re
from dataclasses import dataclass, field
from typing import Any
from urllib.parse import quote

from .base import Found, Part
from .personal import TYPES, PersonalData
from .secrets import Secrets

MAX_PASSES = 8
MAX_TEXT = 1 << 20
PART = 8  # so many signs of a value in a row must not stay
LETTERS = 12  # the same for a part that is only letters
MAX_WORD = 64  # a longer value is found by its parts
MAX_CODED = 5000  # of a longer value, such as a whole file, the encoded forms are not searched
MAX_PARTS = 3_000_000  # they need memory

HIDDEN = "[REMOVED]"
_PLACEHOLDERS = {one.note: one.placeholder for one in TYPES.values()}
_MARK = re.compile(r"\[(?:SECRET|" + "|".join(_PLACEHOLDERS.values()) + r") \d+\]")
_BLANK = "\ue000"  # stands for each sign of a placeholder, and is in no value
_TOKEN = re.compile(r"[^\W_]+|[\W_]")
_NUMBER = re.compile(r"\d(?:[\W_]{0,3}\d)*")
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
    if len(value) > MAX_CODED:
        return set()
    raw = value.encode("utf-8", "surrogatepass")
    forms = {
        quote(raw, safe=""),
        quote(raw),
        html.escape(value),
        value.encode("ascii", "backslashreplace").decode(),
        raw.hex(),
    }
    if "@" in value:
        forms |= {value.replace("@", one) for one in ("%40", "\\u0040", "&#64;", "&#x40;")}
    # Base64 looks different at each of three places. The signs at the ends depend on the
    # text around the value.
    for shift in range(3):
        coded = base64.b64encode(b"\0" * shift + raw).decode().rstrip("=")
        coded = coded[(0, 2, 3)[shift] : -1 if (len(raw) + shift) % 3 else None]
        forms |= {coded, coded.translate(str.maketrans("+/", "-_"))}
    return {form.lower() for form in forms} - {value.lower()}


def _digits(value: str) -> str:
    return "".join(str(int(c)) for c in value if c.isdecimal())


def _is_number(value: str) -> bool:
    """Say whether a value is a number, perhaps with a few letters such as an IBAN has."""
    return len(_digits(value)) >= PART and sum(c.isalpha() for c in value) <= 3


class _Values:
    """The values that were found, and their placeholders.

    Every lookup is one step for each place in the text, however many values there are.
    """

    def __init__(self) -> None:
        self.names: dict[str, str] = {}
        self.counts: dict[str, int] = {}
        # All in lower case. words are replaced only as whole words, and lengths says how long
        # the ones are that begin with a token.
        self.words: dict[str, str] = {}
        self.lengths: dict[str, set[int]] = {}
        # Pieces of PART signs. The number says from which length letters alone count.
        self.parts: dict[str, tuple[str, int]] = {}
        self.digits: dict[str, str] = {}

    @property
    def too_many(self) -> bool:
        """Say whether they need too much memory."""
        return len(self.parts) + len(self.digits) > MAX_PARTS

    def name(self, value: str, kind: str) -> str:
        """Return the placeholder of a value. A new value gets the next number."""
        low, number = value.lower(), _is_number(value)
        key = _digits(value) if number else re.sub(r"\s", "", low) or value
        if key in self.names:
            return self.names[key]
        self.counts[kind] = self.counts.get(kind, 0) + 1
        mark = self.names[key] = f"[{kind} {self.counts[kind]}]"
        if number:
            for i in range(len(key) - PART + 1):
                self.digits.setdefault(key[i : i + PART], mark)
        self._add_word(low, mark)
        if kind == "PERSON":
            for word in low.split():
                if len(word) >= 3:
                    self._add_word(word, mark, 3)
                    self.names.setdefault(word, mark)
        else:
            self._add_parts(low, mark, LETTERS)
        joined = re.sub(r"[\s-]", "", low)
        if joined != low:
            self._add_word(joined, mark)
            self._add_parts(joined, mark, min(LETTERS, len(joined)))
        for form in _forms(value):
            self._add_parts(form, mark, PART)
        return mark

    def _add_word(self, low: str, mark: str, least: int = 4) -> None:
        # Shorter ones, such as the password "a", are in every text.
        if least <= len(low) <= MAX_WORD:
            self.words.setdefault(low, mark)
            first = _TOKEN.match(low).group()  # type: ignore[union-attr]
            self.lengths.setdefault(first, set()).add(len(low))

    def _add_parts(self, low: str, mark: str, least: int) -> None:
        for i in range(len(low) - PART + 1):
            part = low[i : i + PART]
            if len(set(part)) > 1:
                self.parts.setdefault(part, (mark, least))

    def spread(self, text: str) -> str:
        """Replace the values, their other spellings and their longer parts."""
        hidden = _MARK.sub(lambda m: _BLANK * len(m.group()), text)
        # Some letters get longer in lower case. Then the places would not fit.
        low = "".join(c if len(c.lower()) > 1 else c.lower() for c in hidden)
        return _replace(text, [*self._whole_words(low), *self._numbers(low), *self._pieces(low)])

    def _whole_words(self, low: str) -> list[tuple[int, int, str]]:
        spans = []
        for token in _TOKEN.finditer(low):
            start = token.start()
            if start and low[start - 1].isalnum():
                continue
            for size in sorted(self.lengths.get(token.group(), ()), reverse=True):
                end = start + size
                mark = self.words.get(low[start:end])
                if mark and not low[end : end + 1].isalnum():
                    spans.append((start, end, mark))
                    break
        return spans

    def _numbers(self, low: str) -> list[tuple[int, int, str]]:
        spans = []
        for m in _NUMBER.finditer(low) if self.digits else ():
            places = [m.start() + i for i, c in enumerate(m.group()) if c.isdecimal()]
            for start, end, mark in _runs(_digits(m.group()), self.digits):
                first = places[start]
                first -= first > 0 and low[first - 1] in "+("
                spans.append((first, places[end - 1] + 1, mark))
        return spans

    def _pieces(self, low: str) -> list[tuple[int, int, str]]:
        spans = []
        for start, end, (mark, least) in _runs(low, self.parts):
            # A shorter part that is only letters is mostly an ordinary word.
            if end - start >= least or not low[start:end].isalpha():
                spans.append((start, end, mark))
        return spans


def _runs(text: str, known: dict[str, Any]) -> list[tuple[int, int, Any]]:
    """Return the places where one known piece follows the other, and what the first one is."""
    found, i, last = [], 0, len(text) - PART
    while i <= last:
        what = known.get(text[i : i + PART])
        if what is None:
            i += 1
            continue
        end = i + 1
        while end <= last and text[end : end + PART] in known:
            end += 1
        found.append((i, end + PART - 1, what))
        i = end
    return found


def _replace(text: str, spans: list[tuple[int, int, str]]) -> str:
    """Put the marks in. Of spans that overlap, the first and longest gives the mark."""
    out, last = [], 0
    for start, end, mark in sorted(spans, key=lambda s: (s[0], -s[1])):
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
        text = _replace(text, _marks(text, found, values))
        if values.too_many:
            break
        text = values.spread(text)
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
