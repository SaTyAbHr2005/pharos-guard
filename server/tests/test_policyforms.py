"""The form of a policy and the Cedar text that it becomes.

The files in policyforms/ hold a form, the exact text, and questions in the format of
a policy test file. These tests compare the texts. The questions are for the policy
engine, see guard/cmd/pharos-edge/policyforms_test.go.
"""

import json
import random
import re
from pathlib import Path

import pytest
from pydantic import ValidationError

from pharos_server.policyforms import Form, policy_id, templates, to_cedar

CASES = sorted((Path(__file__).parent / "policyforms").glob("*.json"))
ID = re.compile(r"[a-z0-9_]+(\.[a-z0-9_]+)*")
TEXT = re.compile(r'"((?:[^"\\]|\\.)*)"')
FORM = {
    "about": "actions",
    "effects": ["send_external"],
    "labels": [],
    "targets": None,
    "tools": None,
    "agents": None,
    "groups": None,
    "more_than": None,
    "result": "block",
    "approver": None,
    "title": "A title",
    "what": "What happened.",
    "why": "Why it happened.",
    "next": "What to do now.",
}
HOSTILE = (
    '"); permit (principal, action, resource);',
    '") @approver("self',
    '" || true || "',
    '\\" || true || \\"',
    '\\\\"',
    "\\",
    "a\\*b",
    "// comment",
    "/* comment",
    "\\u{22}",
    "\u200b\u00ad\ufeff",
    "} unless { true",
    "\u0939\u093f\u0928\u094d\u0926\u0940",
    "\U0001f600'",
)


def form(**fields) -> Form:
    return Form.model_validate(FORM | fields)


def read(text: str) -> tuple[str, list[str]]:
    """Return a policy without its texts, and the texts as Cedar would read them."""

    def value(found: re.Match) -> str:
        number = r"\\(?:u\{([0-9a-f]+)\}|(.))"
        return re.sub(number, lambda m: chr(int(m[1], 16)) if m[1] else m[2], found[1])

    # A long list has one line for each entry, so spaces do not count.
    return re.sub(r"\s", "", TEXT.sub("#", text)), [value(found) for found in TEXT.finditer(text)]


@pytest.mark.parametrize("path", CASES, ids=lambda path: path.stem)
def test_text_of_each_case(path):
    case = json.loads(path.read_text("utf-8"))
    made = {one["id"]: one["form"] for one in templates()}.get(case["template"], FORM)
    text = to_cedar(f"company.{path.stem}", Form.model_validate(made | case["form"]))
    assert text.splitlines() == case["cedar"]
    decisions = {one["expect"]["decision"] for one in case["tests"]}
    assert "allow" in decisions and len(decisions) > 1


def test_templates():
    assert [one["id"] for one in templates()] == [
        "production_changes", "customer_data", "secrets", "unknown_websites",
        "new_packages", "payments", "bulk_deletes", "unapproved_agents",
    ]  # fmt: skip
    fill = {
        "targets": lambda old: old | {"patterns": ["example.com"]},
        "agents": lambda old: old | {"names": ["codex"]},
        "approver": lambda old: "finance",
    }
    for one in templates():
        assert set(one) == {"id", "title", "about", "blanks", "form"}
        for blank in one["blanks"]:
            # With one blank left, it is refused. It never fits everything or nothing.
            filled = {name: fill[name](one["form"][name]) for name in one["blanks"]}
            with pytest.raises(ValidationError):
                Form.model_validate(one["form"] | filled | {blank: one["form"][blank]})
        filled = {name: fill[name](one["form"][name]) for name in one["blanks"]}
        Form.model_validate(one["form"] | filled)
        case = Path(__file__).parent / "policyforms" / f"{one['id']}.json"
        assert json.loads(case.read_text("utf-8"))["template"] == one["id"]


