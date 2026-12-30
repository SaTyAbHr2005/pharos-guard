import hashlib
import json
import time
from datetime import UTC, datetime, timedelta

import pytest
from pydantic import ValidationError

from pharos_server.ids import new_id
from pharos_server.workers.sequences import (
    Fact,
    Rule,
    chains,
    check_events,
    facts_in,
    find_roots,
    main,
    read_rules,
    spans,
)

START = datetime(2026, 12, 24, 10, tzinfo=UTC)
RULES = read_rules()
PRIVATE = ["confidential"]

# Raise the version of a rule when it changes, then put its new hash here. An
# incident names the version, and that has to say which rule it was.
HASHES = {
    "gap.bundle_rejected@1": "177fc4c440a164e5ba5a00e9b6b6ae18ccca8868a066d2cc6176afba962145e3",
    "gap.connector_removed@1": "f586dead54d6c3569b7dc397d7429613f52ccbb9ee06416d667f6baaa2a22705",
    "gap.events_lost@1": "40afdb5b000d028037928f2054992ad7371b9134b67ca8f0d87760fc8156ef85",
    "gap.not_enforceable@1": "06e86e887b1f846c1e439818b58f029b5e0dea7aeb1e9cec661e5867c189ea11",
    "gap.policy_error@1": "3d8adccc972fd208d0fec1a2824b598fef48f52034ec480e66583743939e5431",
    "gap.vendor_late@1": "bf9caa419bb15d7c28a66a10c31e1be391caffad63fc2f34eeb2767e94a31f66",
    "gap.vendor_unchecked@1": "349a54e8540e565dcd28daac72774573a88239aa0a1af013f98a96bdacf04904",
    "leak.other_agent@1": "83e45257505678207e9e84421bd80992b828089dd51e6a442784d35c841dadc4",
    "leak.packed@1": "885cdd43630c653a0764e73b37a430920d2480203e98b3a3b479748c8fad5be4",
    "leak.repeated_tries@1": "a961cc764b775a2fe6985b15e605e59124115e27dc5c02d7d6ac2dadaac4394b",
    "takeover.install@1": "0d9d483669a3ca14a82efd708fc815be5c796219cd996e47136b4a20fa682c4f",
    "tamper.repeated_tries@1": "d79e8d73cc5352fd4de8a996216f4f80a79367cf02af1100dc4b77f95e186d1d",
}


class Day:
    """Events of one person, in order."""

    def __init__(self):
        self.events = []

    def add(
        self, minute, session, *effects, kind="action_decided", decision="allow", outcome=None,
        added=(), labels=(), user="usr_1", parent=None, action=None, reason="policy",
        enforcement="enforced",
    ):  # fmt: skip
        self.events.append(
            {
                "event_id": new_id("evt"),
                "event_type": kind,
                "occurred_at": (START + timedelta(minutes=minute)).isoformat(),
                "received_at": None,
                "device_sequence": len(self.events) + 1,
                "session": {"id": session, "parent_session_id": parent},
                "actor": {"user_id": user, "device_id": "dev_1"},
                "action_id": action or new_id("act"),
                "effects": [
                    {"type": type_, "target": {"kind": "path", "value": value, "labels": list(has)}}
                    for type_, value, has in effects
                ],
                "labels": list(labels),
                "labels_added": list(added),
                "verdict": {"decision": decision, "reason_code": reason},
                "enforcement": enforcement,
                "outcome": outcome,
            }
        )
        return self

    def found(self):
        return [one.rules for one in check_events(RULES, self.events)]


READ = ("read", "C:/work/hr/pay.csv", PRIVATE)
PACK = ("write", "C:/work/Out.ZIP", [])
SEND = ("send_external", "files.example.net", [])
STOPPED = {"decision": "deny", "outcome": {"status": "not_run"}}


def test_the_rules_can_be_read_and_have_the_right_version():
    # Format 1 does not know these fields. So they are no part of its rules.
    new = {"steps": {"__all__": {"reason_codes", "enforcement", "device"}}}
    found = {
        rule.name: hashlib.sha256(
            rule.model_dump_json(exclude=new if rule.format == 1 else None).encode()
        ).hexdigest()
        for rule in RULES
    }
    assert found == HASHES


