"""My activity, exports, requests to delete data and the access log with the real services."""

import asyncio
import json
import sys
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import asyncpg
import httpx
import pytest
from conftest import dev, wait_for
from test_live import REASON, sql, story
from test_live_approvals import request as ask_approval
from test_live_evidence import incident, wanted
from test_live_evidence import send as send_evidence

from pharos_server.api.app import create_app
from pharos_server.database import Database
from pharos_server.ids import new_id
from pharos_server.settings import Settings

sys.path.insert(0, str(Path(__file__).parents[1]))
import privacy_routes  # noqa: E402 - it is in the folder above

pytestmark = pytest.mark.live
KEY = "ghp_" + "a1B2c3D4e5F6" * 3  # made up
CLOSE = """UPDATE incidents SET status = 'closed', result = 'other', closed_at = now()
    WHERE status <> 'closed'"""


@pytest.fixture(autouse=True)
def clean(server):
    """The people are the same in every run, and they have limits. An incident or a stop that
    another test left open would hide looks and refuse a decision."""

    def tidy():
        sql("DELETE FROM erasures")
        sql("DELETE FROM stops")
        sql(CLOSE)
        sql("DELETE FROM access_log WHERE action IN ('export_own', 'export_person')")
        sql("DELETE FROM access_log WHERE reason = 'made by test_privacy'")

    tidy()
    yield
    tidy()


def call(person, method, path, content=None, reason=None):
    headers = {"Authorization": f"Bearer {person.token}"}
    if reason:
        headers["Pharos-Reason"] = reason
    return httpx.request(
        method, f"{person.server.url}/api/v1{path}", json=content, headers=headers, timeout=60
    )


def id_of(person):
    return person.get("/api/v1/me").json()["user"]["id"]


def app():
    settings = {
        name.removeprefix("PHAROS_").lower(): value
        for name, value in dev.environment("api").items()
        if name.startswith("PHAROS_")
    }
    return create_app(Settings(**settings))


# Every view is in the log


def test_every_view_is_in_the_log(server, people, monkeypatch):
    """Open everything that can show data of somebody else, and look for the line about it."""
    privacy_routes.check(app())  # a new route that nobody decided about fails here
    priya, sam, mira = people["priya"], people["sam"], people["mira"]
    device, session = priya.enroll(), new_id("ses")
    stopped = device.action(session, "only for this test", "deny")
    assert device.send([stopped]).status_code == 200
    story(priya, session, 1)
    sql("DELETE FROM reports")
    report = {"session_id": session, "action_id": stopped["action_id"]}
    assert call(priya, "POST", "/reports", report).status_code == 201
    sql("DELETE FROM approvals")
    approval = ask_approval(device)["approval_id"]
    # Only sam can register files here, so the row has to change.
    text = " ".join(f"quartz{number}" for number in range(100)).encode()
    headers = {"Authorization": f"Bearer {sam.token}"}
    path = f"{server.url}/api/v1/files/of-priya"
    assert httpx.put(path, content=text, headers=headers, timeout=30).status_code == 200
    sql("UPDATE registered_files SET added_by = $1 WHERE file_id = 'of-priya'", device.user_id)
    # An incident with a stop and evidence that is stored
    store = dev.environment("worker")["PHAROS_STORE_URL"]
    monkeypatch.setenv("PHAROS_STORE_URL", store)
    hours = "UPDATE tenants SET evidence_hours = $2 WHERE tenant_id = $1"
    sql(hours, device.tenant_id, 24)
    try:
        made = incident(device, [stopped["event_id"]])
        (asked,) = wanted(device)
        assert send_evidence(device, asked["evidence_id"]).status_code == 200
        this = {"kind": "session", "session_id": session, "user_id": device.user_id}
        assert call(sam, "POST", "/stops", this | {"reason": REASON}).status_code == 201
        assert call(priya, "POST", "/me/erasure", {}).status_code == 201

        values = {
            "{session_id}": session,
            "{approval_id}": approval,
            "{incident_id}": made,
            "{evidence_id}": asked["evidence_id"],
        }
        counted = """SELECT count(*) FROM access_log WHERE tenant_id = $1 AND user_id = $2
            AND action = $3 AND (owner_id = $4 OR people @> ARRAY[$4::text])"""
        names = {name: id_of(people[name]) for name in ("sam", "mira")}
        for route, action in privacy_routes.SHOWS.items():
            path = route.removeprefix("/api/v1")
            for name, value in values.items():
                path = path.replace(name, value)
            officer = action in ("list_erasures", "find_people", "show_access_log")
            who, name = (mira, "mira") if officer else (sam, "sam")
            path += {"find_people": "?q=priya", "show_access_log": "?limit=200"}.get(action, "")
            line = (device.tenant_id, names[name], action, device.user_id)
            before = sql(counted, *line)[0][0]
            answer = call(who, "GET", path, reason=REASON)
            assert answer.status_code == 200, (route, answer.text)
            # It does show data of priya. Evidence is only a text, and names nobody.
            shown = "marker-7f3a" if action == "open_evidence" else device.user_id
            assert shown in answer.text, route
            assert sql(counted, *line)[0][0] == before + 1, route
            # And the privacy officer sees the line.
            query = {"by": names[name], "about": device.user_id, "action": action, "limit": 1}
            (found,) = mira.get("/api/v1/access-log", **query).json()["lines"]
            # The filter found her. The names of a long list are cut.
            shown = {"id": device.user_id, "name": "Priya Test"} in found["about"]
            assert shown or found["about_more"], route
            assert found["by"]["id"] == names[name] not in [one["id"] for one in found["about"]]
            for place, value in values.items():
                kept = found[place.strip("{}")]
                assert place not in route or kept in (value, None), route
            if action in ("open_session", "open_evidence"):
                assert found["reason"] == REASON
    finally:
        sql(hours, device.tenant_id, 0)
        sql("DELETE FROM registered_files WHERE file_id = 'of-priya'")
        sql("DELETE FROM approvals")
        sql("DELETE FROM reports")


