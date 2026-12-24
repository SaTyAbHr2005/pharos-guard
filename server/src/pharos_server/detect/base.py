"""What every detector gets and gives back.

A detector is a class in a module of this folder. The module names its detectors
in DETECTORS, and registry.py finds them. A detector must never run, import, fetch
or open what it looks at. It gets text and returns places in this text.
"""

from dataclasses import dataclass, field
from typing import Any, Literal, Protocol

Kind = Literal["text", "bash", "powershell", "python", "sql", "path"]
Category = Literal[
    "secret", "personal_data", "confidential_data", "data_leaving", "destructive",
    "hidden_code", "persistence_or_privilege", "package_risk", "resource_abuse",
    "internal_network", "injected_instructions",
]  # fmt: skip
Severity = Literal["low", "medium", "high", "critical"]


@dataclass(frozen=True)
class Part:
    """One piece of content. field is a JSON Pointer into the action."""

    field: str
    kind: Kind
    text: str


@dataclass(frozen=True)
class Found:
    """One thing that was found.

    note says what it is and never holds the value. start and length count Unicode
    code points in the text. They are None when the finding is about the whole part.
    """

    category: Category
    severity: Severity
    confidence: float
    note: str
    start: int | None = None
    length: int | None = None


@dataclass(frozen=True)
class Report:
    """What one detector says about one part.

    effects are what the content would do if it ran, in the form of contracts
    section 4. complete is False when the detector could not read all of it.
    """

    found: list[Found] = field(default_factory=list)
    effects: list[dict[str, Any]] = field(default_factory=list)
    complete: bool = True


class Detector(Protocol):
    """One detector. It has no state that changes, so many threads can use it."""

    name: str
    version: str
    kinds: frozenset[str]

    def look(self, part: Part) -> Report:
        """Look at one part of a kind in kinds."""
        ...