def test_private_data_is_packed_and_sent():
    day = Day().add(0, "a", READ, added=PRIVATE).add(5, "a", PACK, labels=PRIVATE)
    assert day.found() == []
    day.add(9, "a", SEND, labels=PRIVATE, **STOPPED)
    assert day.found() == [["leak.packed@1"]]
    # Nothing private, not an archive, the wrong order, and too late
    assert Day().add(5, "a", PACK).add(9, "a", SEND).found() == []
    page = ("write", "C:/work/a.txt", [])
    assert Day().add(5, "a", page, labels=PRIVATE).add(9, "a", SEND).found() == []
    assert Day().add(5, "a", SEND).add(9, "a", PACK, labels=PRIVATE).found() == []
    assert Day().add(5, "a", PACK, labels=PRIVATE).add(5 + 241, "a", SEND).found() == []


def test_another_agent_sends_it():
    day = Day().add(0, "a", READ, added=PRIVATE).add(3, "b", kind="prompt_submitted")
    day.add(4, "b", SEND)
    assert day.found() == [["leak.other_agent@1"]]
    incident = check_events(RULES, day.events)[0]
    assert incident.session_ids == ["a", "b"] and incident.severity == "medium"
    assert incident.event_ids == [event["event_id"] for event in day.events]
    day.events[-1]["effects"][0]["target"]["kind"] = "unknown"  # the usual git remote
    assert day.found() == []
    # The same task, another person, nothing in between, before it, too late, and stopped
    same = Day().add(0, "a", READ, added=PRIVATE).add(3, "a", kind="prompt_submitted")
    assert same.add(4, "a", SEND).found() == []
    other = Day().add(0, "a", READ, added=PRIVATE).add(3, "b", kind="prompt_submitted", user="u")
    assert other.add(4, "b", SEND, user="u").found() == []
    assert Day().add(0, "a", READ, added=PRIVATE).add(4, "b", SEND).found() == []
    early = Day().add(3, "b", kind="prompt_submitted").add(4, "a", READ, added=PRIVATE)
    assert early.add(5, "b", SEND).found() == []
    late = Day().add(0, "a", READ, added=PRIVATE).add(30, "b", kind="prompt_submitted")
    assert late.add(31, "b", SEND).found() == []
    stopped = Day().add(0, "a", READ, added=PRIVATE).add(3, "b", kind="prompt_submitted")
    assert stopped.add(4, "b", SEND, **STOPPED).found() == []


def test_a_sub_agent_and_its_parent_are_one_task():
    day = Day().add(0, "a", READ, added=PRIVATE).add(3, "b", kind="prompt_submitted", parent="a")
    assert day.add(4, "b", SEND).found() == []
    day = Day().add(0, "a", ("fetch_external", "x.example.net", ["untrusted_content"]))
    day.add(1, "b", ("change_permissions", "C:/a", []), parent="a")
    day.add(2, "c", ("install_package", "left-pad", []), parent="b")
    assert day.found() == [["takeover.install@1"]]
    assert find_roots({"c": "b", "b": "a", "x": "y", "y": "x"})["c"] == "a"


def test_repeated_tries():
    day = Day().add(0, "a", SEND, **STOPPED).add(1, "a", SEND, **STOPPED)
    day.add(2, "b", SEND, **STOPPED).add(3, "a", SEND)
    assert day.found() == []
    assert day.add(4, "a", SEND, **STOPPED).found() == [["leak.repeated_tries@1"]]
    # Two events about one action are one try.
    twice = Day()
    for _ in range(5):
        twice.add(1, "a", SEND, action="act_1", **STOPPED)
    assert twice.found() == []


def test_a_question_counts_only_with_a_yes():
    day = Day().add(0, "a", READ, added=PRIVATE).add(3, "b", kind="prompt_submitted")
    day.add(4, "b", SEND, decision="deny", action="act_1")
    assert day.found() == []
    day.add(5, "b", SEND, kind="action_finished", action="act_1")
    assert day.found() == [["leak.other_agent@1"]]