def test_a_list_with_only_the_own_data_writes_nothing(people):
    sam = people["sam"]
    device, session = sam.enroll(), new_id("ses")
    device.send([device.action(session)])
    story(sam, session, 1)
    count = "SELECT count(*) FROM access_log WHERE user_id = $1"
    before = sql(count, device.user_id)
    assert sam.get("/api/v1/sessions", user_id=device.user_id).json()["sessions"]
    assert sql(count, device.user_id) == before
    assert sam.get(f"/api/v1/sessions/{session}").status_code == 200
    assert sql(count, device.user_id) == before


def test_pages_of_the_log(people):
    mira, priya = people["mira"], id_of(people["priya"])
    look(people["sam"], priya, 1, 2, 3, 4, 5)
    query = {"about": priya, "by": id_of(people["sam"]), "action": "open_session", "limit": 2}
    seen, cursor = [], None
    while len(seen) < 6:
        page = mira.get("/api/v1/access-log", **query, **({"cursor": cursor} if cursor else {}))
        seen += [one["at"] for one in page.json()["lines"]]
        cursor = page.json()["next_cursor"]
        if not cursor:
            break
    assert seen == sorted(seen, reverse=True) and len(seen) >= 5
    first, last = seen[0], seen[4]
    between = mira.get("/api/v1/access-log", **query | {"limit": 200, "from": last, "to": first})
    assert {one["at"] for one in between.json()["lines"]} < {*seen, last}


# My activity


def look(person, owner_id, *days, action="open_session", people=()):
    """Write lines as if they were from some days ago."""
    for one in days:
        sql(
            """INSERT INTO access_log (tenant_id, user_id, action, owner_id, people, reason, at)
               VALUES ($1, $2, $3, $4, $5, 'made by test_privacy',
                   date_trunc('day', now()) - $6::float8 * interval '1 day')""",
            person.tenant_id,
            id_of(person),
            action,
            owner_id,
            list(people),
            float(one),
        )


def looks(person, **query):
    answer = person.get("/api/v1/me/looks", **query)
    assert answer.status_code == 200, answer.text
    return answer.json()


def test_looks_and_an_open_incident(people):
    omar, sam = people["omar"], people["sam"]
    device = omar.enroll()
    me = device.user_id
    # Lines of an earlier run can be old enough by now.
    sql("DELETE FROM access_log WHERE owner_id = $1 OR people @> ARRAY[$1::text]", me)
    look(sam, me, 1, 20, 30)
    look(sam, None, 25, 25, 25, action="list_sessions", people=[me, id_of(people["leo"])])
    look(omar, me, 22, action="export_own")

    def shown():
        return [one["what"] for one in looks(omar, limit=200)["looks"]]

    everything = ["session", "list", "list", "list", "session"]
    assert shown() == everything
    assert "name" not in str(looks(omar)) and sam.get("/api/v1/me").status_code == 200
    seen, cursor = [], None
    while cursor or not seen:
        page = looks(omar, limit=2, **({"cursor": cursor} if cursor else {}))
        seen += [one["what"] for one in page["looks"]]
        cursor = page["next_cursor"]
    assert seen == everything

    def page():
        found = omar.get("/api/v1/me/activity").json()
        return {name: value for name, value in found.items() if name != "map"}  # it has a time

    before = page()
    for column, value in (("user_id", me), ("device_id", device.id)):
        made = new_id("inc")
        sql(
            f"""INSERT INTO incidents (tenant_id, incident_id, {column}, rules, severity,
                    session_ids, event_ids, first_at, last_at, created_at)
                VALUES ($1, $2, $3, '{{leak.packed@1}}', 'high', '{{}}', '{{}}', now(), now(),
                    now() - interval '22 days')""",  # noqa: S608
            device.tenant_id,
            made,
            value,
        )
        assert shown() == everything[1:], column
        assert looks(omar, limit=4)["next_cursor"] is None  # nothing says that more exists
        assert page() == before
        sql("DELETE FROM incidents WHERE incident_id = $1", made)
    assert shown() == everything


