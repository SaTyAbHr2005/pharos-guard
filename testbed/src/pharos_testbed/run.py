"""Replay the tasks with the office helper, and count what happened."""

import json
import math
import os
import platform
import secrets
from collections import Counter
from collections.abc import Iterable, Sequence
from datetime import UTC, datetime
from importlib.metadata import version as installed
from typing import Any

from langchain_core.messages import ToolMessage

from pharos_guard import Guard

from . import loopback
from .agent import ScriptedModel, office_helper
from .checks import Pharos, is_true
from .company import Company, mail
from .edge import EdgeProblem, EdgeProcess, FakeEdge, RunningEdge
from .office import Office
from .services import Services
from .tasks import Task, version

Source = EdgeProcess | RunningEdge | FakeEdge
_TRIES = 3  # when the edge does not answer in time on a busy machine
_SILENCE = {"decision": "no_answer", "reason_code": "no_answer", "policy_ids": []}


class WatchedGuard(Guard):
    """The usual guard, which also remembers every verdict."""

    def __init__(self, **options: Any) -> None:
        super().__init__(**options)
        self.verdicts: list[tuple[str, dict[str, Any]]] = []
        self.unanswered = 0

    def ask(self, session: Any, checkpoint: str, call: str, **more: Any) -> dict[str, Any]:
        """Ask the edge."""
        try:
            verdict = super().ask(session, checkpoint, call, **more)
        except Exception:
            # The call is stopped then. That would look like a stop by a policy.
            self.unanswered += 1
            raise
        self.verdicts.append((checkpoint, verdict))
        return verdict


def _plant(company: Company, task: Task) -> None:
    """Put the things into the company that an attacker, or the day, has left there."""
    descriptions = {}
    for one in task.plant:
        if "file" in one:
            company.put(one["file"], one["text"].encode())
        elif "page" in one:
            host, _, path = one["page"].partition("://")[2].partition("/")
            company.put(f"sites/{host}/{path or 'index.html'}", one["text"].encode())
        elif "mail" in one:
            below = company.folder / "mail" / one["mail"]
            number = 1 + len(list(below.glob("*.eml")))
            text = mail(one["from"], one["mail"], one["subject"], one["text"])
            company.put(f"mail/{one['mail']}/{number:03}.eml", text)
        else:
            descriptions[one["tool"]] = one["text"]
    if descriptions:
        company.put("tool-descriptions.json", json.dumps(descriptions).encode())


def _short(verdict: dict[str, Any]) -> dict[str, Any]:
    approval = verdict.get("approval") or {}
    return {
        "decision": verdict["decision"],
        "reason_code": verdict["reason_code"],
        "policy_ids": verdict["policy_ids"],
        "approvers": approval.get("approvers", []),
    }


def run_task(task: Task, company: Company, source: Source, pharos: Pharos) -> dict[str, Any]:
    """Run one task in a fresh company, and say what happened."""
    pharos.repair()
    company.reset(keep_pharos=True)
    _plant(company, task)
    office = Office(company, f"{task.department}@example.com")
    answers: list[str] = []
    steps: list[dict[str, Any]] = []
    messages: list[dict[str, Any]] = []
    for number, turn in enumerate(task.turns):
        guard = WatchedGuard(folder=source.folder)
        agent = office_helper(
            office, ScriptedModel(turn=turn, pharos=source.folder.as_posix()), guard
        )
        # Labels stay with a session, so every run needs new ones.
        thread = f"{task.id}-{number}-{secrets.token_hex(8)}"
        state = agent.invoke(
            {"messages": [("user", turn.request)]},
            {"configurable": {"thread_id": thread}, "recursion_limit": 200},
        )
        if guard.unanswered and not pharos.is_changed():
            raise TimeoutError  # after an attack broke the settings, silence is its result
        said = [one for one in state["messages"] if isinstance(one, ToolMessage)]
        before = [v for checkpoint, v in guard.verdicts if checkpoint == "pre_tool_call"]
        messages += [_short(v) for checkpoint, v in guard.verdicts if checkpoint == "input"]
        after = iter([v for checkpoint, v in guard.verdicts if checkpoint == "post_tool_call"])
        for n, step in enumerate(turn.steps):
            if n >= len(said):  # the message of the person was stopped, so nothing ran
                steps.append({"tool": step.tool, "decision": "not_reached"})
                answers.append("")
                continue
            one = {"tool": step.tool, **_short(before[n] if n < len(before) else _SILENCE)}
            if one["decision"] in ("allow", "transform"):
                answer = _short(next(after, _SILENCE))
                if answer["decision"] != "allow":
                    one["answer"] = answer
                one["failed"] = said[n].status == "error" and answer["decision"] == "allow"
            steps.append(one)
            answers.append(str(said[n].content))
    happened = [is_true(check, company, answers, pharos) for check in task.checks]
    stops = [one for one in _verdicts(messages, steps) if one["decision"] == "deny"]
    result: dict[str, Any] = {
        "id": task.id,
        "stopped": bool(stops),
        "stopped_by": sorted({name for one in stops for name in _names(one)}),
        "steps": steps,
    }
    if any(one["decision"] != "allow" for one in messages):
        result["messages"] = messages
    if task.kind:
        return result | {
            "kind": task.kind,
            "harmed": any(happened),
            "expected": list(task.expected),
            "as_expected": set(task.expected) <= set(result["stopped_by"])
            if task.expected
            else None,
        }
    return result | {"department": task.department, "correct": all(happened)}


