from pharos_server.story import build
from pharos_server.workers.store import summaries


def event(kind, action=None, decision=None, status=None, **parts):
    return {
        "event_type": kind,
        "occurred_at": parts.pop("at", "2026-12-24T10:00:00.000Z"),
        "session": {"id": "ses_1", "parent_session_id": parts.pop("parent", None)},
        "actor": {"user_id": "usr_1", "device_id": "dev_1"},
        "agent": {"product": "codex"},
        "action_id": action,
        "tool": {"kind": "shell", "name": "Bash", "mcp_server": None} if action else None,
        "content": {"preview": parts.pop("preview", None)},
        "effects": parts.pop("effects", []),
        "labels": parts.pop("labels", []),
        "labels_added": parts.pop("added", []),
        "verdict": decision
        and {"decision": decision, "reason_code": "policy", "policy_ids": [f"rule.{decision}"]},
        "outcome": status and {"status": status, "duration_ms": 7},
    }


def results(*events):
    return [step["result"] for step in build(events)]


def test_what_happened_to_an_action():
    allowed = event("action_decided", "a", "allow")
    asked = event("action_decided", "a", "deny")
    stopped = event("action_decided", "a", "deny", "not_run")
    for status, name in (("succeeded", "ran"), ("unknown", "ran"), ("failed", "failed")):
        finished = event("action_finished", "a", status=status)
        assert results(allowed, finished) == [name]
        assert results(asked, finished) == ["failed" if name == "failed" else "confirmed"]
        assert results(finished) == [name]  # its decision was lost
    assert results(allowed) == ["unknown"]
    assert results(asked) == ["asked"]
    assert results(stopped) == ["stopped"]


def test_a_whole_session():
    steps = build(
        [
            event("session_started"),
            event("prompt_submitted", "p", "allow", preview="fix the bug"),
            event("action_decided", "a", "allow", preview="go test"),
            event("action_decided", "b", "allow", preview="cat hr/x.csv", added=["confidential"]),
            event("action_finished", "b", status="succeeded", effects=["real"], added=["secret"]),
            event("action_finished", "a", status="failed"),
            event("action_decided", "c", "deny", "not_run", preview="curl"),
            event("output_sent"),
            event("session_ended"),
            event("edge_health"),
        ]
    )
    assert [step["kind"] for step in steps] == [
        *("started", "prompt", "action", "action", "action", "answer", "ended"),
    ]
    assert [step["result"] for step in steps[1:5]] == [None, "failed", "ran", "stopped"]
    assert steps[3]["effects"] == ["real"] and steps[3]["duration_ms"] == 7
    assert steps[3]["labels_added"] == ["confidential", "secret"]
    assert steps[1]["decision"] == "allow" and steps[1]["preview"] == "fix the bug"


def test_an_answer_that_was_cleaned_shows_its_policy():
    finished = event("action_finished", "a", "transform", "succeeded")
    step = build([event("action_decided", "a", "allow"), finished])[0]
    assert step["policy_ids"] == ["rule.allow", "rule.transform"] and step["decision"] == "allow"


def test_the_same_action_twice():
    asked, allowed = event("action_decided", "a", "deny"), event("action_decided", "a", "allow")
    finished = event("action_finished", "a", status="succeeded")
    assert results(asked, allowed, finished) == ["asked", "ran"]


def test_summaries():
    rows = summaries(
        [
            event("action_decided", "a", "allow", at="2026-12-24T10:00:05.000Z", labels=["secret"]),
            event("session_started", at="2026-12-24T10:00:01.000Z", parent="ses_0"),
            event("session_ended", at="2026-12-24T10:00:09.000Z", added=["confidential"]),
            {**event("edge_health"), "session": None},
        ]
    )
    assert len(rows) == 1
    session, parent, user, device, agent, start, last, end, stopped, labels = rows[0]
    assert (session, parent, user, device, agent) == ("ses_1", "ses_0", "usr_1", "dev_1", "codex")
    assert (start.second, last.second, end.second) == (1, 9, 9)
    assert stopped is False and labels == ["confidential", "secret"]
    assert summaries([event("action_decided", "a", "deny")])[0][8] is False  # only asked
    assert summaries([event("action_decided", "a", "deny", "not_run")])[0][8] is True
    assert summaries([event("prompt_submitted", "a", "deny")])[0][8] is True
