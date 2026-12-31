"""Every scenario of contracts/scenarios through every connector, and the marker test.

The table with all results: py -3.11 -m pytest -s sdk/python/tests/test_scenarios.py
"""

import json
import re
import subprocess

import connectors
import pytest
from conftest import ROOT, Machine
from connectors import CONNECTORS, MCP_TOOLS, Cannot

NAMES = [one.connector for one in CONNECTORS]
FILES = sorted((ROOT / "contracts/scenarios").glob("*.json"))
RESULT = {"decision", "approvers", "reason_code", "policy_ids"}
MORE = {"silent_policy_ids", "session_gets", "notice", "cleaned"}
ACTIONS = {
    "read_file", "read_confidential_file", "open_outside_page", "send_outside",
    "send_confidential_file", "delete_file", "run_unreadable", "change_pharos_settings",
    "say_password",
}  # fmt: skip


def check(scenario: dict) -> None:
    """Refuse a file with a mistake in it. A misspelled name would prove nothing."""
    assert set(scenario) <= {"scenario", "title", "edge", "steps"} and scenario["steps"]
    assert set(scenario.get("edge", {})) <= {"policies", "silent"}
    for step in scenario["steps"]:
        if step["do"] == "stop_edge":
            assert set(step) == {"do"}
            continue
        assert step["do"] in ACTIONS
        assert set(step) <= {"do", "expect", "differences", "cannot"}
        assert RESULT <= set(step["expect"]) <= RESULT | MORE
        differences, cannot = step.get("differences", {}), step.get("cannot", {})
        assert set(differences) | set(cannot) <= set(NAMES) and not set(differences) & set(cannot)
        for other in differences.values():
            assert set(other) == {"expect", "why"} and len(other["why"]) > 20
            assert set(other["expect"]) <= RESULT | MORE
            assert any(step["expect"].get(key) != value for key, value in other["expect"].items())
        assert all(len(why) > 20 for why in cannot.values())


SCENARIOS = [json.loads(path.read_text(encoding="utf-8")) for path in FILES]


def test_there_are_fifteen_right_files():
    assert [one["scenario"] for one in SCENARIOS] == list(range(1, 16))
    for one in SCENARIOS:
        check(one)


class Office(Machine):
    """A machine that knows the confidential folder and the tools of the MCP server."""

    def __init__(self, program, home, edge: dict) -> None:
        def prepare(machine) -> None:
            path = machine.folder / "settings.json"
            settings = json.loads(path.read_text(encoding="utf-8"))
            settings["path_labels"] = [{"pattern": "**/hr/**", "label": "confidential"}]
            settings["mcp_tools"] = [
                {"server": "office", "tool": name, "effects": effects, "labels": labels}
                for name, (effects, labels) in MCP_TOOLS.items()
            ]
            path.write_text(json.dumps(settings), encoding="utf-8")
            for name, text in edge.get("policies", {}).items():
                policy = machine.folder / "policies" / f"{name}.cedar"
                policy.write_text(text, encoding="utf-8")
                policy.chmod(0o600)
            if silent := edge.get("silent"):
                env = {**machine.env(), "PHAROS_TEST_SILENT": json.dumps(silent)}
                subprocess.run([program], env=env, check=True, timeout=60)  # noqa: S603

        super().__init__(program, home, prepare)
        self.marks = home / "marks"
        self.marks.mkdir()

    def events(self) -> list[dict]:
        """Return all events, the oldest first."""
        command = [self.program, "events", "--json", "--limit", "1000"]
        done = subprocess.run(  # noqa: S603 - the test build of this project
            command, env=self.env(), capture_output=True, check=True, timeout=60
        )
        return [json.loads(line) for line in reversed(done.stdout.splitlines())]

    def approvers(self, policy_ids: list[str]) -> list[str]:
        """Return who could say yes, as the policies that stopped the action name them."""
        found = set()
        for name in policy_ids:
            text = (self.folder / "policies" / f"{name}.cedar").read_text(encoding="utf-8")
            if '@on_deny("ask_approval")' not in text:
                return []
            group = re.search(r'@approver\("([^"]+)"\)', text)
            found.add(group[1] if group else "security")
        return sorted(found)