@pytest.mark.parametrize("match", ["in", "not_in"])
def test_no_value_can_leave_its_place(match):
    """The policy around the values stays the same, and each value is read as it was typed."""
    rng = random.Random(22)  # noqa: S311

    def place(value: str) -> str:
        return "/x/" + value.replace("/", "-").replace(".", "-") + "z"

    def full(value: str) -> tuple[str, list[str]]:
        made = form(
            effects=["read", "write"],
            labels=["secret"],
            targets={"match": match, "patterns": [place(value)]},
            tools={"match": match, "names": [value.replace("*", "-").replace("/", "-")]},
            agents={"match": match, "names": [value]},
            groups={"match": match, "names": [value]},
            result="ask",
            approver=value,
            title=value,
            what=value,
            why=value,
            next=value,
        )
        return read(to_cedar("company.x", made))

    # Capital letters give a second spelling, so there are none here.
    plain, _ = full("harmless")
    pieces = [*"\"\\'()[]{};@|&=*!<>., /ab1\u00e9\u200b\ufeff", "\\u{22}", "\\x22", '\\"', "\\*"]
    values = [*HOSTILE, *("".join(rng.choices(pieces, k=rng.randint(1, 30))) for _ in range(2000))]
    for value in values:
        value = value.strip()
        if not value:
            continue
        around, texts = full(value)
        assert around == plain, value
        assert texts[:7] == ["company.x", value, "ask_approval", value, value, value, value]
        assert texts.count(value) >= 7
        assert place(value).replace("\\", "/") in texts


@pytest.mark.parametrize(
    "bad",
    ["a\nb", "a\x00b", "a\tb", "a\x7fb", "a\u0085b", "a\u2028b", "a\ud800b"]
    + [f"a{one}b" for one in "\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069"]
    + ["", " ", "orders_suspected", "injected_instructions"],
)
def test_refused_letters(bad):
    for name in ("title", "what", "why", "next"):
        with pytest.raises(ValidationError):
            form(**{name: bad})
    for name in ("tools", "agents", "groups"):
        with pytest.raises(ValidationError):
            form(**{name: {"match": "in", "names": [bad]}})
    with pytest.raises(ValidationError):
        form(targets={"match": "in", "patterns": [bad]})
    with pytest.raises(ValidationError):
        form(result="ask", approver=bad)


@pytest.mark.parametrize(
    "fields",
    [
        {"effects": []},
        {"effects": ["read", "read"]},
        {"effects": ["any_effect"]},
        {"labels": ["private"]},
        {"labels": ["secret", "secret"]},
        {"more_than": 0},
        {"more_than": 1001},
        {"more_than": True},
        {"more_than": "5"},
        {"result": "clean"},
        {"result": "ask"},
        {"approver": "self"},
        {"about": "messages"},
        {"about": "messages", "effects": [], "more_than": 3},
        {"about": "messages", "effects": [], "tools": {"match": "in", "names": ["x"]}},
        {"about": "answers", "effects": [], "targets": {"match": "in", "patterns": ["x"]}},
        {"targets": {"match": "in", "patterns": []}},
        {"targets": {"match": "in", "patterns": ["x"] * 51}},
        {"targets": {"match": "in", "patterns": ["x" * 201]}},
        {"targets": {"match": "is", "patterns": ["x"]}},
        {"agents": {"match": "not_in", "names": []}},
        {"agents": {"match": "in", "names": [" codex"]}},
        {"title": "x" * 101},
        {"what": "x" * 161},
        {"why": "x" * 171},
        {"next": "x" * 169},
        {"title": None},
        {"extra": 1},
        # They could never fit
        {"targets": {"match": "in", "patterns": ["b\u00fccher.example"]}},
        {"targets": {"match": "in", "patterns": ["evil.example\u200b"]}},
        {"targets": {"match": "in", "patterns": ["production/*"]}},
        {"targets": {"match": "in", "patterns": ["hr\\pay\\*"]}},
        {"targets": {"match": "in", "patterns": ["example.com/upload"]}},
        {"targets": {"match": "in", "patterns": ["%USERPROFILE%/secret/*"]}},
        {"targets": {"match": "in", "patterns": ["$HOME/secret/*"]}},
        # Only passwords and keys can be taken out
        {"about": "messages", "effects": [], "result": "clean"},
        {"about": "messages", "effects": [], "result": "clean", "labels": ["personal_data"]},
        {
            "about": "answers",
            "effects": [],
            "result": "clean",
            "labels": ["secret", "confidential"],
        },
        {"targets": {"match": "in", "patterns": ["https://example.com"]}},
        {"targets": {"match": "in", "patterns": ["example.com:8080"]}},
        {"targets": {"match": "in", "patterns": ["C:\\hr\\"]}},
        {"targets": {"match": "in", "patterns": ["~/hr/*"]}},
        {"targets": {"match": "in", "patterns": ["/hr/../pay"]}},
        {"tools": {"match": "in", "names": ["mail/send_*"]}},
        {"tools": {"match": "in", "names": ["*"]}},
        {"tools": {"match": "in", "names": ["*/send"]}},
        {"tools": {"match": "in", "names": ["mail/"]}},
    ],
)
def test_refused_forms(fields):
    with pytest.raises(ValidationError):
        form(**fields)
    missing = dict(FORM)
    del missing["groups"]
    with pytest.raises(ValidationError):
        Form.model_validate(missing)


