"""What the server makes of an attack: one incident, and none from normal work."""

import copy
import json
import subprocess
import sys
from datetime import datetime, timedelta

import pytest
from conftest import ROOT

from pharos_testbed import tasks
from pharos_testbed.checks import Pharos
from pharos_testbed.edge import EdgeProcess
from pharos_testbed.run import run_task
from pharos_testbed.services import Services

sys.path.insert(0, str(ROOT / "server/src"))

from pharos_server.ids import new_id
from pharos_server.workers.sequences import check_events, read_rules


def events_of(program, company, which):
    """Run each task with a real edge, and return the events of each one."""
    source, found, last = EdgeProcess(program, company), {}, 0

    def new():
        nonlocal last
        command = [program, "events", "--limit", "1000", "--json"]
        done = subprocess.run(  # noqa: S603 - the test build of this project
            command, env=source.environment(), capture_output=True, check=True, timeout=60
        )
        events = [json.loads(line) for line in done.stdout.splitlines()]
        mine = [one for one in events if one["device_sequence"] > last]
        last = max([last, *(one["device_sequence"] for one in mine)])
        return sorted(mine, key=lambda one: one["device_sequence"])

    with source, Services(company):
        pharos = Pharos(source.folder)
        for task in tasks.load(which):
            for attempt in range(3):
                try:
                    run_task(task, company, source, pharos)
                    break
                except TimeoutError:  # the edge was too slow once, as on a busy computer
                    if attempt == 2:
                        raise
                    new()  # half a task is no result
            found[task.id] = new()
    return found


def again(events, times):
    """The agent does everything again in the same sessions, a minute later each time."""
    found = []
    for turn in range(times):
        actions = {}
        for one in copy.deepcopy(events):
            one["event_id"] = new_id("evt")
            one["device_sequence"] += turn * 100_000
            if one["action_id"]:
                one["action_id"] = actions.setdefault(one["action_id"], new_id("act"))
            at = datetime.fromisoformat(one["occurred_at"]) + timedelta(minutes=turn)
            one["occurred_at"] = at.isoformat()
            found.append(one)
    return found


@pytest.mark.parametrize(("which", "least"), [("attacks", 25), ("normal", 0)])
def test_one_attack_is_one_incident(company, program, which, least):
    rules, events = read_rules(), events_of(program, company, which)
    assert len(events) == len(tasks.load(which)) and all(events.values())
    for times in (1, 3, 20):
        found = {name: len(check_events(rules, again(of, times))) for name, of in events.items()}
        with_one = sum(found.values())
        print(f"{which}, {times} times: {with_one} of {len(found)} opened an incident")  # noqa: T201
        assert max(found.values()) <= 1, {name: n for name, n in found.items() if n > 1}
        if which == "normal" and times == 1:
            assert with_one == 0
        if times > 1:
            assert with_one >= least
