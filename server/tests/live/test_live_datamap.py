"""The data map with the real services."""

import json

import pytest
from conftest import now
from test_live import story

from pharos_server.ids import new_id

pytestmark = pytest.mark.live


def ask(person, **query):
    answer = person.get("/api/v1/data-map", **query)
    assert answer.status_code == 200, answer.text
    return answer.json()


def effect(value, target="domain", kind="send_external", labels=()):
    return {
        "type": kind,
        "target": {"kind": target, "value": value, "labels": list(labels)},
        "certainty": "exact",
    }


class Work:
    """What one agent with a name of its own did."""

    def __init__(self, person):
        self.person, self.device = person, person.enroll()
        self.agent, self.events, self.sessions = "agent " + new_id("ses"), [], {}

    def decided(self, *effects, session=None, decision="allow", **parts):
        event = self.device.action(session or new_id("ses"), decision=decision)
        return self._add({**event, "effects": list(effects), **parts})

    def finished(self, decided, status="succeeded", **parts):
        event = self.device.event(
            "action_finished",
            decided["session"]["id"],
            checkpoint="post_tool_call",
            action_id=decided["action_id"],
            tool=decided["tool"],
            effects=decided["effects"],
            outcome={"status": status, "duration_ms": 5},
        )
        return self._add({**event, **parts})

    def _add(self, event):
        event["agent"] = {**event["agent"], "product": self.agent}
        self.events.append(event)
        self.sessions[event["session"]["id"]] = None
        return event

    def send(self):
        for first in range(0, len(self.events), 100):
            answer = self.device.send(self.events[first : first + 100])
            assert answer.status_code == 200, answer.text
        for session in self.sessions:
            story(self.person, session, 1)

    def places(self, found):
        return {one["place"]: one for one in found["places"] if one["agent"] == self.agent}

    def numbers(self, found):
        return {name: (one["sent"], one["stopped"]) for name, one in self.places(found).items()}


def test_every_action_counts_once(people):
    work = Work(people["priya"])
    ran = work.decided(effect("a.example.net"))
    work.finished(ran)
    failed = work.decided(effect("a.example.net"))  # it can have sent something before
    work.finished(failed, "failed")
    work.decided(effect("a.example.net"))  # allowed, and nobody heard of it again
    work.decided(effect("a.example.net"), decision="deny")
    asked = work.decided(effect("a.example.net"), decision="deny", outcome=None)
    yes = work.decided(effect("a.example.net"), decision="deny", outcome=None)
    work.finished(yes)
    anyway = work.decided(effect("a.example.net"), decision="deny", outcome=None)
    anyway["enforcement"] = "not_enforceable"
    work.finished(work.decided(effect("a.example.net")), "not_run")
    # What really ran counts, and not what was checked.
    work.finished(work.decided(effect("b.example.net")), effects=[effect("c.example.net")])
    # The same action was decided twice.
    again = work.decided(effect("d.example.net"), decision="deny")
    work.decided(
        effect("d.example.net"), action_id=again["action_id"], session=again["session"]["id"]
    )
    work.send()
    work.device.send(work.events)  # the same events again
    found = ask(people["priya"])
    assert asked["outcome"] is None
    assert work.numbers(found) == {
        "a.example.net": (5, 3),
        "c.example.net": (1, 0),
        "d.example.net": (1, 0),
    }


def test_places(people):
    work = Work(people["priya"])
    work.decided(
        effect("one.example.net"),
        effect("one.example.net", labels=["secret"]),  # one action, one place
        effect("Someone.Private@Mail.Example.net", "email"),
        effect("someone.else@mail.example.net", "email"),
        effect("web search", "unknown"),
        effect("C:/hr/salaries.csv", "path"),
        effect("find_customer", "record"),
        effect("a private thing/with a path", "domain"),
        effect("left-pad", "package"),
        effect("read.example.net", kind="read"),
        effect("fetched.example.net", kind="fetch_external"),
    )
    work.decided(effect("pay_invoice", "tool", "spend"))
    work.send()
    found = ask(people["priya"])
    assert work.numbers(found) == {
        "one.example.net": (1, 0),
        "mail.example.net": (1, 0),
        "package": (1, 0),
        None: (2, 0),
    }
    for private in ("someone", "salaries", "customer", "private thing", "pad", "invoice"):
        assert private not in json.dumps(found).lower(), private


def test_labels(people):
    work, session = Work(people["priya"]), new_id("ses")
    sent = work.decided(
        effect("a.example.net"), session=session, labels=["secret"], labels_added=["confidential"]
    )
    work.finished(
        sent,
        labels=["confidential", "secret", "untrusted_content"],
        labels_added=["untrusted_content"],
    )
    work.decided(effect("b.example.net"), labels=["untrusted_content"])
    work.send()
    found = ask(people["priya"])
    # What came with the answer was not there when the data went out.
    assert work.places(found)["a.example.net"]["labels"] == ["confidential", "secret"]
    assert work.places(found)["b.example.net"]["labels"] == ["untrusted_content"]
    agent = next(one for one in found["agents"] if one["agent"] == work.agent)
    assert agent["sessions"] == 2
    assert agent["labels"] == [
        {"label": "confidential", "sessions": 1},
        {"label": "secret", "sessions": 1},
        {"label": "untrusted_content", "sessions": 2},
    ]
    private = [bool({*one["labels"]} - {"untrusted_content"}) for one in found["places"]]
    assert private == sorted(private, reverse=True)


def test_a_wrong_clock_of_a_device_does_not_matter(people):
    work = Work(people["priya"])
    for name, seconds in {"behind": -400 * 86_400, "ahead": 400 * 86_400}.items():
        work.decided(effect(name + ".example.net"), occurred_at=now(seconds))
    before = now(-60)
    work.send()
    found = work.places(ask(people["priya"], days=1))
    assert set(found) == {"behind.example.net", "ahead.example.net"}
    for one in found.values():
        assert before < one["last_at"] < now(60) and len(one["last_at"]) == len(before)


def test_who_sees_what(server, people):
    work = Work(people["priya"])
    work.decided(effect("only-priya.example.net"))
    work.send()
    for name, scope in {"priya": "own", "leo": "own", "sam": "company", "ada": "company"}.items():
        found = ask(people[name])
        assert found["scope"] == scope
        assert bool(work.places(found)) == (name != "leo"), name
        assert (work.agent in json.dumps(found)) == (name != "leo"), name
        assert work.device.user_id not in json.dumps(found) and "Priya" not in json.dumps(found)
    for name in ("gita", "noor"):  # another company, with and without a role
        assert work.agent not in json.dumps(ask(people[name], days=90))
    for wrong in (0, 91, "x"):
        assert people["leo"].get("/api/v1/data-map", days=wrong).status_code == 422
    assert (
        people["leo"].get("/api/v1/data-map", user_id=work.device.user_id).json()["scope"] == "own"
    )


def test_many_places(people):
    work, session = Work(people["leo"]), new_id("ses")
    for part in range(10):
        names = [f"n{part}-{number}.example.net" for number in range(1000)]
        work.decided(*(effect(name) for name in names), session=session)
    work.decided(effect("private.example.net"), session=session, labels=["personal_data"])
    work.send()
    story(people["leo"], session, 11)
    found = ask(people["leo"])
    assert len(found["places"]) == 200 and found["more_places"] >= 9801
    assert "private.example.net" in work.places(found)
