"""Reports that a stop was wrong, with the real services."""

import asyncio
import json
from concurrent.futures import ThreadPoolExecutor

import asyncpg
import httpx
import pytest
from conftest import dev
from test_live import REASON, sql, story

from pharos_server.ids import new_id

pytestmark = pytest.mark.live
KEY = "ghp_" + "a1B2c3D4e5F6" * 3  # made up


@pytest.fixture(autouse=True)
def clean(server):
    """Start without reports. The people are the same in every run, and they have a limit."""
    sql("DELETE FROM reports")
    yield
    sql("DELETE FROM reports")


def ask(person, method, path="", content=None, **query):
    return httpx.request(
        method,
        f"{person.server.url}/api/v1/reports{path}",
        headers={"Authorization": f"Bearer {person.token}"},
        json=content,
        params=query,
        timeout=30,
    )


def report(person, session, event, **more):
    action = event if isinstance(event, str) else event["action_id"]
    return ask(person, "POST", content={"session_id": session, "action_id": action, **more})


def close(person, report_id, result="stop_was_right"):
    return ask(person, "PATCH", f"/{report_id}", {"result": result})


def asked(device, session):
    """An action that waits for the yes of the person."""
    return {**device.action(session, "rm -r old", "deny"), "outcome": None}


def message(device, session, decision="deny"):
    event = device.action(session, "a message", decision)
    return {
        **event,
        "event_type": "prompt_submitted",
        "checkpoint": "input",
        "tool": None,
        "outcome": None,
    }


def finished(device, session, first, held=False):
    """The result of an action, which the agent got or did not get."""
    event = device.action(session, "an answer", "deny")
    event["verdict"]["policy_ids"] = ["result.no_secrets"]
    return {
        **event,
        "event_type": "action_finished",
        "checkpoint": "post_tool_call",
        "action_id": first["action_id"],
        "outcome": {"status": "succeeded", "duration_ms": 5},
        **({} if held else {"verdict": None, "enforcement": None}),
    }


def stops(person, count=1):
    """Make a session in which this many actions were stopped."""
    device, session = person.enroll(), new_id("ses")
    events = [device.action(session, "only for the owner", "deny") for _ in range(count)]
    for one in events:
        one["verdict"]["policy_ids"] = ["flow.private_data_out"]
    assert device.send(events).status_code == 200
    story(person, session, count)
    return device, session, events


def test_what_can_be_reported(people):
    priya = people["priya"]
    device, session = priya.enroll(), new_id("ses")
    stopped = device.action(session, "curl", "deny")
    waiting, agreed = asked(device, session), asked(device, session)
    allowed, held, open_end = (device.action(session) for _ in range(3))
    secret, normal = message(device, session), message(device, session, "allow")
    events = [stopped, waiting, agreed, allowed, held, open_end, secret, normal]
    events += [
        finished(device, session, agreed),
        finished(device, session, allowed),
        finished(device, session, held, held=True),
    ]
    assert device.send(events).status_code == 200
    story(priya, session, 8)
    for name, event, status in (
        ("stopped", stopped, 201),
        ("asked", waiting, 201),
        ("asked, and it ran", agreed, 201),
        ("held back", held, 201),
        ("a message", secret, 201),
        ("ran", allowed, 409),
        ("allowed, no result", open_end, 404),
        ("an allowed message", normal, 404),
        ("unknown", new_id("act"), 404),
    ):
        answer = report(priya, session, event)
        assert answer.status_code == status, (name, answer.text)
    found = {one["action_id"]: one for one in ask(people["sam"], "GET").json()["reports"]}
    assert len(found) == 5
    assert found[held["action_id"]]["policy_ids"] == ["result.no_secrets"]
    assert found[secret["action_id"]]["tool"] is None
    assert found[stopped["action_id"]]["tool"] == stopped["tool"]


def test_only_the_own_stops(people):
    _, session, [event] = stops(people["priya"])
    _, other, _ = stops(people["leo"])
    nothing = report(people["priya"], new_id("ses"), event)
    assert nothing.status_code == 404
    # Not the role, not another company, and not with a session of one's own.
    for person, where in (("leo", session), ("leo", other), ("sam", session), ("gita", session)):
        answer = report(people[person], where, event)
        assert (answer.status_code, answer.json()) == (404, nothing.json())
    assert ask(people["sam"], "GET").json()["reports"] == []


def test_the_same_report_again(people):
    priya, sam = people["priya"], people["sam"]
    _, session, [event] = stops(priya)
    first = report(priya, session, event, note="the old note").json()
    assert (first["status"], first["result"]) == ("open", None)
    path = f"/api/v1/sessions/{session}"
    assert priya.get(path).json()["reports"] == {event["action_id"]: first}
    assert sam.get(path, REASON).json()["reports"] == {}

    closed = close(sam, first["report_id"], "policy_changed").json()
    assert (closed["status"], closed["result"]) == ("closed", "policy_changed")
    assert closed["closed_at"] and closed["user"]["name"] == "Priya Test"
    seen = priya.get(path).json()["reports"][event["action_id"]]
    assert (seen["status"], seen["result"]) == ("closed", "policy_changed")

    again = report(priya, session, event, note="the new note")
    assert (again.status_code, again.json()) == (200, first)
    [listed] = ask(sam, "GET").json()["reports"]
    assert (listed["note"], listed["closed_at"]) == ("the new note", None)


def test_the_same_report_at_the_same_time(people):
    _, session, [event] = stops(people["priya"])
    with ThreadPoolExecutor(8) as pool:
        answers = list(pool.map(lambda _: report(people["priya"], session, event), range(8)))
    assert sorted(one.status_code for one in answers) == [200] * 7 + [201]
    assert len({one.json()["report_id"] for one in answers}) == 1


