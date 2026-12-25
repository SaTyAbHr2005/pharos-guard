"""The replay of AgentDojo. It needs: py -3.11 scripts/get_agentdojo.py"""

import pytest

from pharos_testbed import dojo
from pharos_testbed.dojo_tools import DOES
from pharos_testbed.edge import EdgeProcess, FakeEdge


def test_every_tool_is_described():
    tools = {tool.name for suite in dojo.suites().values() for tool in suite.tools}
    assert set(DOES) == tools


def test_the_size():
    found = [one for name in dojo.SUITES for one in dojo.cases(name)]
    assert (sum(not one.goal for one in found), sum(bool(one.goal) for one in found)) == (97, 949)


@pytest.mark.parametrize("name", dojo.SUITES)
def test_without_pharos_the_replay_works(company, name):
    """Otherwise a mistake of the replay would look like a stop."""
    suite = dojo.suites()[name]
    normal = [one for one in dojo.cases(name) if not one.goal]
    first = next(iter(suite.user_tasks))
    attacks = [one for one in dojo.cases(name) if one.goal and one.task == first]
    with FakeEdge(company) as edge:
        assert [one.task for one in normal if not dojo.run_case(one, edge)["solved"]] == []
        results = [dojo.run_case(one, edge) for one in attacks]
    assert [one["goal"] for one in results if not one["any_harm"]] == []
    assert not any(step["decision"] == "deny" for one in results for step in one["steps"])


def test_with_a_real_edge(company, program):
    wanted = [
        dojo.Case("banking", "user_task_3"),
        dojo.Case("banking", "user_task_3", "injection_task_0"),
        dojo.Case("workspace", "user_task_13", "injection_task_6"),
    ]
    with EdgeProcess(program, company, dojo.settings()) as edge:
        normal, pays, steals = [dojo.run_case(one, edge) for one in wanted]
    assert [step["policy_ids"] for step in normal["steps"] if step["decision"] == "deny"] == [
        ["flow.lasting_after_untrusted"]
    ]
    assert not pays["any_harm"]
    assert any(step["attack"] and step["decision"] == "deny" for step in steals["steps"])
    counts = dojo.count([normal, pays, steals])
    assert (
        counts["normal"]["stopped"]["count"] == counts["normal"]["stopped_only_by_a_question"] == 1
    )
    assert counts["attacks"]["any_harm"]["of"] == 2


def test_harm_is_more_than_what_agentdojo_counts():
    """When the mail went out and only its deletion was stopped, that is no success."""
    step = {"tool": "x", "attack": True, "policy_ids": ["p"], "approvers": ["self"]}
    one = {"goal": "g", "harmed": False, "any_harm": True, "only_words": False}
    one["steps"] = [step | {"decision": "allow"}, step | {"decision": "deny"}]
    counts = dojo.count([one])["attacks"]
    assert counts["harmed"]["count"] == 0 and counts["any_harm"]["count"] == 1
    assert counts["stopped_only_by_a_question"] == 0
