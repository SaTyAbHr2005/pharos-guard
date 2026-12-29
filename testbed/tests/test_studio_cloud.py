"""The pretend Copilot Studio follows docs/connectors.md, section 8. Nothing here was captured."""

import json
from pathlib import Path

import httpx
import jwt
import pytest

from pharos_testbed import studio_cloud as sim

EXAMPLE = Path(__file__).parents[2] / (
    "guard/internal/connectors/copilotstudio/testdata/from-docs-request.json"
)


def shape(value):
    return {name: shape(one) for name, one in value.items()} if isinstance(value, dict) else None


def test_a_request_has_the_form_of_the_page():
    send = sim.tool("Send email")
    talk = sim.Talk().says("Write to Joe").answers("Which one?").says("Joe Doe")
    made = talk.got(sim.tool("Find"), "joe@example.com").wants(send, {"to": "joe@example.com"})
    page = json.loads(EXAMPLE.read_text(encoding="utf-8"))
    for name in ("plannerContext", "toolDefinition"):
        assert shape(made[name]) == shape(page[name]), name
    about, wanted = made["conversationMetadata"], page["conversationMetadata"]
    assert set(about) == set(wanted) - {"trigger"}
    assert shape(about["agent"]) == shape(wanted["agent"])
    first, second = made["plannerContext"]["chatHistory"][:2]
    assert set(first) == {"id", "role", "content", "timestamp"} and second["role"] == "assistant"
    output = made["plannerContext"]["previousToolOutputs"][0]
    assert set(output) == set(page["plannerContext"]["previousToolOutputs"][0])


def test_only_what_is_recent_is_sent():
    talk = sim.Talk(recent=3)
    for number in range(9):
        talk.says(str(number))
    sent = talk.wants(sim.tool("x"), {})["plannerContext"]
    assert [one["content"] for one in sent["chatHistory"]] == ["6", "7", "8"]
    assert sent["userMessage"] == "8"


def test_another_program_reads_the_tokens():
    entra = sim.Entra()
    with entra.serve() as address:
        answer = httpx.get(f"{address}/{sim.TENANT}/discovery/v2.0/keys", trust_env=False)
        (key,) = answer.json()["keys"]
    said = jwt.decode(entra.token(), jwt.PyJWK(key), ["RS256"], audience=sim.AUDIENCE, issuer=None)
    assert (said["tid"], said["azp"]) == (sim.TENANT, sim.APP)
    assert "azp" not in jwt.decode(entra.token(azp=None), options={"verify_signature": False})


def test_it_only_talks_to_this_computer():
    with pytest.raises(ValueError):
        sim.Studio(sim.Entra(), "https://pharos.example.com/copilot-studio/x")