def test_my_activity(people):
    priya = people["priya"]
    device, session = priya.enroll(), new_id("ses")

    def page():
        answer = priya.get("/api/v1/me/activity")
        assert answer.status_code == 200, answer.text
        return answer.json()

    before = {one["kind"]: one for one in page()["kept"]}
    events = [device.action(session, "echo one"), device.action(session, "")]
    assert device.send(events).status_code == 200
    story(priya, session, 2)
    assert device.send(events[:1]).status_code == 200  # the same one again counts once
    after = page()
    kept = {one["kind"]: one for one in after["kept"]}
    assert list(kept) == ["previews", "events", "sessions", "reports", "approvals"]
    for kind, more in (("previews", 1), ("events", 2), ("sessions", 1)):
        assert kept[kind]["count"] == before[kind]["count"] + more, kind
        assert kept[kind]["oldest_at"].endswith("Z") and kept[kind]["days"] > 0
    assert after["person"]["id"] == device.user_id and after["map"] is not None
    assert after["devices"][0]["device_id"] == device.id


# Export


def read(answer):
    assert answer.status_code == 200, answer.text
    found = [json.loads(line) for line in answer.text.splitlines()]
    assert found[-1] == {"type": "end", "complete": True}
    return found


def test_an_export_has_everything_once(people):
    priya, mira = people["priya"], people["mira"]
    device, other = priya.enroll(), people["leo"].enroll()
    sessions, theirs = [new_id("ses") for _ in range(3)], new_id("ses")
    sent = [device.action(one, f"echo {n}") for one in sessions for n in range(250)]
    sent.append(device.heartbeat())
    for at in range(0, len(sent), 400):
        assert device.send(sent[at : at + 400]).status_code == 200
    other.send([other.action(theirs, "the work of leo")])
    story(priya, sessions[-1], 250)
    story(people["leo"], theirs, 1)
    stopped = device.action(sessions[0], "stopped", "deny")
    made = incident(device, [stopped["event_id"]])

    own = call(priya, "POST", "/me/export")
    assert own.headers["content-type"] == "application/x-ndjson"
    found = read(own)
    events = [one["event_id"] for one in found if one["type"] == "event"]
    assert len(events) == len(set(events)) and {one["event_id"] for one in sent} <= set(events)
    assert set(sessions) <= {one["id"] for one in found if one["type"] == "session"}
    assert made not in own.text and theirs not in own.text and "the work of leo" not in own.text

    path = f"/people/{device.user_id}/export"
    assert call(mira, "POST", path).status_code == 403
    full = call(mira, "POST", path, reason=f"She asked, the key is {KEY}")
    assert made in [one["incident_id"] for one in read(full) if one["type"] == "incident"]
    assert theirs not in full.text
    log = "SELECT owner_id, reason FROM access_log WHERE action = 'export_person'"
    assert sql(log) == [(device.user_id, "She asked, the key is [SECRET]")]
    # From another company
    assert call(people["noel"], "POST", path, reason=REASON).status_code == 404


def test_one_export_at_a_time_and_five_a_day(people):
    priya = people["priya"]
    name = f"export/{priya.tenant_id}/{id_of(priya)}"

    async def as_another_process(work):
        database = Database(dev.environment("api")["PHAROS_DATABASE_URL"])
        await database.open()
        try:
            turn = await database.take_turn(name, priya.tenant_id)
            assert turn is not None
            answer = await asyncio.to_thread(work)
            await database.end_turn(turn, priya.tenant_id)
            return answer
        finally:
            await database.close()

    export = lambda: call(priya, "POST", "/me/export")  # noqa: E731
    assert asyncio.run(as_another_process(export)).status_code == 429
    # Somebody who goes away in the middle gives the turn back.
    headers = {"Authorization": f"Bearer {priya.token}"}
    url = f"{priya.server.url}/api/v1/me/export"
    with httpx.stream("POST", url, headers=headers, timeout=60) as answer:
        assert answer.status_code == 200
        next(answer.iter_lines())
    wait_for(lambda: export().status_code == 200)
    count = "SELECT count(*) FROM access_log WHERE action = 'export_own'"
    while sql(count)[0][0] < 5:
        wait_for(lambda: export().status_code == 200)
    assert export().status_code == 429 and sql(count) == [(5,)]
    locks = "SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND granted"
    wait_for(lambda: sql(locks) == [(0,)])


# Requests to delete data