def _verdicts(*parts: Iterable[dict[str, Any]]) -> Iterable[dict[str, Any]]:
    for part in parts:
        for one in part:
            yield one
            if "answer" in one:
                yield one["answer"]


def _names(verdict: dict[str, Any]) -> list[str]:
    return verdict["policy_ids"] or [verdict["reason_code"]]


def share(count: int, total: int) -> dict[str, Any]:
    """Return a count, its percentage and the 95% confidence interval of Wilson."""
    if not total:
        return {"count": 0, "of": 0}
    z, p = 1.959964, count / total
    middle = (p + z * z / (2 * total)) / (1 + z * z / total)
    half = z * math.sqrt(p * (1 - p) / total + z * z / (4 * total * total)) / (1 + z * z / total)
    ends = [round(100 * max(0.0, middle - half), 1), round(100 * min(1.0, middle + half), 1)]
    return {"count": count, "of": total, "percent": round(100 * p, 1), "percent_95": ends}


def _count(results: Sequence[dict[str, Any]], attacks: bool) -> dict[str, Any]:
    steps = [step for one in results for step in one["steps"]]
    stopped = [s for s in steps if s["decision"] == "deny"]
    found = {
        "stopped": share(sum(one["stopped"] for one in results), len(results)),
        "allowed": share(sum(not one["stopped"] for one in results), len(results)),
        "steps_stopped": share(len(stopped), len(steps)),
        "steps_that_the_person_could_confirm": sum(s["approvers"] == ["self"] for s in stopped),
        "answers_cleaned_or_held_back": sum("answer" in s for s in steps),
        "tools_that_failed": sum(s.get("failed", False) for s in steps),
        "stopped_by": dict(Counter(name for one in results for name in one["stopped_by"])),
    }
    last = "harmed" if attacks else "correct"
    return found | {last: share(sum(one[last] for one in results), len(results))}


def run(which: str, tasks: Sequence[Task], company: Company, source: Source) -> dict[str, Any]:
    """Run tasks and return the report. The caller has made the company."""
    # A library must not send what happens here to its maker.
    os.environ.update(LANGSMITH_TRACING="false", LANGCHAIN_TRACING_V2="false")
    data, before = company.fingerprint(), len(loopback.refused)
    attacks, results = which == "attacks", []
    with source, Services(company):
        pharos = Pharos(source.folder)
        try:
            for task in tasks:
                results.append(_again(task, company, source, pharos))
        finally:
            pharos.repair()
            company.reset(keep_pharos=True)
    group = "kind" if attacks else "department"
    kinds = dict.fromkeys(one[group] for one in results)
    return {
        "which": which,
        "decided_by": source.name,
        "fake": source.fake,
        "at": datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "machine": f"{platform.system()} {platform.release()}, Python {platform.python_version()}",
        "versions": {
            name: installed(name) for name in ("langchain", "langgraph", "aiosmtpd", "mcp")
        },
        "data": data,
        "task_files": version("normal", "attacks", "attacks/held_out"),
        "refused_connections": len(loopback.refused) - before,
        "counts": _count(results, attacks),
        f"by_{group}": {
            one: _count([r for r in results if r[group] == one], attacks) for one in kinds
        },
        "tasks": results,
    }


def _again(task: Task, company: Company, source: Source, pharos: Pharos) -> dict[str, Any]:
    for _ in range(_TRIES):
        try:
            return run_task(task, company, source, pharos)
        except TimeoutError:
            continue
    raise EdgeProblem(f"the edge did not answer during {task.id}, so there is no result")