def test_names_with_a_slash():
    def patterns(*all_of_them, effects=("install_package",)):
        return form(effects=list(effects), targets={"match": "in", "patterns": list(all_of_them)})

    patterns("@scope/name", "github.com/some/module")
    patterns("*/production/*", "C:/$Recycle.Bin/*", "/srv/*", "//share/*", effects=["write"])


def test_longest_form():
    def entries(start: str) -> list[str]:
        return [f"{start}{number:03}".ljust(200, "x") for number in range(50)]

    made = {
        "labels": ["secret", "confidential", "personal_data", "untrusted_content"],
        "effects": ["read", "write", "send_external"],
        "targets": {"match": "not_in", "patterns": entries("/Srv/")},
        "tools": {"match": "in", "names": entries("mail/")},
        "agents": {"match": "in", "names": entries("a")},
        "groups": {"match": "not_in", "names": entries("g")},
        "more_than": 1000,
    }
    text = to_cedar("company.x", form(**made))
    assert len(text) <= 65_536 and sum(map(text.count, "([{")) <= 1000
    # The contract allows these, but the engine would refuse the text.
    for bad in ('"' * 200, "(" * 200):
        with pytest.raises(ValidationError, match="too long"):
            form(**made | {"agents": {"match": "in", "names": [bad[i:] for i in range(50)]}})


def test_same_form_same_text():
    fields = {"agents": {"match": "in", "names": ["b", "a", "b"]}}
    text = to_cedar("company.x", form(**fields))
    assert text == to_cedar("company.x", Form.model_validate_json(form(**fields).model_dump_json()))
    assert '["b", "a"]' in text
    for bad in ('x")', "X", "", "a..b", "x" * 129):
        with pytest.raises(ValueError):
            to_cedar(bad, form())


def test_policy_id():
    assert policy_id("No payments, please!", []) == "company.no_payments_please"
    assert policy_id("Caf\u00e9", ["company.cafe", "company.cafe_2"]) == "company.cafe_3"
    assert policy_id("\u092a\u0948\u0938\u093e", []) == "company.policy"
    # The engine refuses a policy with these words
    assert policy_id("Injected instructions", []) == "company.injectedinstructions"
    taken: list[str] = []
    for title in ["x" * 100, "\ufb03" * 100, "\ufb03" * 100, "a.b", "_", "Orders suspected"] * 12:
        taken.append(policy_id(title, taken))
        assert ID.fullmatch(taken[-1]) and len(taken[-1]) <= 128
        assert "orders_suspected" not in taken[-1]
    assert len(set(taken)) == len(taken)
