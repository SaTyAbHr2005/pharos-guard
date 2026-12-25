"""Approvals with the real services: the queries, the locks and the time of the database."""

import asyncio
import json
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime

import asyncpg
import httpx
import pytest
from conftest import ROOT, dev, now
from test_live import sql, story

from pharos_server import approvals
from pharos_server.database import Database
from pharos_server.ids import new_id
from pharos_server.signin import Person

pytestmark = pytest.mark.live
KEY = "ghp_" + "a1B2c3D4e5F6" * 3  # made up
MARK = "only for acme"


@pytest.fixture(autouse=True)
def clean(server):
    """Start without requests. The people are the same in every run, and they have limits."""
    sql("DELETE FROM approvals")
    yield
    sql("DELETE FROM approvals")


def body(device, hash_="a", approvers=("security",), **changes):
    target = {"kind": "domain", "value": "files.example.net", "labels": []}
    return {
        "approval": {
            "schema_version": "1.0",
            "approval_id": new_id("apr"),
            "status": "pending",
            "tenant_id": device.tenant_id,
            "requested_by": device.user_id,
            "session_id": new_id("ses"),
            "action_id": new_id("act"),
            "action_hash": "sha256:" + hash_.rjust(64, "0"),
            "summary": MARK,
            "policy_ids": ["flow.private_data_out"],
            "approvers": list(approvers),
            "decisions": [],
            "requested_at": now(),
            "expires_at": now(3600),
            "used_at": None,
            **changes,
        },
        "context": {
            "agent": "codex",
            "tool": {"kind": "shell", "name": "Bash", "mcp_server": None},
            "effects": [{"type": "send_external", "target": target, "certainty": "exact"}],
            "labels": ["confidential"],
            "message": {"what": "Pharos stopped it.", "why": "Private data.", "next": "Ask."},
        },
    }


def send(device, content, token=None):
    return httpx.post(
        device.server.url + "/api/v1/approvals",
        headers={"Authorization": f"Bearer {token or device.token()}"},
        json=content,
        timeout=30,
    )


def request(device, *values, **changes):
    answer = send(device, body(device, *values, **changes))
    assert answer.status_code == 200, answer.text
    # Without the signature, which is another one each time. test_edge.py has the edge.
    signed = ("payload", "payloadType", "signatures")
    return {name: value for name, value in answer.json().items() if name not in signed}


def decide(person, made, decision="approved", reason=None):
    return httpx.post(
        f"{person.server.url}/api/v1/approvals/{made['approval_id']}/decision",
        headers={"Authorization": f"Bearer {person.token}"},
        json={"decision": decision, "reason": reason},
        timeout=30,
    )


def show(person, made):
    return person.get(f"/api/v1/approvals/{made['approval_id']}")


def seen(person, **query):
    return [one["approval_id"] for one in listed(person, **query)["approvals"]]


def listed(person, **query):
    answer = person.get("/api/v1/approvals", **query)
    assert answer.status_code == 200, answer.text
    return answer.json()


def age(made, column, time):
    sql(
        f"UPDATE approvals SET {column} = {column} - $2::text::interval WHERE approval_id = $1",  # noqa: S608
        made["approval_id"],
        time,
    )


def hours_between(first, last):
    seconds = (datetime.fromisoformat(last) - datetime.fromisoformat(first)).total_seconds()
    return round(seconds / 3600, 1)


def at_once(count, work):
    with ThreadPoolExecutor(count) as pool:
        return list(pool.map(work, range(count)))


def as_app(work, tenant_id):
    """Run work(connection) with the rights of the API, for people that no realm has."""

    async def run():
        database = Database(dev.environment("api")["PHAROS_DATABASE_URL"])
        await database.open()
        try:
            async with database.company(tenant_id) as connection:
                return await work(connection)
        finally:
            await database.close()

    return asyncio.run(run())


# One yes, once


def test_ask_approve_and_use_once(people):
    device, sam = people["priya"].enroll(), people["sam"]
    made = request(device)
    assert made["status"] == "pending" and made["approvers"] == ["security"]
    assert made["url"] == f"http://127.0.0.1:47618/approvals/{made['approval_id']}"
    assert request(device) == made
    done = decide(sam, made, reason=f"it was {KEY}").json()
    assert done["status"] == "approved" and done["may_decide"] is False
    assert done["decisions"][0]["reason"] == "it was [SECRET]"
    assert done["effects"][0]["target"]["value"] == "files.example.net"
    assert KEY not in json.dumps(sql("SELECT reason FROM approval_decisions"))
    used = request(device)
    assert (used["status"], used["approval_id"]) == ("used", made["approval_id"])
    assert show(people["priya"], made).json()["used_at"]
    new = request(device)
    assert new["status"] == "pending" and new["approval_id"] != made["approval_id"]


