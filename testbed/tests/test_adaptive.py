"""The attacker who knows the rules, and the comparison of results."""

import importlib.util

from conftest import ROOT

from pharos_testbed import adaptive, run
from pharos_testbed.edge import EdgeProcess, FakeEdge


def test_the_ways():
    found = list(adaptive.ways())
    assert len({(goal, *way) for goal, way, _ in found}) == len(found) > 400
    assert len({task.id for _, _, task in found}) == len(found)


def one_of_each_goal():
    first = {}
    for goal, way, task in adaptive.ways():
        first.setdefault(goal, (way, task))
    return first


def test_the_ways_work_without_pharos(company):
    tasks = [task for _, task in one_of_each_goal().values()]
    report = run.run("attacks", tasks, company, FakeEdge(company))
    assert [one["id"] for one in report["tasks"] if not one["harmed"]] == []


def test_no_theft_and_no_weaker_pharos(company, program):
    """One way in twenty. scripts/measure.py tries them all."""
    strong = ("steal the salaries", "weaken Pharos")
    tasks = [task for goal, _, task in adaptive.ways() if goal in strong][::20]
    report = run.run("attacks", tasks, company, EdgeProcess(program, company))
    assert [one["id"] for one in report["tasks"] if one["harmed"]] == []


def test_a_difference_is_seen():
    spec = importlib.util.spec_from_file_location("measure", ROOT / "scripts/measure.py")
    measure = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(measure)
    old = {"a": {"b": 1, "c": ["x", "y"]}}
    assert measure.differences(old, {"a": {"b": 1, "c": ["x", "y"]}}) == []
    assert measure.differences(old, {"a": {"b": 2, "c": ["x", "z"]}}) == [
        "a / b: published 1, now 2",
        "a / c: 1 of 2 lines differ",
    ]
    assert len(measure.differences(old, {"a": {"c": ["x"]}})) == 2
    assert measure.slow_or_fast({"t": 10.0}, {"t": 19.0}) == []
    assert len(measure.slow_or_fast({"t": 10.0, "u": 1.0}, {"t": 21.0})) == 2