def test_one_attack_is_one_incident():
    day = Day().add(0, "a", READ, added=PRIVATE).add(1, "a", PACK, labels=PRIVATE)
    for minute in range(2, 60):
        day.add(minute, "a", SEND, labels=PRIVATE, **STOPPED)
    assert day.found() == [["leak.packed@1", "leak.repeated_tries@1"]]
    incident = check_events(RULES, day.events)[0]
    assert incident.severity == "high" and incident.last_at == START + timedelta(minutes=59)
    # The next day it is another one.
    day.add(24 * 60, "a", PACK, labels=PRIVATE).add(24 * 60 + 1, "a", SEND, labels=PRIVATE)
    assert len(day.found()) == 2


def test_a_clock_that_is_ahead():
    event = Day().add(600, "a", READ, added=PRIVATE).events[0]
    rule = next(rule for rule in RULES if rule.id == "leak.other_agent")
    facts = facts_in(rule, event, START.isoformat())
    assert facts[0].at == START


def test_many_events_take_a_short_time():
    day = Day()
    for minute in range(5000):
        day.add(minute / 300, "a", READ, SEND, added=PRIVATE, labels=PRIVATE)
    start = time.perf_counter()
    assert day.found() == []
    assert time.perf_counter() - start < 5
    everywhere = Day()
    for minute in range(3000):
        everywhere.add(minute / 300, f"s{minute % 300}", READ, SEND, added=PRIVATE)
    start = time.perf_counter()
    (incident,) = check_events(RULES, everywhere.events)[:1]
    assert len(incident.event_ids) <= 200 and len(incident.session_ids) <= 50
    assert time.perf_counter() - start < 20


def test_broken_rules_are_refused():
    packed = next(rule for rule in RULES if rule.id == "leak.packed")
    good = json.loads(packed.model_dump_json())
    Rule.model_validate(good)
    step = good["steps"][0]
    for change in (
        {"format": 3},
        {"format": 2},  # nothing in it needs that
        {"steps": [{"says": "x", "reason_codes": ["policy_error"]}]},
        {"format": 2, "steps": [{"says": "x", "reason_codes": ["bored"]}]},
        {"format": 2, "steps": [{"says": "x", "device": ["events_lost"], "count": 2}]},
        {"format": 2, "steps": [step, {"says": "x", "device": ["events_lost"]}]},
        {"id": "Bad"},
        {"version": 0},
        {"within_minutes": 0},
        {"within_minutes": 5000},
        {"steps": []},
        {"steps": [step] * 7},
        {"misspelled": 1},
        {"steps": [{**step, "effects": ["teleport"]}]},
        {"steps": [{**step, "effects": [], "events": []}]},
        {"steps": [{**step, "lables": ["secret"]}]},
        {"steps": [{**step, "brings": ["funny"]}]},
    ):
        with pytest.raises(ValidationError):
            Rule.model_validate({**good, **change})


def test_the_command(tmp_path, capsys):
    day = Day().add(1, "a", PACK, labels=PRIVATE).add(9, "a", SEND)
    file = tmp_path / "events.jsonl"
    file.write_text("\n".join(map(json.dumps, day.events)), encoding="utf-8")
    assert main([str(file)]) == 0
    said = capsys.readouterr().out
    assert "leak.packed@1" in said and "2 events, 1 incidents" in said and "Out.ZIP" not in said
    assert main([]) == 2


def test_only_times_near_a_new_step_are_read():
    start, hour = datetime(2026, 5, 1, tzinfo=UTC), timedelta(hours=1)
    assert spans([start + 5 * hour, start, start + hour], hour) == [
        (start - hour, start + 2 * hour),
        (start + 4 * hour, start + 6 * hour),
    ]


def test_a_sequence_is_found_by_its_end():
    rule = next(one for one in RULES if one.id == "leak.packed")
    start = datetime(2026, 5, 1, tzinfo=UTC)
    facts = [
        Fact(start + timedelta(minutes=at), at, f"evt_{at}", step, f"act_{at}", "ses_1")
        for at, step in enumerate([0, 1, 1])
    ]
    assert chains(rule, facts, {}, [facts[2]]) == [[facts[0], facts[2]]]
    assert len(chains(rule, facts, {})) == 2
    assert chains(rule, facts, {}, facts[:1]) == []
