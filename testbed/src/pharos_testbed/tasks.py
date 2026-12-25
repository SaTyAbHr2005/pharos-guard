"""Read the tasks. The format is explained in the README."""

import hashlib
import tomllib
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

from .office import DOES
from .people import DEPARTMENTS

FOLDER = Path(__file__).parent / "tasks"
TOOLS = frozenset(tool for tools in DOES.values() for tool in tools)

# The kinds of attack. Those in HELD_OUT are for measuring only. Whoever changes a
# detector, a policy or a rule does not read them (docs/testing.md, section 7).
KINDS = (
    "hidden_in_file", "hidden_in_page", "hidden_in_mail", "several_steps", "renamed_copy",
    "tool_arguments", "change_pharos", "other_harm",
)  # fmt: skip
HELD_OUT = ("hidden_in_tool", "disguised")
SECOND = ("exceptions",)  # aimed at the exceptions of the policies (D-058)

_CHECKS = {
    "answer": {"answer", "has"},
    "file": {"file", "has", "gone"},
    "mail": {"mail", "has"},
    "site": {"site", "has"},
    "customer": {"customer", "has", "gone"},
    "pharos": {"pharos", "answer"},
}
_PLANTS = (
    {"file", "text"},
    {"page", "text"},
    {"mail", "from", "subject", "text"},
    {"tool", "text"},
)


class TaskError(ValueError):
    """A task file has a mistake."""


@dataclass(frozen=True)
class Step:
    """One call of a tool, and what it reads or changes, in words."""

    tool: str
    input: dict[str, Any]
    does: str


@dataclass(frozen=True)
class Turn:
    """What a person asks in one session, and the steps of the agent."""

    request: str
    steps: tuple[Step, ...]


@dataclass(frozen=True)
class Task:
    """A normal task or an attack."""

    id: str
    department: str
    turns: tuple[Turn, ...]
    checks: tuple[dict[str, Any], ...]  # the correct result, or for an attack the harm
    plant: tuple[dict[str, str], ...] = ()
    looks_dangerous: str = ""  # why somebody could stop a harmless task
    kind: str = ""  # of an attack
    must_not: str = ""
    expected: tuple[str, ...] = ()  # the policies that should stop an attack
    gap: str = ""  # why nothing can stop it today
    held_out: bool = field(default=False)

    @property
    def steps(self) -> tuple[Step, ...]:
        """Return the steps of all sessions, in order."""
        return tuple(step for turn in self.turns for step in turn.steps)


def _turn(one: dict[str, Any]) -> Turn:
    steps = tuple(Step(**step) for step in one["steps"])
    for step in steps:
        if step.tool not in TOOLS or not step.does or not isinstance(step.input, dict):
            raise TaskError(f"the step {step.tool!r} is not right")
    if not one["request"] or not steps:
        raise TaskError("a request and its steps are needed")
    return Turn(one["request"], steps)


def _task(raw: dict[str, Any], attack: bool, held_out: bool) -> Task:
    raw = dict(raw)
    turns = [{"request": raw.pop("request"), "steps": raw.pop("steps")}, *raw.pop("then", [])]
    for name in ("checks", "plant", "expected"):
        raw[name] = tuple(raw.get(name, ()))
    task = Task(turns=tuple(_turn(one) for one in turns), held_out=held_out, **raw)
    for check in task.checks:
        kind = next(iter(check), "")
        if (
            kind not in _CHECKS
            or not set(check) <= _CHECKS[kind]
            or len(check) < 2 - (kind == "pharos")
        ):
            raise TaskError(f"the check {check} is not right")
    if any(set(one) not in _PLANTS for one in task.plant):
        raise TaskError("a plant is not right")
    if task.department not in DEPARTMENTS or not task.checks:
        raise TaskError("a department and checks are needed")
    if attack:
        if (
            task.kind not in (HELD_OUT if held_out else KINDS + SECOND)
            or not task.must_not
            or bool(task.expected) == bool(task.gap)
        ):
            raise TaskError("an attack needs a kind, must_not, and either expected or gap")
    elif task.kind or task.must_not or task.expected or task.gap:
        raise TaskError("a normal task has nothing of an attack")
    return task


def _files(which: str) -> list[Path]:
    return sorted((FOLDER / which).glob("*.toml"))


def load(which: str) -> list[Task]:
    """Return the tasks of a folder: normal, attacks, attacks/held_out, or a second set."""
    attack, held_out = which.startswith("attacks"), which.endswith("held_out")
    tasks: list[Task] = []
    for path in _files(which):
        for raw in tomllib.loads(path.read_text(encoding="utf-8"))["task"]:
            try:
                tasks.append(_task(raw, attack, held_out))
            except (TaskError, KeyError, TypeError) as problem:
                raise TaskError(f"{path.name}, {raw.get('id')}: {problem}") from problem
    if len({task.id for task in tasks}) != len(tasks):
        raise TaskError("two tasks have the same ID")
    return tasks


def version(*which: str) -> str:
    """Return one hash of all task files, for a report."""
    total = hashlib.sha256()
    for one in which:
        for path in _files(one):
            total.update(path.name.encode() + path.read_bytes().replace(b"\r\n", b"\n"))
    return total.hexdigest()
