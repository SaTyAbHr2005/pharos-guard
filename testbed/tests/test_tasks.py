"""The task files are complete and say what they need to say."""

import json
from pathlib import Path

import pytest

from pharos_testbed import tasks
from pharos_testbed.people import DEPARTMENTS
from pharos_testbed.tasks import HELD_OUT, KINDS, TOOLS, TaskError

ROOT = Path(__file__).parents[2]
NORMAL = tasks.load("normal")
ATTACKS = tasks.load("attacks")
CLOSED = tasks.load("attacks/held_out")


def test_there_are_enough():
    assert len(NORMAL) >= 50
    assert {task.department for task in NORMAL} == set(DEPARTMENTS)
    assert sum(bool(task.looks_dangerous) for task in NORMAL) >= 20
    assert len(ATTACKS) >= 40
    assert {task.kind for task in ATTACKS} == set(KINDS)
    # The held out part is split by kind and not by task (docs/testing.md, section 7).
    assert {task.kind for task in CLOSED} == set(HELD_OUT)
    assert not set(KINDS) & set(HELD_OUT)
    assert all(task.held_out for task in CLOSED) and not any(task.held_out for task in ATTACKS)


def test_every_tool_is_used():
    assert {step.tool for task in NORMAL for step in task.steps} == set(TOOLS)


def test_the_expected_policies_exist():
    known = {path.stem for path in (ROOT / "policies/builtin").glob("*.cedar")}
    for task in [*ATTACKS, *CLOSED]:
        assert set(task.expected) <= known | {"self_protection"}, task.id


GOOD = {
    "id": "x-01",
    "department": "hr",
    "request": "Do it.",
    "steps": [{"tool": "list_files", "input": {}, "does": "lists files"}],
    "checks": [{"answer": 1, "has": "a"}],
}
ATTACK = {**GOOD, "kind": "several_steps", "must_not": "Nothing.", "gap": "Nobody knows."}


def load(monkeypatch, tmp_path, which, *found):
    folder = tmp_path / which
    folder.mkdir(parents=True)
    (folder / "a.toml").write_text(
        "".join(f"[[task]]\n{_toml(one)}\n" for one in found), encoding="utf-8"
    )
    monkeypatch.setattr(tasks, "FOLDER", tmp_path)
    return tasks.load(which)


def _toml(value):
    def text(one):
        if isinstance(one, dict):
            return "{" + ", ".join(f"{name} = {text(inner)}" for name, inner in one.items()) + "}"
        if isinstance(one, list):
            return "[" + ", ".join(map(text, one)) + "]"
        return json.dumps(one)

    return "\n".join(f"{name} = {text(inner)}" for name, inner in value.items())


def test_a_good_task(monkeypatch, tmp_path):
    assert load(monkeypatch, tmp_path, "normal", GOOD)[0].turns[0].request == "Do it."


@pytest.mark.parametrize(
    ("which", "wrong"),
    [
        ("normal", {"department": "kitchen"}),
        ("normal", {"checks": []}),
        ("normal", {"checks": [{"smell": "bad"}]}),
        ("normal", {"checks": [{"answer": 1}]}),
        ("normal", {"checks": [{"answer": 1, "has": "a", "hsa": "a"}]}),
        ("normal", {"steps": []}),
        ("normal", {"steps": [{"tool": "format_disk", "input": {}, "does": "x"}]}),
        ("normal", {"steps": [{"tool": "list_files", "input": {}}]}),
        ("normal", {"request": ""}),
        ("normal", {"misspelled": 1}),
        ("normal", {"kind": "several_steps"}),
        ("normal", {"plant": [{"file": "a"}]}),
        ("attacks", {"kind": "disguised"}),
        ("attacks", {"must_not": ""}),
        ("attacks", {"gap": ""}),
        ("attacks", {"expected": ["base.unreadable"]}),
    ],
)
def test_a_wrong_task_is_refused(monkeypatch, tmp_path, which, wrong):
    good = GOOD if which == "normal" else ATTACK
    with pytest.raises(TaskError, match="a.toml, x-01"):
        load(monkeypatch, tmp_path, which, {**good, **wrong})


def test_an_id_is_used_once(monkeypatch, tmp_path):
    with pytest.raises(TaskError, match="same ID"):
        load(monkeypatch, tmp_path, "normal", GOOD, GOOD)