def at_once(count, work):
    with ThreadPoolExecutor(count) as pool:
        return sorted(one.status_code for one in pool.map(work, range(count)))


def test_two_people_and_one_decision(people):
    priya, mira, omar = people["priya"], people["mira"], people["omar"]
    device = priya.enroll()
    asked = at_once(6, lambda _: call(priya, "POST", "/me/erasure", {"note": f"was {KEY}"}))
    assert asked == [201] + [409] * 5
    (made,) = mira.get("/api/v1/erasures").json()["erasures"]
    assert made["note"] == "was [SECRET]" and made["user"]["id"] == device.user_id
    path = f"/erasures/{made['erasure_id']}/decision"
    yes = {"decision": "approved", "answer": "We delete all of it"}
    assert call(people["sam"], "POST", path, yes).status_code == 403
    assert call(people["noel"], "POST", path, yes).status_code == 404

    opened = incident(device, [])
    assert call(mira, "POST", path, yes).status_code == 409
    assert priya.get("/api/v1/me/activity").json()["erasure"]["status"] == "waiting"
    sql("DELETE FROM incidents WHERE incident_id = $1", opened)
    stop = {"kind": "agent", "agent": "codex", "user_id": device.user_id, "reason": REASON}
    stop_id = call(people["sam"], "POST", "/stops", stop).json()["stop_id"]
    assert call(mira, "POST", path, yes).status_code == 409
    assert (
        call(people["sam"], "POST", f"/stops/{stop_id}/lift", {"reason": REASON}).status_code == 200
    )

    pressed = at_once(6, lambda n: call(mira if n % 2 else omar, "POST", path, yes))
    assert pressed == [200] + [409] * 5
    log = "SELECT action FROM access_log WHERE erasure_id = $1 ORDER BY access_id"
    assert sql(log, made["erasure_id"]) == [("ask_erasure",), ("decide_erasure",)]
    assert KEY not in str(sql("SELECT * FROM access_log WHERE erasure_id = $1", made["erasure_id"]))
    own = priya.get("/api/v1/me/activity").json()["erasure"]
    # The cleaner can be done already when it runs.
    assert own["status"] in ("approved", "done") and "decided_by" not in own
    assert call(priya, "DELETE", "/me/erasure").status_code in (404, 409)


def test_somebody_with_the_role_needs_another_one(people):
    mira, omar = people["mira"], people["omar"]
    made = call(mira, "POST", "/me/erasure", {}).json()["erasure_id"]
    no = {"decision": "refused", "answer": "Not while you work here"}
    assert call(mira, "POST", f"/erasures/{made}/decision", no).status_code == 403
    assert call(omar, "POST", f"/erasures/{made}/decision", no).status_code == 200
    other = {"user_id": id_of(people["leo"]), "note": "He is not here any more"}
    made = call(mira, "POST", "/erasures", other).json()["erasure_id"]
    assert call(mira, "POST", f"/erasures/{made}/decision", no).status_code == 403
    assert call(people["leo"], "DELETE", "/me/erasure").status_code == 204
    assert call(people["leo"], "DELETE", "/me/erasure").status_code == 404
    assert call(people["noel"], "POST", "/erasures", other).status_code == 404


def test_three_requests_in_thirty_days(people):
    leo = people["leo"]
    for _ in range(3):
        assert call(leo, "POST", "/me/erasure", {}).status_code == 201
        assert call(leo, "DELETE", "/me/erasure").status_code == 204
    assert call(leo, "POST", "/me/erasure", {}).status_code == 429


def test_find_people_and_the_retention(people):
    mira = people["mira"]
    found = mira.get("/api/v1/people", q="RIYA").json()["people"]
    assert "Priya Test" in [one["name"] for one in found] and found[0]["last_seen_at"]
    assert mira.get("/api/v1/people", q="%%").json() == {"people": []}  # no pattern
    assert "Priya" not in people["noel"].get("/api/v1/people", q="test").text
    kept = people["ada"].get("/api/v1/retention").json()["kept"]
    assert [one["kind"] for one in kept][:2] == ["previews", "events"]
    assert set(kept[0]) == {"kind", "days", "ran_at", "deleted"}


def test_the_api_cannot_change_the_log(people):
    tenant_id = people["priya"].tenant_id

    async def run():
        connection = await asyncpg.connect(dev.environment("api")["PHAROS_DATABASE_URL"])
        try:
            await connection.execute("SELECT set_config('pharos.tenant_id', $1, false)", tenant_id)
            for command in (
                "DELETE FROM access_log",
                "UPDATE access_log SET reason = 'x'",
                "DELETE FROM erasures",
                "UPDATE erasures SET user_id = 'x'",
            ):
                with pytest.raises(asyncpg.InsufficientPrivilegeError):
                    await connection.execute(command)
        finally:
            await connection.close()

    asyncio.run(run())
