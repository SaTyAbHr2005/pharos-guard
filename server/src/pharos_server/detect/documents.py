"""Recognise confidential documents, by their marking and by comparing them.

A marking is a line that says how the document may be used, such as "Confidential" in a
header or "Classification: internal". The word inside a sentence is not a marking.

For the comparison, a company registers files. Pharos keeps only fingerprints of them:
keyed hashes of overlapping pieces of eight words, and of those only the smallest in each
row of four. Without the key nobody can test a guess against them, and the text cannot be
read back. Any copy of 19 words or more shares at least three fingerprints with the file,
and that is a finding. Changed spaces, signs and upper case do not matter. Other words do.
"""

import hmac
import math
import re
import time
import unicodedata
from collections import Counter
from collections.abc import Iterable, Mapping
from dataclasses import dataclass, field
from hashlib import blake2b
from typing import Protocol

from .base import Found, Part, Report

# Markings

# From strict to loose. "Internal use only" is common, so it alone is less severe.
_WORDS = (
    r"(?:strictly |highly |company |commercial(?:ly)? |private (?:and|&) |business )?"
    r"(?:confidential|secret|restricted)(?: document)?"
    r"|top secret|trade secret|not for (?:public |external )?(?:distribution|release|circulation)"
    r"|(?:strictly )?private and confidential|do not (?:distribute|forward)"
    r"|need[- ]to[- ]know(?: basis)?|attorney[- ]client privileged|privileged and confidential"
)
_INTERNAL = r"(?:for )?internal(?: use)?(?: only)?|company internal"
_LABEL = re.compile(
    r"^[ \t#>*_|/;<!-]{0,20}(?:document |data |information |security )?"
    r"(?:classification|sensitivity|confidentiality|security level|marking|tlp)(?: level)?[*_\"']*"
    rf"[ \t]*[:=|-][ \t]*[*_\"']*(?P<word>{_WORDS}|{_INTERNAL}|c[23]|tlp:(?:red|amber)|red|amber)"
    r"\b",
    re.I | re.M,
)
# The usual sentence on a cover or in a footer. The one below emails is left out, because
# companies add it to every email.
_SENTENCE = re.compile(
    r"\bthis (?:document|report|presentation|file|memo|spreadsheet)(?: and its contents?)? "
    r"(?:is|are|contains) (?P<word>(?:strictly |highly |company )?(?:private and )?confidential)\b",
    re.I,
)
# The whole line, or a part of it between | - and similar signs, is the marking. A short
# rest is allowed on both sides, such as a page number or the name of the company.
_LINE = re.compile(rf"(?P<word>{_WORDS}|{_INTERNAL}|tlp:(?:red|amber))", re.I)
_CUT = re.compile(r"\s[|/·•–—-]\s|\.\s|\||\t| {3,}|[\[\]()]")
_AROUND = " \t#>*_=~-–—.!:;,/<\"'"
# What may stand next to the marking in the same part.
_REST = re.compile(
    r"(?:(?:and|&) proprietary|proprietary (?:and|&)|draft|copy|page \d+(?: of \d+)?|\d+"
    r"|©.{0,60}|\(?c\)?.{0,60}|all rights reserved|by .{1,40})?",
    re.I,
)
_LONGEST_LINE = 160


def _marked(text: str) -> tuple[int, int, bool] | None:
    """Return the first strongest marking: start, end, and whether it is only internal."""
    internal = None
    for m in _LABEL.finditer(text):
        start, end = m.span("word")
        if not re.fullmatch(rf"{_INTERNAL}|c2|amber", m.group("word"), re.I):
            return start, end, False
        internal = internal or (start, end, True)
    if m := _SENTENCE.search(text):
        return *m.span("word"), False
    done = -1
    for m in _LINE.finditer(text):
        # Only near line ends, so that one very long line does not take long.
        first = text.rfind("\n", max(0, m.start() - _LONGEST_LINE - 1), m.start()) + 1
        last = text.find("\n", m.end(), m.end() + _LONGEST_LINE)
        if last < 0 and m.end() + _LONGEST_LINE >= len(text):
            last = len(text)
        if first == done or last < 0 or not first and m.start() > _LONGEST_LINE:
            continue
        if last - first > _LONGEST_LINE:
            continue
        line, at = text[first:last], 0
        for part in _CUT.split(line):
            begin = line.index(part, at)
            at = begin + len(part)
            clean = part.strip(_AROUND)
            word = _LINE.match(clean)
            if word is None or not _REST.fullmatch(clean[word.end() :].strip(_AROUND)):
                continue
            start = first + begin + part.index(clean)
            only_internal = bool(re.fullmatch(_INTERNAL, word.group(), re.I))
            # One word in a list or a table is often a value and not a marking.
            if only_internal and " " not in word.group():
                continue
            if clean.islower() and " " not in word.group():
                continue
            if not only_internal:
                return start, start + word.end(), False
            internal = internal or (start, start + word.end(), True)
        done = first
    return internal


