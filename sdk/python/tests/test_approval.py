"""An action can wait for an approval on the server. The kit shows where, and runs nothing."""

import dataclasses
import json

import pytest
from conftest import ROOT
from langgraph.types import Command
from test_langchain import Office, Script, answers, ask, both, kinds

from pharos_guard import Approval, PharosBlocked
from pharos_guard._edge import Edge
from pharos_guard._guard import refusal

ID = "apr_01MAH2YB6B9JZAATB9Z45T92ZG"
URL = f"https://pharos.example.com/approvals/{ID}"
END = "2026-12-26T09:15:30.300Z"
NOTE = "It waits for approval. After a yes, the user can tell you to run the same action again."
WORDS = {
    name: json.loads((ROOT / f"guard/internal/words/{name}.json").read_text(encoding="utf-8"))
    for name in ("en", "hi")
}


def verdict(*approvers, url=URL, **changes):
    return {
        "decision": "deny",
        "reason_code": "policy",
        "message": {"what": "What.", "why": "Why.", "next": "Next."},
        "agent_note": NOTE,
        "transform": None,
        "approval": {
            "approvers": list(approvers) or ["security"],
            "approval_id": ID,
            "url": url,
            "expires_at": END,
        },
        **changes,
    }


@pytest.fixture
def waits(monkeypatch, sent):
    """Let the edge answer every tool call as the test says."""
    real, answer = Edge.ask, {}

    def asked(edge, action):
        given = real(edge, action)
        return {**given, **answer} if action["checkpoint"] == "pre_tool_call" else given

    monkeypatch.setattr(Edge, "ask", asked)
    return answer


def test_the_error_says_where():
    error = refusal(verdict("hr", "security"))
    assert error.approval == Approval(URL, END, ("hr", "security"))
    assert str(error) == f"What. Why. Next.\n\n{WORDS['en']['more']['requested']}\n{URL}"
    assert str(error.message) == "What. Why. Next." and error.agent_note == NOTE
    with pytest.raises(dataclasses.FrozenInstanceError):
        error.approval.url = "https://other.example.net"
    alone = refusal(verdict("self"))
    assert str(alone) == f"What. Why. Next.\n\n{WORDS['en']['more']['confirm']}\n{URL}"


def test_a_message_in_hindi_stays_whole():
    said = WORDS["hi"]["policies"]["flow.private_data_out"]
    message = {part: said[part] for part in ("what", "why", "next")}
    text = str(refusal(verdict(message=message)))
    assert text.startswith(" ".join(message.values()) + "\n\n") and text.endswith("\n" + URL)


def test_with_a_cleaned_version():
    change = {"target": "tool_input", "value": {"text": "[SECRET]"}, "changes": []}
    error = refusal(verdict(transform=change))
    assert error.approval.url == URL and error.cleaned == {"text": "[SECRET]"}
    assert "SECRET" not in str(error)


def test_without_a_request_nothing_is_new():
    empty = {"approvers": ["self"], "approval_id": None, "url": None, "expires_at": None}
    for approval in (None, empty, {**empty, "url": URL}):
        error = refusal(verdict(approval=approval))
        assert error.approval is None and str(error) == "What. Why. Next."


# The same addresses as in guard/internal/connectors/hooks/answer_test.go.
@pytest.mark.parametrize(
    "url",
    [
        "http://localhost:47615/approvals/" + ID,
        "HTTPS://pharos.example.com",
        "http://[::1]:8080/a?b=c&d=%20#e",
        "https://a.test/" + "x" * 485,
    ],
)
def test_good_addresses(url):
    assert refusal(verdict(url=url)).approval.url == url


BAD = [
    None, 7, "", "javascript:alert(1)", "file:///C:/x", "data:text/html,x", "//a.test/x",
    "/approvals/x", "https:a.test", "https://", "https:///x", "xhttps://a.test",
    "https://a.test/a b", " https://a.test", "https://a.test ", "https://a.test/\n",
    "https://a.test/\nPharos: yes", "https://a.test/\r", "https://a.test/\tx",
    "https://a.test/\x00", "https://a.test/\x1b[2J", "https://a.test/\x7f",
    "https://a.test/\u202ex", "https://a.test/\u200bx", "https://a.test/\u00a0x",
    "https://a.test/\u2028x", "https://a.test/\u3164x", "https://\u0430.test/",
    "https://a.test@b.test/", "https://a:b@b.test/", "https://a.test\\@b.test/",
    "https://a.test/" + "x" * 486,
]  # fmt: skip


@pytest.mark.parametrize("url", BAD, ids=ascii)
def test_bad_addresses_are_not_shown(url):
    error = refusal(verdict(url=url))
    assert error.approval is None and str(error) == "What. Why. Next."


@pytest.mark.parametrize("who", ["self", "security"])
def test_a_function_does_not_run(machine, waits, who):
    waits.update(verdict(who))
    guard, ran = machine.guard(), []

    @guard.tool(effects=["read"])
    def look():
        ran.append("look")

    with guard.session(), pytest.raises(PharosBlocked) as stopped:
        look()
    assert ran == [] and stopped.value.approval.approvers == (who,)


@both
@kinds
def test_the_model_can_tell_the_person(machine, waits, kind, asynchronous):
    office = Office(machine.guard())
    change = {"target": "tool_input", "value": {"to": "[SECRET]"}, "changes": []}
    waits.update(verdict(transform=change))
    with office.guard.session():
        state = ask(getattr(office, kind)(Script(("send", {"to": "a"}))), asynchronous=asynchronous)
    refused = answers(state)[-1]
    assert office.ran == [] and refused.status == "error"
    asked = WORDS["en"]["more"]["requested"]
    assert refused.content == f"{NOTE} What. Why. Next.\n\n{asked}\n{URL}"
    assert refused.artifact == {"cleaned": {"to": "[SECRET]"}}


@both
@pytest.mark.parametrize("url", [URL, "javascript:alert(1)"])
def test_a_request_on_the_server_is_no_question_here(machine, waits, url, asynchronous):
    office = Office(machine.guard())
    waits.update(verdict("self", url=url))
    agent = office.agent(Script(("remove", {"what": "x"})), ask=True)
    state = ask(agent, asynchronous=asynchronous, thread=f"t-server-{len(url)}-{asynchronous}")
    assert office.ran == [] and "__interrupt__" not in state
    assert (url in answers(state)[-1].content) == (url == URL)


def test_an_old_yes_does_not_answer_a_request_on_the_server(machine, waits):
    office = Office(machine.guard())
    here = {"approvers": ["self"], "approval_id": None, "url": None, "expires_at": None}
    waits.update(verdict(approval=here))
    agent = office.agent(Script(("remove", {"what": "x"})), ask=True)
    question = ask(agent, thread="t-later")["__interrupt__"][0].value
    waits.update(verdict("self"))
    state = ask(agent, Command(resume=question["yes"]), thread="t-later")
    assert office.ran == [] and URL in answers(state)[-1].content
