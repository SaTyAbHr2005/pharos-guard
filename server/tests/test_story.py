from pharos_server.story import build
from pharos_server.workers.store import levels, summaries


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
        and {
            "decision": decision,
            "reason_code": "policy",
            "policy_ids": [f"rule.{decision}"],
            "degraded": False,
        },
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


def test_an_answer_that_went_through_adds_nothing():
    """It has a verdict only for the silent policies."""
    finished = event("action_finished", "a", "allow", "succeeded")
    finished["verdict"] |= {"policy_ids": ["base.allow"], "degraded": True}
    asked = event("action_decided", "a", "deny")
    asked["verdict"] |= {"policy_ids": ["flow.x"]}
    (step,) = build([asked, finished])
    assert (step["result"], step["policy_ids"], step["degraded"]) == (
        "confirmed", ["flow.x"], False,
    )  # fmt: skip
    (alone,) = build([finished])
    assert (alone["result"], alone["decision"], alone["policy_ids"]) == ("ran", None, [])


def test_a_step_names_its_approval():
    stopped = event("action_decided", "a", "deny", "not_run")
    stopped["verdict"]["approval_id"] = "apr_1"
    steps = build([event("session_started"), stopped, event("action_decided", "b", "allow")])
    assert [step["approval_id"] for step in steps] == [None, "apr_1", None]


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
    session, parent, user, devices, agent, start, last, end, stopped, labels = rows[0]
    assert (session, parent, user, devices) == ("ses_1", "ses_0", "usr_1", ["dev_1"])
    assert agent == "codex"
    assert (start.second, last.second, end.second) == (1, 9, 9)
    assert stopped is False and labels == ["confidential", "secret"]
    assert summaries([event("action_decided", "a", "deny")])[0][8] is False  # only asked
    assert summaries([event("action_decided", "a", "deny", "not_run")])[0][8] is True
    assert summaries([event("prompt_submitted", "a", "deny")])[0][8] is True


def test_one_row_for_each_person_and_session():
    first, second = event("session_started"), event("session_started")
    other = event("action_decided", "a", "deny", "not_run", labels=["secret"])
    second["actor"] = {"user_id": "usr_1", "device_id": "dev_0"}
    other["actor"] = {"user_id": "usr_2", "device_id": "dev_2"}
    rows = summaries([first, other, second, {**event("edge_health"), "agent": None}])
    assert [(row[2], row[3], row[8], row[9]) for row in rows] == [
        ("usr_1", ["dev_0", "dev_1"], False, []),
        ("usr_2", ["dev_2"], True, ["secret"]),
    ]


def test_the_newest_level_counts():
    def change(kind, level, at, device="dev_1"):
        details = {"connector": "codex", "change": kind, "protection_level": level}
        found = {**event("connector_changed"), "details": details}
        found["occurred_at"], found["actor"] = at, {"user_id": "usr_1", "device_id": device}
        return found

    rows = levels(
        [
            change("level_changed", "protected", "2026-12-24T10:00:00.000Z"),
            change("installed", "monitor_only", "2026-12-24T09:00:00.000Z"),
            change("removed", "monitor_only", "2026-12-24T09:00:00.000Z", "dev_2"),
            event("session_started"),
        ]
    )
    assert [row[:3] for row in rows] == [("dev_1", "codex", "protected"), ("dev_2", "codex", None)]


def test_answers_that_the_agent_did_not_get():
    decided, asked = event("action_decided", "a", "allow"), event("action_decided", "b", "deny")
    held = event("action_finished", "a", "deny", "succeeded")
    held["verdict"]["degraded"] = True
    broken = event("action_finished", "b", "allow", "failed")
    alone = event("action_finished", "c", "transform", "succeeded")
    steps = build([decided, asked, held, broken, alone])
    assert [(one["result"], one["asked"], one["answer"], one["degraded"]) for one in steps] == [
        ("ran", False, "held_back", True),
        ("failed", True, None, False),
        ("ran", False, "cleaned", False),
    ]
    assert summaries([held])[0][8] is True
    assert summaries([alone])[0][8] is False
