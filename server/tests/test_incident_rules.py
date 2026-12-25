"""Which events open an incident, and what the worker writes down about it."""

import asyncio
from datetime import timedelta
from types import SimpleNamespace

import pytest
from incident_tables import COMPANY, DEVICE, PRIYA, START, Tables
from test_sequences import PACK, PRIVATE, READ, RULES, SEND, STOPPED, Day

from pharos_server import evidence, incidents
from pharos_server.ids import new_id
from pharos_server.workers import sequences, store
from pharos_server.workers.sequences import check_events

TOUCH = {**STOPPED, "reason": "self_protection"}


def found(events):
    return [(one.rules, one.severity) for one in check_events(RULES, events)]


def report(minute, kind="edge_health", device=DEVICE):
    """What a device says about itself."""
    at = (START + timedelta(minutes=minute)).isoformat()
    return {
        "event_id": new_id("evt"), "event_type": kind, "occurred_at": at, "received_at": at,
        "device_sequence": minute, "session": None, "agent": None, "action_id": None,
        "actor": {"user_id": PRIYA, "device_id": device}, "effects": [], "labels": [],
        "labels_added": [], "verdict": None, "enforcement": None, "outcome": None,
    }  # fmt: skip


def health(minute, kind, dropped=0, **more):
    return {**report(minute, **more), "details": {"kind": kind, "events_dropped": dropped}}


def level(minute, change, now, connector="codex", **more):
    details = {"connector": connector, "change": change, "protection_level": now}
    return {**report(minute, "connector_changed", **more), "details": details}


# The rules


def test_three_tries_to_touch_pharos():
    day = Day().add(0, "a", READ, **TOUCH).add(1, "a", **TOUCH).add(2, "b", **TOUCH)
    day.add(3, "a", SEND, **STOPPED)
    assert day.found() == []
    day.add(600, "a", **TOUCH)
    assert found(day.events) == [(["tamper.repeated_tries@1"], "high")]
    assert Day().add(0, "a", **TOUCH).add(1, "a", **TOUCH).add(1441, "a", **TOUCH).found() == []
    # A sub-agent belongs to the task. The same action twice is one try.
    day = Day().add(0, "a", **TOUCH).add(1, "b", parent="a", **TOUCH).add(2, "a", **TOUCH)
    assert len(day.found()) == 1
    day = Day()
    for minute in range(3):
        day.add(minute, "a", action="act_1", **TOUCH)
    assert day.found() == []


def test_single_events():
    day = Day().add(0, "a", reason="policy_error", **STOPPED)
    assert found(day.events) == [(["gap.policy_error@1"], "medium")]
    day = Day().add(0, "a", SEND, enforcement="not_enforceable", decision="deny")
    assert found(day.events) == [(["gap.not_enforceable@1"], "high")]
    assert Day().add(0, "a", enforcement="downgraded", **STOPPED).found() == []
    assert Day().add(0, "a", kind="session_started").found() == []


def test_tries_inside_of_an_attack_are_the_same_incident():
    day = Day().add(0, "a", READ, added=PRIVATE).add(1, "a", PACK, labels=PRIVATE)
    for minute in range(2, 40):
        day.add(minute, "a", SEND, labels=PRIVATE, **STOPPED)
        day.add(minute, "a", **TOUCH)
        day.add(minute, "a", reason="policy_error", enforcement="not_enforceable", **STOPPED)
    names = ["gap.not_enforceable@1", "gap.policy_error@1", "leak.packed@1"]
    names += ["leak.repeated_tries@1", "tamper.repeated_tries@1"]
    assert found(day.events) == [(names, "high")]


def test_a_sub_agent_that_goes_on_belongs_to_the_same_incident():
    day = Day()
    for minute in range(3):
        day.add(minute, "a", **TOUCH)
    for minute in range(3, 6):
        day.add(minute, "b", SEND, parent="a", **STOPPED)
    (one,) = check_events(RULES, day.events)
    assert {*one.session_ids} == {"a", "b"}


def test_what_devices_report():
    other = new_id("dev")
    events = [
        health(0, "heartbeat"), health(1, "bundle_rejected"), health(2, "bundle_rejected"),
        health(3, "bundle_rejected", device=other), health(4, "buffer_full", 12),
        health(5, "local_error", 1), health(6, "local_error"),
    ]  # fmt: skip
    incidents = check_events(RULES, events)
    assert [(one.device_id, one.rules, len(one.event_ids)) for one in incidents] == [
        (DEVICE, ["gap.bundle_rejected@1"], 2),
        (DEVICE, ["gap.events_lost@1"], 2),
        (other, ["gap.bundle_rejected@1"], 1),
    ]
    assert {one.user_id for one in incidents} == {None} and incidents[0].session_ids == []