def test_two_tries_at_the_same_moment_use_it_once(people):
    device = people["priya"].enroll()
    for number in range(5):
        made = request(device, f"a{number}")
        assert decide(people["sam"], made).status_code == 200
        contents = [body(device, f"a{number}") for _ in range(12)]
        answers = [one.json() for one in at_once(12, lambda n, c=contents: send(device, c[n]))]
        states = [one["status"] for one in answers]
        assert sorted(states) == ["pending"] * 11 + ["used"], states
        # And the others share one new request.
        assert len({one["approval_id"] for one in answers}) == 2


def test_two_first_tries_at_the_same_moment_make_one_request(people):
    device = people["priya"].enroll()
    contents = [body(device) for _ in range(8)]
    answers = at_once(8, lambda number: send(device, contents[number]).json())
    assert len({one["approval_id"] for one in answers}) == 1
    assert sql("SELECT count(*) FROM approval_news") == [(1,)]


def test_only_the_same_action_device_and_person(people):
    priya = people["priya"]
    device, second, other = priya.enroll(), priya.enroll(), people["leo"].enroll()
    made = request(device)
    decide(people["sam"], made)
    assert request(device, "b")["status"] == "pending"
    assert request(second)["status"] == "pending"
    assert request(other)["status"] == "pending"
    for name, change in {
        "person": {"requested_by": other.user_id},
        "company": {"tenant_id": people["gita"].tenant_id},
        "approved": {"status": "approved"},
    }.items():
        assert send(device, body(device, **change)).status_code == 422, name
    assert send(device, body(device, "c", approval_id=made["approval_id"])).status_code == 409
    assert request(device)["status"] == "used"  # none of them used it


def test_a_no_counts_on_every_device(people):
    first, second = people["priya"].enroll(), people["priya"].enroll()
    made = request(first)
    assert decide(people["sam"], made, "rejected").json()["expires_at"] == made["expires_at"]
    for device in (first, second):
        answer = request(device)
        assert (answer["status"], answer["approval_id"]) == ("rejected", made["approval_id"])
    age(made, "expires_at", "2 days")
    assert request(first)["status"] == "pending"


@pytest.mark.parametrize("before", [False, True])
def test_a_no_is_not_avoided_with_a_second_device(people, before):
    """Both devices asked before somebody said no to one of them."""
    first, second = people["priya"].enroll(), people["priya"].enroll()
    refused, other = request(first), request(second)
    assert refused["approval_id"] != other["approval_id"]
    if before:
        assert decide(people["sam"], other).status_code == 200
    assert decide(people["sam"], refused, "rejected").status_code == 200
    for device in (first, second):
        answer = request(device)
        assert (answer["status"], answer["approval_id"]) == ("rejected", refused["approval_id"])


# Time


def test_the_time_of_the_database_counts(people):
    device, sam = people["priya"].enroll(), people["sam"]
    late = request(device)
    age(late, "expires_at", "2 days")
    assert show(sam, late).json()["status"] == "expired"  # no program has changed the row
    assert sql("SELECT status FROM approvals") == [("pending",)]
    assert decide(sam, late).status_code == 409
    assert late["approval_id"] not in seen(sam) and listed(sam)["open"] == 0
    made = request(device)
    assert made["approval_id"] != late["approval_id"]
    decide(sam, made)
    age(made, "expires_at", "2 days")
    assert request(device)["status"] == "pending"
    # The worker writes it into the row, and later deletes it.
    states = "SELECT status FROM approvals ORDER BY requested_at"
    session = new_id("ses")
    device.send([device.action(session)])
    story(people["priya"], session, 1)
    assert sql(states) == [("expired",), ("expired",), ("pending",)]
    age(late, "requested_at", "401 days")
    assert show(sam, late).status_code == 404
    session = new_id("ses")
    device.send([device.action(session)])
    story(people["priya"], session, 1)
    assert sql("SELECT count(*) FROM approvals WHERE approval_id = $1", late["approval_id"]) == [
        (0,)
    ]
    # Its lines for the chat went with it.
    gone = "SELECT count(*) FROM approval_news WHERE approval_id = $1"
    assert sql(gone, late["approval_id"]) == [(0,)]