def test_the_limit_holds_for_requests_at_the_same_time(people):
    priya = people["priya"]
    _, session, events = stops(priya, 56)
    with ThreadPoolExecutor(8) as pool:
        answers = list(pool.map(lambda one: report(priya, session, one), events))
    codes = [one.status_code for one in answers]
    assert (codes.count(201), codes.count(429)) == (50, 6)
    known, refused = events[codes.index(201)], events[codes.index(429)]
    assert report(priya, session, known).status_code == 200  # no new one
    _, other, [theirs] = stops(people["leo"])
    assert report(people["leo"], other, theirs).status_code == 201  # a limit of each person
    sql("UPDATE reports SET at = at - interval '25 hours'")
    assert report(priya, session, refused).status_code == 201


def test_the_list(people):
    priya, sam = people["priya"], people["sam"]
    device, session, events = stops(priya, 5)
    other = device.action(session, "only for the owner", "deny")
    other["verdict"]["policy_ids"] = ["prompt.no_secrets", "flow.private_data_out"]
    device.send([other])
    story(priya, session, 6)
    made = [report(priya, session, one).json()["report_id"] for one in (*events, other)]
    close(sam, made[0])

    seen, query = [], {"limit": 2}
    while True:
        page = ask(sam, "GET", **query).json()
        seen += [one["report_id"] for one in page["reports"]]
        if not page["next_cursor"]:
            break
        query["cursor"] = page["next_cursor"]
    assert seen == made[:0:-1]  # newest first, without the closed one
    assert page["policies"] == [
        {"policy_id": "flow.private_data_out", "open": 5},
        {"policy_id": "prompt.no_secrets", "open": 1},
    ]
    closed = ask(sam, "GET", status="closed")
    assert [one["report_id"] for one in closed.json()["reports"]] == made[:1]
    assert len(ask(sam, "GET", status="all").json()["reports"]) == 6
    assert "only for the owner" not in closed.text


def test_who_may_read_and_close(people):
    _, session, [event] = stops(people["priya"])
    made = report(people["priya"], session, event, note="only for acme").json()["report_id"]
    for name in ("priya", "leo", "ada", "noor"):
        assert ask(people[name], "GET").status_code == 403
        assert close(people[name], made).status_code == 403
    gita = people["gita"]  # she has the role in another company
    assert ask(gita, "GET", status="all").json() == {
        "reports": [],
        "policies": [],
        "next_cursor": None,
    }
    assert close(gita, made).status_code == 404
    [still] = ask(people["sam"], "GET").json()["reports"]
    assert still["status"] == "open"
    assert close(people["sam"], made).status_code == 200
    owner, reader = still["user"]["id"], people["sam"].get("/api/v1/me").json()["user"]["id"]
    rows = sql(
        "SELECT action, user_id, session_id, owner_id FROM access_log WHERE report_id = $1", made
    )
    assert rows == [("close_report", reader, session, owner)]
    read = "SELECT count(*) FROM access_log WHERE action = 'list_reports' AND user_id = $1"
    assert sql(read, reader)[0][0] > 0


def test_a_secret_in_a_note_is_not_kept(people):
    _, session, [event] = stops(people["priya"])
    note = f"I used {KEY} and\0 password: " + "Tr0ub" + "4dor-39x"
    assert report(people["priya"], session, event, note=note).status_code == 201
    kept = json.dumps(sql("SELECT note FROM reports"))
    assert "[SECRET]" in kept and KEY not in kept and "Tr0ub4dor" not in kept


def test_a_report_goes_after_180_days(people):
    priya = people["priya"]
    _, session, events = stops(priya, 2)
    old, new = (report(priya, session, one).json()["report_id"] for one in events)
    change = "UPDATE reports SET at = now() - $2::text::interval WHERE report_id = $1"
    sql(change, old, "181 days")
    sql(change, new, "179 days")
    path = f"/api/v1/sessions/{session}"
    assert list(priya.get(path).json()["reports"]) == [events[1]["action_id"]]
    assert close(people["sam"], old).status_code == 404
    listed = ask(people["sam"], "GET", status="all").json()["reports"]
    assert [one["report_id"] for one in listed] == [new]
    assert sql("SELECT report_id FROM reports") == [(new,)]
    # The worker does the same, also when nobody uses the reports.
    sql(change, new, "181 days")
    stops(priya)
    assert sql("SELECT report_id FROM reports") == []


def test_the_database_separates_companies_by_itself(people):
    _, session, [event] = stops(people["priya"])
    made = report(people["priya"], session, event).json()["report_id"]

    async def run():
        connection = await asyncpg.connect(dev.environment("api")["PHAROS_DATABASE_URL"])
        try:
            assert await connection.fetchval("SELECT count(*) FROM reports") == 0
            choose = "SELECT set_config('pharos.tenant_id', $1, false)"
            await connection.execute(choose, people["gita"].tenant_id)
            assert await connection.fetchval("SELECT count(*) FROM reports") == 0
            assert await connection.execute("UPDATE reports SET note = 'x'") == "UPDATE 0"
            assert await connection.execute("DELETE FROM reports") == "DELETE 0"
            for command in (
                "UPDATE reports SET user_id = 'x'",
                "UPDATE reports SET at = now()",
                "UPDATE reports SET tenant_id = 'x'",
            ):
                with pytest.raises(asyncpg.InsufficientPrivilegeError):
                    await connection.execute(command)
        finally:
            await connection.close()

    asyncio.run(run())
    assert sql("SELECT report_id FROM reports") == [(made,)]