@pytest.mark.parametrize(
    ("before", "change", "now", "fell"),
    [
        ("protected", "level_changed", "partly_protected", True),
        ("protected", "level_changed", "monitor_only", True),
        ("partly_protected", "level_changed", "monitor_only", True),
        ("partly_protected", "level_changed", "protected", False),
        ("monitor_only", "level_changed", "partly_protected", False),
        ("protected", "removed", "monitor_only", True),
        ("monitor_only", "removed", "monitor_only", True),
        ("protected", "installed", "partly_protected", True),  # its note was deleted
        ("protected", "installed", "protected", False),
        # Nobody knows what was before, so the stricter answer counts.
        (None, "level_changed", "partly_protected", True),
        (None, "level_changed", "protected", False),
        (None, "installed", "monitor_only", False),
    ],
)
def test_which_levels_count_as_falling(before, change, now, fell):
    events = [level(0, "installed", before)] if before else []
    events += [level(0, "installed", "protected", "claude_code"), level(1, change, now)]
    assert len(check_events(RULES, events)) == fell


# The worker


@pytest.fixture
def tables(monkeypatch):
    made = Tables()
    monkeypatch.setattr(evidence, "want", made.want, raising=False)
    return made


def send(tables, events):
    """One batch, as the worker stores it."""
    at = START + timedelta(days=9)
    events = [
        {**one, "actor": {"user_id": PRIYA, "device_id": DEVICE},
         "received_at": at.isoformat(), "details": one.get("details")}
        for one in events
    ]  # fmt: skip
    batch = SimpleNamespace(tenant_id=COMPANY, events=events, received_at=at.isoformat())

    async def run():
        worker = store.Worker(tables, None, None)
        await worker._summarize([SimpleNamespace(tenant_id=COMPANY, events=machine)])
        await sequences.check(tables, RULES, [batch])

    machine = [one for one in events if one["session"] is None]
    asyncio.run(run())


def lines(tables):
    return [(kind, text, old, new) for _, kind, _, text, old, new, _ in tables.history]


def tries(count, start=0):
    day = Day()
    for minute in range(start, start + count):
        day.add(minute, "a", SEND, **STOPPED)
    return day.events


def test_a_new_incident_is_written_down_once(tables):
    events = tries(3)
    send(tables, events)
    (row,) = tables.incidents.values()
    assert (row["rules"], row["severity"]) == (["leak.repeated_tries@1"], "medium")
    assert lines(tables) == [("opened", None, None, "medium")]
    assert tables.news == [(row["incident_id"], "opened", "medium")]
    names = [one["event_id"] for one in events]
    assert tables.wanted == [(row["incident_id"], [(name, PRIYA, DEVICE) for name in names])]
    kept = (dict(row), list(tables.history), list(tables.news), list(tables.wanted))
    send(tables, events)
    send(tables, events[1:2])
    assert kept == (row, tables.history, tables.news, tables.wanted)


def test_growing_writes_history_and_only_worse_writes_news(tables):
    first = tries(3)
    send(tables, first)
    send(tables, tries(1, 5))
    assert lines(tables)[1:] == [("grew", "Added: 1 event", None, None)]
    assert [kind for _, kind, _ in tables.news] == ["opened"]
    day = Day().add(6, "a", PACK, labels=PRIVATE).add(7, "a", SEND, labels=PRIVATE, **STOPPED)
    send(tables, day.events)  # two rules find something in one batch
    assert lines(tables)[2:] == [
        ("grew", "Added: 2 events, the rule leak.packed@1", "medium", "high")
    ]
    assert [(kind, severity) for _, kind, severity in tables.news] == [
        ("opened", "medium"), ("worse", "high")
    ]  # fmt: skip
    assert len(tables.wanted) == 3 and len(tables.incidents) == 1


def close(tables):
    (row,) = tables.incidents.values()
    row |= {"status": "closed", "result": "mistake", "closed_at": START, "owner_id": "usr_x"}
    return row


def test_a_closed_incident_that_grows_is_new_again(tables):
    events = tries(3)
    send(tables, events)
    row = close(tables)
    send(tables, events)  # the same batch
    assert row["status"] == "closed" and len(tables.history) == 1
    send(tables, tries(1, 5))
    assert (row["status"], row["result"], row["closed_at"]) == ("new", None, None)
    assert row["owner_id"] == "usr_x"
    assert lines(tables)[1:] == [
        ("grew", "Added: 1 event", None, None), ("reopened", None, "closed", "new")
    ]  # fmt: skip
    assert [kind for _, kind, _ in tables.news] == ["opened", "reopened"]


