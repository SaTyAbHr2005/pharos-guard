"""A policy can clean the arguments of a function before it runs."""

import pytest

from pharos_guard import PharosBlocked

PASSWORD = "password=" + "hunter2-x"
POLICY = """
@id("company.clean")
@title("Clean what functions write")
@on_deny("redact")
@what("Pharos removed a password or key.")
@why("It does not belong there.")
@next("Nothing to do.")
forbid (principal, action == Pharos::Action::"write", resource)
when { context.labels.contains("secret") };
"""


@pytest.fixture
def strict(stopped):
    policy = stopped.folder / "policies" / "company.clean.cedar"
    policy.write_text(POLICY, encoding="utf-8")
    policy.chmod(0o600)  # the edge takes nothing that others can read
    stopped.start(must=True)
    yield stopped.guard()
    stopped.stop()


def test_the_function_gets_the_cleaned_arguments(strict, sent):
    seen = []

    @strict.tool(effects=["write"])
    def save(text, *more, tags=None, **options):
        seen.append((text, more, tags, options))

    save(f"a {PASSWORD}", f"b {PASSWORD}", 3, tags=[{"x": PASSWORD}], extra=PASSWORD)
    assert len(seen) == 1 and "hunter2" not in str(seen)
    text, more, tags, options = seen[0]
    assert text.startswith("a ") and more[1] == 3 and list(tags[0]) == ["x"] and "extra" in options
    assert "hunter2" not in str(sent[-1][0]["tool"])


def test_what_cannot_be_put_back_stops_the_call(strict):
    ran = []

    @strict.tool(effects=["write"])
    def save(value):
        ran.append(value)

    class Text(str):
        pass

    for value in ((PASSWORD, "x"), Text(PASSWORD), {"a": (PASSWORD,)}):
        with pytest.raises(PharosBlocked) as error:
            save(value)
        assert "hunter2" not in str(error.value)
    assert ran == []


def test_a_stopped_function_offers_a_cleaned_version(machine):
    guard, ran = machine.guard(), []

    @guard.tool(effects=["send_external"])
    def send(to, body):
        ran.append(body)

    with guard.session(), pytest.raises(PharosBlocked) as stopped:
        send("someone@example.net", body=f"use {PASSWORD}")
    assert ran == []
    assert stopped.value.cleaned == {"to": "someone@example.net", "body": "use password=[SECRET]"}
    assert "SECRET" not in str(stopped.value) + stopped.value.agent_note


def test_no_offer_after_private_data_or_when_it_is_too_long(machine):
    guard, ran = machine.guard(), []

    @guard.tool(effects=["read"], labels=["personal_data"])
    def find():
        return "x"

    @guard.tool(effects=["send_external"])
    def send(body):
        ran.append(body)

    with guard.session(), pytest.raises(PharosBlocked) as stopped:
        find()
        send(PASSWORD)
    assert stopped.value.cleaned is None
    with guard.session(), pytest.raises(PharosBlocked) as stopped:
        send(PASSWORD + " and" * 3000)
    assert stopped.value.cleaned is None and ran == []
    for hidden in ("\u202e", "\x1b[2J"):
        with guard.session(), pytest.raises(PharosBlocked) as stopped:
            send(f"{PASSWORD} {hidden}")
        assert stopped.value.cleaned is None and ran == []