class Documents:
    """Markings of confidential documents."""

    name = "confidential_documents"
    version = "0.1.0"
    kinds = frozenset({"text"})

    def look(self, part: Part) -> Report:
        """Look for a marking. One finding is enough for the whole text."""
        marking = _marked(part.text)
        if marking is None:
            return Report()
        start, end, internal = marking
        note = "Marked for internal use only" if internal else "Marked as confidential"
        severity, confidence = ("medium", 0.8) if internal else ("high", 0.9)
        return Report(
            [Found("confidential_data", severity, confidence, note, start, end - start)]  # type: ignore[arg-type]
        )


# Comparing with registered files

FORMAT = 1  # raise it when any number below or the cleaning changes
WORDS = 8
ROW = 4
KEY_SIZE = 32
MAX_FILE = 5_000_000  # characters of one registered file
LEAST = 3  # so many shared fingerprints are no accident
_WORD = re.compile(r"\w+")


@dataclass(frozen=True)
class File:
    """What is kept about a registered file. It holds nothing of the text."""

    file_id: str
    fingerprints: frozenset[int]


@dataclass(frozen=True)
class Same:
    """How much of a text and of a registered file is the same."""

    file_id: str
    shared: int
    of_text: float
    of_file: float


class Store(Protocol):
    """The registered files of one company."""

    def files_with(self, fingerprints: Iterable[int]) -> Mapping[str, int]:
        """Return how many of these fingerprints each file has. Leave out files with none."""
        ...

    def size(self, file_id: str) -> int:
        """Return how many fingerprints a file has."""
        ...


@dataclass
class MemoryStore:
    """A store for tests and for one process."""

    _files: dict[int, set[str]] = field(default_factory=dict)
    _sizes: dict[str, int] = field(default_factory=dict)

    def add(self, file: File) -> None:
        """Register a file, or replace it."""
        self.remove(file.file_id)
        self._sizes[file.file_id] = len(file.fingerprints)
        for one in file.fingerprints:
            self._files.setdefault(one, set()).add(file.file_id)

    def remove(self, file_id: str) -> None:
        """Forget a file."""
        self._sizes.pop(file_id, None)
        for files in self._files.values():
            files.discard(file_id)

    def files_with(self, fingerprints: Iterable[int]) -> Mapping[str, int]:
        """Return how many of these fingerprints each file has."""
        return Counter(name for one in fingerprints for name in self._files.get(one, ()))

    def size(self, file_id: str) -> int:
        """Return how many fingerprints a file has."""
        return self._sizes[file_id]


def key_for(company_key: bytes, tenant_id: str) -> bytes:
    """Make the key for the fingerprints of one company from its secret key."""
    if len(company_key) < KEY_SIZE:
        raise ValueError(f"the key must have at least {KEY_SIZE} bytes")
    return hmac.digest(company_key, f"pharos fingerprints {FORMAT} {tenant_id}".encode(), "sha256")


def fingerprints(text: str, key: bytes, until: float = math.inf) -> frozenset[int]:
    """Return the keyed fingerprints of a text. A text of fewer than eight words has none.

    until is a time of the monotonic clock. After it, the rest of the text is left out.
    """
    if len(key) != KEY_SIZE:
        raise ValueError(f"the key must have {KEY_SIZE} bytes")
    words = [w.encode() for w in _WORD.findall(unicodedata.normalize("NFKC", text).casefold())]
    start = blake2b(key=key, digest_size=8)
    hashes = []
    for i in range(len(words) - WORDS + 1):
        if i % 1000 == 0 and time.monotonic() >= until:
            break
        one = start.copy()
        one.update(b" ".join(words[i : i + WORDS]))
        # 63 bits, so that it fits into a bigint of PostgreSQL.
        hashes.append(int.from_bytes(one.digest(), "big") >> 1)
    return frozenset(
        min(hashes[i : i + ROW]) for i in range(max(1, len(hashes) - ROW + 1)) if hashes
    )


def register(file_id: str, text: str, key: bytes) -> File:
    """Make what is kept about a file. It is an error when the file cannot be recognised."""
    if len(text) > MAX_FILE:
        raise ValueError(f"the file has more than {MAX_FILE} characters")
    found = fingerprints(text, key)
    if len(found) < LEAST:
        raise ValueError("the file has too few words to recognise it")
    return File(file_id, found)


def compare(text: str, key: bytes, store: Store) -> tuple[Report, list[Same]]:
    """Compare a text with the registered files of a company.

    The finding is about the whole text. The list is for the record: it names the files.
    """
    own = fingerprints(text, key)
    shared = [(name, count, store.size(name)) for name, count in store.files_with(own).items()]
    return judge(len(own), shared)


def judge(own: int, files: Iterable[tuple[str, int, int]]) -> tuple[Report, list[Same]]:
    """Say what shared fingerprints mean.

    own is the number of fingerprints of the text. A file is its ID, the number of shared
    fingerprints and the number of all of its own.
    """
    same = [
        Same(name, shared, shared / own, shared / max(1, size))
        for name, shared, size in files
        if shared >= LEAST
    ]
    same.sort(key=lambda one: (-one.shared, one.file_id))
    if not same:
        return Report(), []
    whole = any(one.of_file >= 0.5 for one in same)
    note = "The same text as a registered file" if whole else "Parts of a registered file"
    confidence = 1.0 if whole else 0.95
    return Report([Found("confidential_data", "high", confidence, note)]), same


DETECTORS = [Documents()]