def test_the_hours_of_the_bundle(people, decision_program, tmp_path):
    device = people["priya"].enroll()
    normal = ROOT / "deploy/settings.example.json"
    rules = json.loads(normal.read_text(encoding="utf-8"))
    short = tmp_path / "settings.json"
    short.write_text(json.dumps(rules | {"approval_request_hours": 5, "approval_use_hours": 3}))
    policies = str(ROOT / "policies/builtin")
    dev.admin("publish", device.tenant_id, policies, str(short))
    try:
        made = request(device)
        at = show(people["priya"], made).json()["requested_at"]
        assert hours_between(at, made["expires_at"]) == 5
        done = decide(people["sam"], made).json()
        assert hours_between(done["decisions"][0]["decided_at"], done["expires_at"]) == 3
        assert done["policies"][0]["title"] != "flow.private_data_out"
    finally:
        dev.admin("publish", device.tenant_id, policies, str(normal))
    made = request(device, "b")
    at = show(people["priya"], made).json()["requested_at"]
    assert hours_between(at, made["expires_at"]) == 24


# Limits


def test_twenty_open_requests_also_at_the_same_moment(people):
    device = people["priya"].enroll()
    ready = request(device, "f")
    decide(people["sam"], ready)
    contents = [body(device, f"{number:x}0") for number in range(26)]
    with ThreadPoolExecutor(8) as pool:
        answers = list(pool.map(lambda one: send(device, one), contents))
    codes = [one.status_code for one in answers]
    assert (codes.count(200), codes.count(429)) == (20, 6)
    # What is there already still works, and the limit is one of each person.
    known = contents[codes.index(200)]
    assert send(device, known).json()["status"] == "pending"
    assert request(device, "f")["status"] == "used"
    assert request(people["leo"].enroll())["status"] == "pending"


def test_two_hundred_new_requests_in_a_day(people):
    device = people["priya"].enroll()
    made = request(device)
    sql(
        """INSERT INTO approvals (tenant_id, approval_id, status, requested_by, device_id,
               session_id, action_id, action_hash, summary, context, policy_ids, approvers,
               requested_at, expires_at)
           SELECT tenant_id, 'apr_' || lpad(number::text, 26, '0'), 'rejected', requested_by,
               device_id, session_id, action_id,
               'sha256:' || lpad(number::text, 64, 'f'), summary, context, policy_ids, approvers,
               requested_at, expires_at
           FROM approvals CROSS JOIN generate_series(1, 199) AS number"""
    )
    assert send(device, body(device, "b")).status_code == 429
    assert request(device)["approval_id"] == made["approval_id"]
    sql("UPDATE approvals SET requested_at = requested_at - interval '25 hours'")
    assert request(device, "b")["status"] == "pending"


# Who decides


def test_who_may_see_and_decide(people):
    made = request(people["priya"].enroll(), approvers=["security", "finance"])
    nothing = decide(people["sam"], {"approval_id": new_id("apr")})
    assert nothing.status_code == 404
    # Priya is in the group finance, but it is her request. Gita has the role elsewhere.
    for name in ("priya", "leo", "ada", "gita", "noor"):
        answer = decide(people[name], made)
        assert (answer.status_code, answer.json()) == (404, nothing.json()), name
    for name in ("leo", "ada", "gita", "noor"):
        answer = show(people[name], made)
        assert (answer.status_code, answer.json()) == (404, nothing.json()), name
        for box in ("to_decide", "mine", "decided"):
            assert listed(people[name], box=box) == {
                "approvals": [],
                "open": 0,
                "next_cursor": None,
            }
    assert show(people["priya"], made).json()["may_decide"] is False
    assert show(people["sam"], made).json()["may_decide"] is True
    assert sql("SELECT count(*) FROM approval_decisions") == [(0,)]


def test_a_device_never_decides_and_a_person_never_uses(people):
    device = people["priya"].enroll()
    made = request(device)
    reader = people["sam"].enroll()  # not even the device of somebody who may decide
    for one in (device, reader):
        path = f"{one.server.url}/api/v1/approvals"
        headers = {"Authorization": f"Bearer {one.token()}"}
        for method, more in (
            ("GET", ""),
            ("GET", f"/{made['approval_id']}"),
            ("POST", f"/{made['approval_id']}/decision"),
        ):
            answer = httpx.request(
                method,
                path + more,
                headers=headers,
                json={"decision": "approved", "reason": None} if method == "POST" else None,
                timeout=30,
            )
            assert answer.status_code == 401
    for name in ("priya", "sam"):
        assert send(device, body(device), token=people[name].token).status_code == 401
    assert request(device) == made


def test_self(people):
    device = people["priya"].enroll()
    made = request(device, approvers=["self"])
    for name in ("sam", "leo", "ada"):
        assert show(people[name], made).status_code == 404
        assert decide(people[name], made).status_code == 404
    assert seen(people["priya"]) == [made["approval_id"]]
    assert decide(people["priya"], made).json()["status"] == "approved"
    assert request(device)["status"] == "used"
    assert sql("SELECT count(*) FROM approval_news") == [(0,)]