def test_a_full_incident_does_not_fill_the_history(tables):
    send(tables, tries(199))
    (row,) = tables.incidents.values()
    for number in range(200, 204):
        send(tables, tries(1, number))
    assert len(row["event_ids"]) == 200
    assert row["last_at"] == START - timedelta(days=1) + timedelta(minutes=203)
    assert [one[:2] for one in lines(tables)] == [
        ("opened", None),
        ("grew", "Added: 1 event. It is full now, so it does not name what follows"),
    ]


# The first one: the clock of the device is behind, so the time lies inside of the old one.
@pytest.mark.parametrize("minutes", [(100, 101), (206, 207)])
def test_a_full_closed_incident_swallows_nothing(tables, minutes):
    old = tries(205)
    send(tables, old)
    row = close(tables)
    send(tables, old[:5])  # the same events again
    assert len(tables.incidents) == 1 and row["status"] == "closed"
    for minute in minutes:
        send(tables, tries(1, minute))
    assert row["status"] == "closed" and len(tables.incidents) == 2
    new = list(tables.incidents.values())[1]
    assert new["status"] == "new" and [kind for _, kind, _ in tables.news] == ["opened", "opened"]
    assert len({one for one in new["event_ids"] if one not in {*(e["event_id"] for e in old)}}) == 2


def test_a_full_closed_incident_of_a_device_swallows_nothing(tables):
    send(tables, [health(number, "bundle_rejected") for number in range(200)])
    row = close(tables) | {"result": "other"}
    late = health(5, "bundle_rejected")  # a clock that is behind
    for _ in range(2):
        send(tables, [late])
    assert len(tables.incidents) == 2 and row["status"] == "closed"
    assert list(tables.incidents.values())[1]["event_ids"] == [late["event_id"]]


def test_each_event_of_an_incident_has_its_session_there(tables):
    day = Day()
    for number in range(60):
        day.add(0, f"s{number}", kind="session_started", parent="s0" if number else None)
        for _ in range(3):
            day.add(number, f"s{number}", SEND, parent="s0" if number else None, **STOPPED)
    (one,) = check_events(RULES, day.events)
    assert len(one.session_ids) == 50 and len(one.event_ids) == 150
    known = {event["event_id"]: event["session"]["id"] for event in day.events}
    assert {known[name] for name in one.event_ids} <= {*one.session_ids}


def test_an_incident_of_a_device(tables):
    first = health(1, "bundle_rejected")
    send(tables, [first])
    send(tables, [first])
    (row,) = tables.incidents.values()
    assert (row["user_id"], row["device_id"]) == (None, DEVICE)
    assert lines(tables) == [("opened", None, None, "high")]
    send(tables, [health(2, "bundle_rejected"), health(3, "buffer_full", 7)])
    assert len(tables.incidents) == 2 and len(row["event_ids"]) == 2
    assert tables.wanted == []  # there is no content behind these events
    # While it is open, the same rule is added to it. After that it is a new one.
    row |= {"status": "closed", "result": "other", "closed_at": START}
    send(tables, [first])
    assert len(tables.incidents) == 2 and row["status"] == "closed"
    send(tables, [health(4, "bundle_rejected")])
    assert len(tables.incidents) == 3 and row["status"] == "closed"


def test_a_level_that_falls_is_seen_across_batches(tables):
    up = level(0, "installed", "protected")
    send(tables, [up])
    assert tables.incidents == {} and tables.levels[DEVICE, "codex"][0] == "protected"
    down, again = level(1, "level_changed", "partly_protected"), level(2, "removed", "monitor_only")
    send(tables, [down])
    (row,) = tables.incidents.values()
    assert row["rules"] == ["gap.connector_removed@1"] and row["severity"] == "medium"
    send(tables, [again])
    assert row["event_ids"] == [down["event_id"], again["event_id"]]
    history = list(tables.history)
    for old in ([up], [down], [again], [up, down, again]):
        send(tables, old)
    assert tables.history == history and len(tables.incidents) == 1


def test_a_level_that_rises_opens_nothing_when_it_comes_twice(tables):
    events = [level(0, "installed", "monitor_only"), level(1, "level_changed", "partly_protected")]
    events.append(level(2, "level_changed", "protected"))
    for _ in range(2):
        send(tables, events)
    assert tables.incidents == {}


def test_a_heartbeat_asks_nothing_about_devices(tables):
    send(tables, [health(1, "heartbeat")])
    assert sequences._LEVELS_NOW not in tables.asked
    assert any("DELETE FROM incidents" in one for one in tables.asked)
    assert "interval '1 year'" in incidents.FORGET
