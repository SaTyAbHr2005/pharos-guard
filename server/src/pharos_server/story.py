"""Turn the events of one session into steps that a person can read."""

from collections.abc import Iterable
from typing import Any

_KINDS = {
    "session_started": "started",
    "prompt_submitted": "prompt",
    "action_decided": "action",
    "action_finished": "action",
    "output_sent": "answer",
    "session_ended": "ended",
}


def build(events: Iterable[dict[str, Any]]) -> list[dict[str, Any]]:
    """Return the steps of a session. The events come from one device, in its order."""
    steps: list[dict[str, Any]] = []
    waiting: dict[tuple[str, bool], dict[str, Any]] = {}  # actions without a result
    for event in events:
        kind = _KINDS.get(event["event_type"])
        if kind is None:
            continue
        # The records of a vendor can hold what was also checked live. These are two steps.
        name = (event["action_id"], bool(event.get("imported")))
        if event["event_type"] == "action_finished" and name in waiting:
            _finish(waiting.pop(name), event)
            continue
        step = _step(kind, event)
        steps.append(step)
        if event["event_type"] == "action_decided" and step["result"] in ("asked", "unknown"):
            # The same action can be checked twice, for example after a question.
            waiting[name] = step
        elif step["imported"] and (event["outcome"] or {}).get("status") == "unknown":
            waiting[name] = step  # the vendor had no answer of the tool yet
    return steps


def _went_through(kind: str, decision: str | None) -> bool:
    """Say whether this is an answer that nothing happened to. Its verdict is only there for the
    silent policies, so it is no part of the story, and it must not hide an earlier stop."""
    return kind == "action_finished" and decision == "allow"


def _step(kind: str, event: dict[str, Any]) -> dict[str, Any]:
    verdict = event["verdict"] or {}
    if _went_through(event["event_type"], verdict.get("decision")):
        verdict = {}
    outcome = event["outcome"] or {}
    return {
        "kind": kind,
        "at": event["occurred_at"],
        "action_id": event["action_id"],
        "tool": event["tool"],
        "preview": (event["content"] or {}).get("preview"),
        "effects": event["effects"],
        "decision": verdict.get("decision"),
        "reason_code": verdict.get("reason_code"),
        "policy_ids": verdict.get("policy_ids", []),
        "result": _result(event) if kind == "action" else None,
        "asked": kind == "action" and _result(event) == "asked",
        "approval_id": verdict.get("approval_id"),
        "answer": _answer(event) if event["event_type"] == "action_finished" else None,
        "degraded": verdict.get("degraded", False),
        "duration_ms": outcome.get("duration_ms"),
        "labels_added": event["labels_added"],
        # Read afterwards from the records of a vendor, so nobody could stop it.
        "imported": bool(event.get("imported")),
    }


def _result(event: dict[str, Any]) -> str:
    status = (event["outcome"] or {}).get("status")
    if event["event_type"] == "action_finished":
        return "failed" if status == "failed" else "ran"
    if (event["verdict"] or {}).get("decision") == "deny":  # an imported one has no verdict
        # Without an outcome, the person was asked in the agent's own window.
        return "stopped" if status == "not_run" else "asked"
    # Pharos allowed it, but another call of the same request was denied, so none ran.
    return "stopped" if status == "not_run" else "unknown"


def incident_step(event: dict[str, Any]) -> dict[str, Any]:
    """Return one step of an incident, from what History.steps says about an event."""
    kind = _KINDS.get(event["event_type"], event["event_type"])  # what a device says about itself
    result = None
    if kind == "action":
        result = _result(
            {
                "event_type": event["event_type"],
                "outcome": {"status": event["outcome"]},
                "verdict": {"decision": event["decision"]},
            }
        )
        if result in ("asked", "unknown") and event["end"]:
            ran = "failed" if event["end"] == "failed" else "ran"
            result = "confirmed" if (result, ran) == ("asked", "ran") else ran
    names = ("event_id", "at", "session_id", "agent", "action_id", "tool", "effects")
    names += ("decision", "reason_code", "policy_ids")
    step = {**{name: event[name] for name in names}, "kind": kind, "result": result}
    if _went_through(event["event_type"], event["decision"]):
        step |= {"decision": None, "reason_code": None, "policy_ids": []}
    return step


def exported(event: dict[str, Any]) -> dict[str, Any]:
    """Return one event for the export of a person: what the story shows of it, and its IDs.

    Everything else stays out on purpose. Some of it, such as the ID of evidence, would say that
    somebody looks into an incident.
    """
    step = _step(_KINDS.get(event["event_type"], event["event_type"]), event)
    del step["asked"]
    return {
        "event_id": event["event_id"],
        "at": step.pop("at"),
        "received_at": event["received_at"],
        "session_id": (event["session"] or {}).get("id"),
        "device_id": event["actor"]["device_id"],
        "agent": (event["agent"] or {}).get("product"),
        **step,
    }


def _finish(step: dict[str, Any], event: dict[str, Any]) -> None:
    ran = _result(event)
    step["result"] = "confirmed" if step["result"] == "asked" and ran == "ran" else ran
    step["duration_ms"] = event["outcome"]["duration_ms"]
    step["effects"] = event["effects"] or step["effects"]  # of what really ran
    step["labels_added"] = sorted({*step["labels_added"], *event["labels_added"]})
    verdict = event["verdict"]
    if verdict is not None and not _went_through("action_finished", verdict["decision"]):
        step["answer"] = _answer(event)
        step["degraded"] = step["degraded"] or verdict["degraded"]
        step["policy_ids"] = list(dict.fromkeys([*step["policy_ids"], *verdict["policy_ids"]]))


def _answer(event: dict[str, Any]) -> str | None:
    """Say what happened to the answer of a tool on its way to the agent."""
    decision = (event["verdict"] or {}).get("decision")
    return {"deny": "held_back", "transform": "cleaned"}.get(decision)