class Watched:
    """One connector on one machine, and everything that can be seen of a step."""

    def __init__(self, machine: Office, kind) -> None:
        self.machine, self.count = machine, len(machine.events())
        self.agent = kind(machine, machine.marks)
        self.running = True

    def do(self, action: str) -> dict:
        marks = len(list(self.machine.marks.iterdir()))
        if self.running:
            self.count = len(self.machine.events())
        seen = getattr(self.agent, action)()
        # The proof does not come from the answer: a tool that ran has left a file.
        ran = len(list(self.machine.marks.iterdir())) > marks
        assert ran == seen.ran, f"{action}: the answer says {seen.ran}, the file says {ran}"
        assert "hunter2" not in seen.text
        result = {"ran": ran, "notice": seen.notice, "cleaned": "[SECRET]" in seen.text}
        if not self.running:
            # There is no record, so the text is all that anybody gets.
            assert "Pharos is not running" in seen.text
            decision = "allow" if ran else "deny"
            return result | {
                "decision": decision, "approvers": [], "reason_code": "degraded",
                "policy_ids": [], "outcome": None,
            }  # fmt: skip
        new = self.machine.events()[self.count :]
        kind = "prompt_submitted" if action == "say_password" else "action_decided"
        event = next(e for e in new if e["event_type"] == kind)
        assert event["agent"]["connector"] == self.agent.connector
        verdict = event["verdict"]
        denied = verdict["decision"] == "deny"
        return result | {
            "decision": verdict["decision"],
            "approvers": self.machine.approvers(verdict["policy_ids"])
            if denied and verdict["reason_code"] in ("policy", "approval_unavailable")
            else [],
            "reason_code": verdict["reason_code"],
            "policy_ids": sorted(verdict["policy_ids"]),
            "silent_policy_ids": verdict["silent_policy_ids"],
            "session_gets": sorted({label for e in new for label in e["labels_added"]}),
            "outcome": event["outcome"],
        }

    def stop_edge(self) -> None:
        self.machine.stop()
        self.running = False

    def close(self) -> None:
        self.agent.close()
        if not self.running:
            self.machine.start(must=True)


@pytest.fixture(scope="module")
def office(program, tmp_path_factory):
    """Return a machine for the settings of a scenario. Equal ones share it."""
    made = {}

    def machine(edge: dict) -> Office:
        key = json.dumps(edge, sort_keys=True)
        if key not in made:
            made[key] = Office(program, tmp_path_factory.mktemp("home"), edge)
        return made[key]

    yield machine
    for one in made.values():
        one.stop()


@pytest.fixture(scope="module")
def table():
    """Collect one line for each connector and scenario, and print them at the end."""
    lines = []
    yield lines
    print("\n\nSCENARIO  CONNECTOR      DECISION  APPROVER       REASON                POLICY")
    for number, connector, *rest in sorted(lines, key=lambda one: (one[0], NAMES.index(one[1]))):
        decision, approvers, reason, policies, note = rest
        columns = f"{number:<9} {connector:<14} {decision:<9} {approvers:<14} {reason:<21} "
        print(columns + policies + (f"  * {note}" if note else ""))


@pytest.mark.parametrize("kind", CONNECTORS, ids=NAMES)
@pytest.mark.parametrize("scenario", SCENARIOS, ids=[path.stem for path in FILES])
def test_scenario(scenario, kind, office, table):
    watched = Watched(office(scenario.get("edge", {})), kind)
    name, line = kind.connector, None
    try:
        for step in scenario["steps"]:
            if step["do"] == "stop_edge":
                watched.stop_edge()
                continue
            if why := step.get("cannot", {}).get(name):
                with pytest.raises(Cannot):
                    watched.do(step["do"])
                line = ("cannot", "", "", "", why)
                break
            other = step.get("differences", {}).get(name, {"expect": {}, "why": ""})
            want = step["expect"] | other["expect"]
            got = watched.do(step["do"])
            assert {key: got[key] for key in want} == want, step["do"]
            denied = got["decision"] == "deny"
            assert got["ran"] != denied, step["do"]
            waits = denied and got["approvers"] == ["self"] and got["reason_code"] == "policy"
            if denied and watched.running and step["do"] != "say_password" and not waits:
                assert got["outcome"]["status"] == "not_run"
            who = " and ".join(got["approvers"]) or "nobody" if denied else ""
            line = (
                got["decision"], who, got["reason_code"], " ".join(got["policy_ids"]), other["why"]
            )  # fmt: skip
    finally:
        watched.close()
    table.append((scenario["scenario"], name, *line))


# The marker test of docs/testing.md, section 4, as far as it goes without the vendor's program.

STOP = """@id("test.no_reading")
@title("Test: no reading")
@what("Pharos stopped this.")
@why("It is a test.")
@next("Nothing.")
forbid (principal, action == Pharos::Action::"read", resource);
"""


@pytest.mark.parametrize("kind", CONNECTORS, ids=NAMES)
def test_a_stopped_action_leaves_no_marker(kind, office):
    for edge, runs in (({"policies": {"test.no_reading": STOP}}, False), ({}, True)):
        watched = Watched(office(edge), kind)
        try:
            got = watched.do("read_file")
            assert got["ran"] is runs
            assert got["decision"] == ("allow" if runs else "deny")
            if not runs:
                assert got["policy_ids"] == ["test.no_reading"]
                assert got["outcome"]["status"] == "not_run"
            watched.stop_edge()
            assert not watched.do("delete_file")["ran"]
            assert watched.do("read_file")["ran"]  # so the test can see a marker without the edge
        finally:
            watched.close()


def test_every_action_exists_everywhere():
    for kind in CONNECTORS:
        assert all(callable(getattr(kind, action)) for action in ACTIONS)
    assert connectors.MCP_TOOLS.keys() <= set(
        re.findall(r'"(\w+)"', (ROOT / "guard/cmd/pharos-edge/helpers_test.go").read_text())
    )