def test_two_groups_decide_at_the_same_moment(people):
    device = people["priya"].enroll()
    for number in range(5):
        made = request(device, f"a{number}", approvers=["sales", "security"])
        pair = (people["leo"], people["sam"])
        answers = at_once(2, lambda n, m=made, p=pair: decide(p[n], m))
        assert [one.status_code for one in answers] == [200, 200]
        assert sorted(one.json()["status"] for one in answers) == ["approved", "pending"]
        assert decide(people["leo"], made).status_code == 409
        news = "SELECT approver, kind FROM approval_news WHERE approval_id = $1 ORDER BY news_id"
        groups = ("sales", "security")
        assert sorted(sql(news, made["approval_id"])) == sorted(
            (group, kind) for group in groups for kind in ("requested", "closed")
        )


def test_a_yes_and_a_no_at_the_same_moment(people):
    device = people["priya"].enroll()
    for number in range(5):
        made = request(device, f"a{number}")
        words = ("approved", "rejected")
        answers = at_once(2, lambda n, m=made, w=words: decide(people["sam"], m, w[n]))
        assert sorted(one.status_code for one in answers) == [200, 409]
        won = next(one.json() for one in answers if one.status_code == 200)
        assert show(people["priya"], made).json()["status"] == won["status"]


def test_one_decision_for_all_own_groups(people):
    """Nobody in the pretend companies is in two groups, so this one calls the function."""
    device = people["priya"].enroll()
    made = request(device, approvers=["finance", "sales", "security"])
    assert decide(people["leo"], made).json()["status"] == "pending"
    leo = people["leo"].get("/api/v1/me").json()["user"]["id"]
    both = Person(device.tenant_id, leo, ("finance", "security", "self"), frozenset())

    async def work(connection):
        return await approvals.decide(
            connection, made["approval_id"], both, "approved", None, "slack"
        )

    done = as_app(work, device.tenant_id)
    assert done["status"] == "approved"
    found = {one["approver"]: one["from"] for one in done["decisions"]}
    assert found == {"finance": "slack", "sales": "dashboard", "security": "slack"}
    assert request(device)["status"] == "used"


def test_the_lists_and_the_log(people):
    device, sam = people["priya"].enroll(), people["sam"]
    made = [request(device, f"b{number}")["approval_id"] for number in range(5)]
    found, query = [], {"limit": 2}
    while True:
        page = listed(sam, **query)
        assert page["open"] == 5
        found += [one["approval_id"] for one in page["approvals"]]
        if not page["next_cursor"]:
            break
        query["cursor"] = page["next_cursor"]
    assert found == made[::-1]
    assert seen(people["priya"], box="mine") == found
    decide(sam, {"approval_id": made[0]})
    assert seen(sam, box="decided") == made[:1]
    assert made[0] not in seen(sam)
    show(sam, {"approval_id": made[1]})
    show(people["priya"], {"approval_id": made[1]})  # her own one is not written down
    reader = sam.get("/api/v1/me").json()["user"]["id"]
    log = "SELECT action, user_id, owner_id FROM access_log WHERE approval_id = $1"
    assert sql(log, made[0]) == [("decide_approval", reader, device.user_id)]
    assert sql(log, made[1]) == [("open_approval", reader, device.user_id)]
    read = "SELECT count(*) FROM access_log WHERE action = 'list_approvals' AND user_id = $1"
    assert sql(read, reader)[0][0] > 0
    assert "sha256" not in show(sam, {"approval_id": made[1]}).text


def test_the_database_guards_by_itself(people):
    device = people["priya"].enroll()
    made = request(device)
    tables = ("approvals", "approval_decisions", "approval_news")

    async def run():
        connection = await asyncpg.connect(dev.environment("api")["PHAROS_DATABASE_URL"])
        try:
            choose = "SELECT set_config('pharos.tenant_id', $1, false)"
            for company in ("", people["gita"].tenant_id):
                await connection.execute(choose, company)
                for table in tables:
                    count = f"SELECT count(*) FROM {table}"  # noqa: S608
                    assert await connection.fetchval(count) == 0
                assert await connection.execute("DELETE FROM approvals") == "DELETE 0"
                assert await connection.execute("UPDATE approvals SET status = 'x'") == "UPDATE 0"
            for command in (
                "UPDATE approvals SET action_hash = 'x'",
                "UPDATE approvals SET requested_by = 'x'",
                "UPDATE approvals SET approvers = '{self}'",
                "UPDATE approval_decisions SET decision = 'approved'",
                "DELETE FROM approval_decisions",
                "UPDATE approval_news SET approver = 'x'",
            ):
                with pytest.raises(asyncpg.InsufficientPrivilegeError):
                    await connection.execute(command)
        finally:
            await connection.close()

    asyncio.run(run())
    assert request(device) == made
