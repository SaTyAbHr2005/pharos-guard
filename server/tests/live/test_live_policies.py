"""Changes of policies with the real databases and the real pharos-decision."""

import asyncio
import json
from concurrent.futures import ThreadPoolExecutor

import asyncpg
import pytest
from conftest import ROOT, dev, now
from test_live import sql, story
from test_live_privacy import call, id_of

from pharos_server.contracts import Bundle, decode
from pharos_server.envelopes import BUNDLE, open_envelope, public_key
from pharos_server.ids import new_id

pytestmark = pytest.mark.live
NOTE = "The team asked for this"
OUT = "flow.private_data_out"
POLICIES, RULES = ROOT / "policies/builtin", ROOT / "deploy/settings.example.json"


@pytest.fixture(autouse=True)
def built_in(server, people, decision_program):
    """Start with the policies that come with Pharos, and leave them for the next test."""
    tenant_id = people["ada"].tenant_id

    def tidy():
        # A published change belongs to its bundle, and both stay.
        sql("DELETE FROM policy_changes WHERE status <> 'published'")
        dev.admin("publish", tenant_id, str(POLICIES), str(RULES))

    tidy()
    yield
    tidy()


def wanted(kind="set", **more):
    names = ("policy_id", "mode", "form", "cedar", "restore_version")
    return {"kind": kind, **dict.fromkeys(names), "note": NOTE, **more}


def stops_everything(name="company.live_test", more="", title="Nothing leaves"):
    """A policy that stops everything that would be sent out."""
    return f"""@id("{name}")
@title("{title}")
@what("Pharos stopped this.")
@why("A test needs it.")
@next("Wait for its end.")
forbid (principal, action == Pharos::Action::"send_external", resource){more};"""


def new_policy(**more):
    text = {"policy_id": "company.live_test", "mode": "enforce", "cedar": stops_everything()}
    return wanted(**{**text, **more})


def ok(answer, status=200):
    assert answer.status_code == status, answer.text
    return answer.json()


def path(change, step=""):
    return f"/policy-changes/{change['change_id']}{step}"


def draft(person, content):
    return ok(call(person, "POST", "/policy-changes", content), 201)


def sent(person, content):
    change = draft(person, content)
    if content["kind"] != "restore":
        ok(call(person, "POST", path(change, "/test"), {"days": 7}))
    return ok(call(person, "POST", path(change, "/send")))


def version_of(person):
    return ok(person.get("/api/v1/policies"))["bundle_version"]


def decide(person, change, seen, decision="published", answer=None):
    content = {"decision": decision, "answer": answer, "seen_version": seen}
    return call(person, "POST", path(change, "/decision"), content)


def bundle_of(device):
    """Read the newest bundle as an edge does."""
    keys = [public_key(one) for one in device.enrolled["signing_keys"]]
    return decode(Bundle, open_envelope(device.bundle().content).verify(BUNDLE, keys))


def question(device, session, value="files.example.net", basis=True, **parts):
    """An action that sends something, as an edge of now records it."""
    event = device.action(session, "only for this test")
    target = {"kind": "domain", "value": value, "labels": []}
    event["effects"] = [{"type": "send_external", "target": target, "certainty": "exact"}]
    if basis:
        event["schema_version"] = "1.1"
        event["basis"] = {
            "labels": [], "recent": {}, "asked": [False], "to_its_subject": False,
            "degraded": False, "removable": None,
        }  # fmt: skip
    return {**event, **parts}


# The whole way


def test_from_a_draft_to_a_device_and_back(people):
    ada, sam = people["ada"], people["sam"]
    device = people["priya"].enroll()
    first = bundle_of(device)
    assert version_of(ada) == first.bundle_version
    change = draft(ada, new_policy())
    assert change["before"] == [] and change["after"][0]["result"] == "block"
    assert change["title"] == "Nothing leaves" and change["stale"] is False
    assert call(sam, "GET", path(change)).status_code == 404  # nobody else sees a draft
    assert call(ada, "POST", path(change, "/send")).status_code == 409  # nobody tested it
    test = ok(call(ada, "POST", path(change, "/test"), {"days": 7}))
    assert test["bundle_version"] == first.bundle_version
    waiting = ok(call(ada, "POST", path(change, "/send")))
    assert waiting["status"] == "waiting" and waiting["test"] == test and waiting["sent_at"]
    shown = ok(sam.get("/api/v1/policies"))
    assert shown["waiting"] >= 1 and shown["bundle_version"] == first.bundle_version
    assert ok(call(sam, "GET", path(change)))["may_decide"] is True
    done = ok(decide(sam, change, first.bundle_version))
    assert (done["status"], done["bundle_version"]) == ("published", first.bundle_version + 1)

    second = bundle_of(device)
    assert second.bundle_version == first.bundle_version + 1
    assert second.settings == first.settings and second.signing_keys == first.signing_keys
    assert [one.id for one in second.policies] == [
        *(one.id for one in first.policies), "company.live_test"
    ]  # fmt: skip
    assert device.send([]).json()["bundle_version"] == second.bundle_version
    words = "SELECT title FROM policy_words WHERE policy_id = 'company.live_test'"
    assert sql(words) == [("Nothing leaves",)]
    (newest, *_) = ok(ada.get("/api/v1/policies/versions", limit=1))["versions"]
    assert newest["change"]["change_id"] == change["change_id"]
    assert newest["policies"] == len(second.policies)

    # Back again, under a new number and with two people
    back = sent(ada, wanted("restore", restore_version=first.bundle_version))
    assert [one["id"] for one in back["before"]] == ["company.live_test"] and back["after"] == []
    assert decide(ada, back, second.bundle_version).status_code == 403
    ok(decide(sam, back, second.bundle_version))
    third = bundle_of(device)
    assert third.bundle_version == second.bundle_version + 1
    assert third.policies == first.policies
    kept = ok(call(ada, "GET", path(change)))
    assert [one["id"] for one in kept["after"]] == ["company.live_test"] and not kept["stale"]


def test_the_form_comes_back_with_its_text(people):
    ada, sam = people["ada"], people["sam"]
    form = {
        "about": "actions", "effects": ["send_external"], "labels": ["secret"],
        "targets": {"match": "not_in", "patterns": ["example.com"]}, "tools": None,
        "agents": None, "groups": None, "more_than": None, "result": "ask",
        "approver": "security", "title": "Secrets stay here", "what": "Pharos stopped this.",
        "why": "It would send a secret.", "next": "Ask the security team.",
    }  # fmt: skip
    change = sent(ada, wanted(mode="silent", form=form))
    assert change["policy_id"].startswith("company.secrets_stay_here") and change["form"] == form
    ok(decide(sam, change, version_of(sam)))
    found = {one["id"]: one for one in ok(ada.get("/api/v1/policies"))["policies"]}
    mine = found[change["policy_id"]]
    assert mine["form"] == form and mine["cedar"] == change["cedar"]
    assert (mine["mode"], mine["result"], mine["approver"]) == ("silent", "ask", "security")
    assert mine["built_in"] is False and found[OUT]["built_in"] is True
    silent = ok(ada.get("/api/v1/policies/silent"))["policies"]
    assert change["policy_id"] in [one["id"] for one in silent]
    templates = ok(ada.get("/api/v1/policy-templates"))
    assert len(templates["templates"]) == 8 and templates["built_in"] == []


# Two people


def test_one_person_alone_fails(people):
    ada, version = people["ada"], version_of(people["ada"])
    change = sent(ada, new_policy())
    assert decide(ada, change, version).status_code == 403
    assert decide(ada, change, version, "refused", "Not a good idea").status_code == 403
    for name in ("priya", "mira"):
        assert decide(people[name], change, version).status_code == 403
    assert version_of(ada) == version
    refused = ok(decide(people["sam"], change, version, "refused", "Not a good idea"))
    assert refused["status"] == "refused" and version_of(ada) == version
    assert decide(people["sam"], change, version).status_code == 409


def as_api(tenant_id, work):
    """Do something as the database user of the API, in one transaction of this company."""

    async def run():
        connection = await asyncpg.connect(dev.environment("api")["PHAROS_DATABASE_URL"])
        try:
            async with connection.transaction():
                await connection.execute(
                    "SELECT set_config('pharos.tenant_id', $1, true)", tenant_id
                )
                return await work(connection)
        finally:
            await connection.close()

    return asyncio.run(run())


NEW_BUNDLE = """INSERT INTO bundles (tenant_id, bundle_version, envelope)
    SELECT tenant_id, max(bundle_version) + 1, 'x' FROM bundles WHERE tenant_id = $1
    GROUP BY tenant_id"""


def test_the_database_wants_two_people_as_well(people):
    ada, sam = people["ada"], people["sam"]
    tenant_id, maker, other = ada.tenant_id, id_of(ada), id_of(sam)
    version = version_of(ada)
    waiting, untested = sent(ada, new_policy()), draft(ada, new_policy())
    publish = """UPDATE policy_changes SET status = 'published', decided_by = $3, before = '[]',
        after = '[]', bundle_version = $4 WHERE tenant_id = $1 AND change_id = $2"""

    def fails(*steps, error=asyncpg.InsufficientPrivilegeError):
        async def work(connection):
            for query, *values in steps:
                await connection.execute(query, *values)

        with pytest.raises(error):
            as_api(tenant_id, work)
        assert version_of(ada) == version

    mine = (tenant_id, waiting["change_id"])
    fails((NEW_BUNDLE, tenant_id))
    # The same person, another number, and no bundle at all
    fails((publish, *mine, maker, version + 1), error=asyncpg.CheckViolationError)
    fails((publish, *mine, other, version + 2), (NEW_BUNDLE, tenant_id))
    fails((publish, *mine, other, version + 1), error=asyncpg.ForeignKeyViolationError)
    for change in ("cedar = 'x'", "note = 'something else'", "status = 'draft'"):
        fails(
            (f"UPDATE policy_changes SET {change} WHERE tenant_id = $1 AND change_id = $2", *mine)  # noqa: S608
        )
    # A draft that nobody tested, or that nobody sent
    own = (tenant_id, untested["change_id"])
    fails(("""UPDATE policy_changes SET status = 'waiting'
              WHERE tenant_id = $1 AND change_id = $2""", *own))  # fmt: skip
    fails((publish, *own, other, version + 1))
    # An old decision cannot be used again.
    ok(decide(sam, waiting, version))
    version += 1
    fails((NEW_BUNDLE, tenant_id))
    for change in ("answer = 'x'", "test = NULL", "status = 'waiting'"):
        fails(
            (f"UPDATE policy_changes SET {change} WHERE tenant_id = $1 AND change_id = $2", *mine)  # noqa: S608
        )


def test_the_time_of_a_decision_is_the_one_of_the_database(people):
    ada, sam = people["ada"], people["sam"]
    change = sent(ada, new_policy())
    before = now(-5)
    done = ok(decide(sam, change, version_of(sam), "refused", "Not a good idea"))
    assert before < done["decided_at"] < now(5) and change["made_at"] < done["decided_at"]


def test_a_changed_bundle_is_refused(people):
    ada, sam = people["ada"], people["sam"]
    dev.admin("publish", ada.tenant_id, str(POLICIES), str(RULES))  # so there is an older one
    version = version_of(ada)
    change = sent(ada, new_policy())
    where = "WHERE tenant_id = $1 AND bundle_version = $2"
    this = (ada.tenant_id, version)
    ((good,),) = sql(f"SELECT envelope FROM bundles {where}", *this)  # noqa: S608
    ((older,),) = sql(f"SELECT envelope FROM bundles {where}", this[0], version - 1)  # noqa: S608
    envelope = json.loads(good)
    payload = json.loads(older)["payload"]
    set_row = f"UPDATE bundles SET envelope = $3 {where}"  # noqa: S608
    try:
        for wrong in (json.dumps(envelope | {"payload": payload}), older, "x"):
            sql(set_row, *this, wrong)
            assert decide(sam, change, version).status_code == 503
            assert ada.get("/api/v1/policies").status_code == 503
            assert call(ada, "POST", "/policy-changes", new_policy()).status_code == 503
            assert sql("SELECT max(bundle_version) FROM bundles WHERE tenant_id = $1", this[0]) == [
                (version,)
            ]
    finally:
        sql(set_row, *this, good)
    ok(decide(sam, change, version))


def test_two_decisions_at_the_same_time(people):
    ada, sam = people["ada"], people["sam"]
    version = version_of(ada)
    first = sent(ada, new_policy())
    second = sent(ada, wanted(policy_id=OUT, mode="silent"))
    with ThreadPoolExecutor(8) as pool:
        tries = [pool.submit(decide, sam, one, version) for one in (first, second) * 4]
        found = sorted(one.result().status_code for one in tries)
    assert found == [200] + [409] * 7
    assert version_of(ada) == version + 1
    count = """SELECT count(*) FROM policy_changes WHERE tenant_id = $1 AND bundle_version = $2"""
    assert sql(count, ada.tenant_id, version + 1) == [(1,)]


def test_an_operator_at_the_same_time(people):
    """However it ends, nothing gets lost and nobody sees an error of the server."""
    ada, sam = people["ada"], people["sam"]
    version = version_of(ada)
    change = sent(ada, new_policy())
    with ThreadPoolExecutor(2) as pool:
        operator = pool.submit(
            dev.admin, "publish", ada.tenant_id, str(POLICIES), str(RULES)
        )  # fmt: skip
        answer = pool.submit(decide, sam, change, version).result()
        last = int(operator.result())
    assert answer.status_code in (200, 409), answer.text
    assert last == version + (2 if answer.status_code == 200 else 1)
    assert version_of(ada) == last


def test_a_stale_change(people):
    ada, sam = people["ada"], people["sam"]
    silent = sent(ada, wanted(policy_id=OUT, mode="silent"))
    gone = sent(ada, wanted("remove", policy_id=OUT))
    ok(decide(sam, silent, version_of(sam)))
    assert ok(call(sam, "GET", path(gone)))["stale"] is True
    assert decide(sam, gone, version_of(sam)).status_code == 409
    assert decide(sam, gone, version_of(sam) - 1).status_code == 409
    ok(call(ada, "POST", path(gone, "/withdraw")))


# Another company


def test_another_company_sees_nothing(people):
    ada, gita = people["ada"], people["gita"]
    change = sent(ada, new_policy(note="only for acme"))
    assert call(gita, "GET", path(change)).status_code == 404
    for step, content in (
        ("/test", {"days": 7}), ("/send", None), ("/withdraw", None),
        ("/decision", {"decision": "published", "answer": None, "seen_version": 1}),
    ):  # fmt: skip
        assert call(gita, "POST", path(change, step), content).status_code == 404, step
    for place in ("/policy-changes?status=all", "/policies", "/policies/versions?limit=100"):
        found = call(gita, "GET", place)
        assert found.status_code == 200 and change["change_id"] not in found.text
        assert "only for acme" not in found.text and "company.live_test" not in found.text

    async def count(connection):
        return await connection.fetchval("SELECT count(*) FROM policy_changes")

    assert as_api(ada.tenant_id, count) >= 1
    assert as_api(gita.tenant_id, count) == 0


# Tests of a change


def test_what_a_change_would_have_done(people):
    ada, place = people["ada"], f"{new_id('ses')[4:].lower()}.example.net"
    change = draft(
        ada,
        new_policy(
            mode="silent",
            cedar=stops_everything(more=f' when {{ resource.value == "{place}" }}'),
        ),
    )
    names = ("priya", "leo", "sam", "ada", "mira", "omar")
    before = ok(call(ada, "POST", path(change, "/test"), {"days": 7}))
    assert before["changed"] == 0
    for number, name in enumerate(names):
        device, session = people[name].enroll(), new_id("ses")
        events = [question(device, session, place), question(device, session, place)]
        events += [question(device, session), question(device, session, place, basis=False)]
        ok(device.send(events))
        story(people[name], session, 4)
        found = ok(call(ada, "POST", path(change, "/test"), {"days": 7}))
        # It is new and silent, so it is tested as if it was enforced.
        assert found["changed"] == 2 * (number + 1) and found["sessions"] == number + 1
        assert found["asked"] - before["asked"] == 3 * (number + 1)
        assert found["unknown"] - before["unknown"] == number + 1
        assert found["few_people"] is (number < 4)
        assert found["outcomes"] == [
            {"before": "allow", "after": "block", "count": found["changed"]}
        ]  # fmt: skip
        assert found["places"] == ([] if number < 4 else [{"name": place, "count": 2 * number + 2}])
    assert found["agents"] == [{"name": "codex", "count": 12}]
    assert found["effects"] == [{"name": "send_external", "count": 12}]
    assert sum(one["count"] for one in found["by_day"]) == 12
    assert "usr_" not in json.dumps(found) and "ses_" not in json.dumps(found)
    lines = ok(people["mira"].get("/api/v1/access-log", action="test_policy", limit=7))["lines"]
    assert {one["change_id"] for one in lines} == {change["change_id"]}
    assert all(one["about"] == [] and one["by"]["id"] == id_of(ada) for one in lines)


def test_what_silent_mode_would_not_stop_any_more(people):
    ada, device, session = people["ada"], people["leo"].enroll(), new_id("ses")
    change = draft(ada, wanted(policy_id=OUT, mode="silent"))
    gone = draft(ada, wanted("remove", policy_id=OUT))
    tests = [ok(call(ada, "POST", path(one, "/test"), {"days": 7})) for one in (change, gone)]
    event = question(device, session)
    event["basis"] |= {"labels": ["confidential"]}
    ok(device.send([event]))
    story(people["leo"], session, 1)
    for one, before in zip((change, gone), tests, strict=True):
        after = ok(call(ada, "POST", path(one, "/test"), {"days": 7}))
        assert after["changed"] == before["changed"] + 1
        assert {"before": "ask_others", "after": "allow"}.items() <= after["outcomes"][0].items()


def test_one_wrong_event_does_not_stop_a_test(people):
    ada, device, session = people["ada"], people["leo"].enroll(), new_id("ses")
    change = draft(ada, wanted(policy_id=OUT, mode="silent"))
    before = ok(call(ada, "POST", path(change, "/test"), {"days": 7}))
    wrong = question(device, session)
    wrong["basis"] |= {"asked": [True, False, True]}
    ok(device.send([wrong, question(device, session)]))
    story(people["leo"], session, 2)
    after = ok(call(ada, "POST", path(change, "/test"), {"days": 7}))
    assert after["asked"] == before["asked"] + 1 and after["unknown"] == before["unknown"] + 1


def test_an_answer_that_went_through_counts(people):
    """It has no verdict, because nothing happened to it."""
    ada, device, session = people["ada"], people["leo"].enroll(), new_id("ses")
    tool = f"find_{session[4:].lower()}"
    text = stops_everything(more=f' when {{ context.tool_name == "{tool}" }}').replace(
        "send_external", "receive_result"
    )
    change = draft(ada, new_policy(cedar=text))
    event = question(device, session)
    event |= {
        "event_type": "action_finished", "checkpoint": "post_tool_call", "effects": [],
        "tool": {"kind": "function", "name": tool, "mcp_server": None}, "verdict": None,
        "enforcement": None, "outcome": {"status": "succeeded", "duration_ms": 5},
    }  # fmt: skip
    event["agent"]["connector"] = "langchain"
    event["basis"]["asked"] = []
    ok(device.send([event]))
    story(people["leo"], session, 1)
    found = ok(call(ada, "POST", path(change, "/test"), {"days": 7}))
    assert found["outcomes"] == [{"before": "allow", "after": "block", "count": 1}]


def test_a_policy_about_one_person_cannot_be_tested(people):
    ada = people["ada"]
    more = f' when {{ principal == Pharos::User::"{id_of(people["priya"])}" }}'
    change = draft(ada, new_policy(cedar=stops_everything(more=more)))
    assert call(ada, "POST", path(change, "/test"), {"days": 7}).status_code == 422
    assert call(ada, "POST", path(change, "/send")).status_code == 409


def test_silent_results(people):
    ada, sam = people["ada"], people["sam"]
    change = sent(ada, wanted(policy_id=OUT, mode="silent"))
    done = ok(decide(sam, change, version_of(sam)))
    version = done["bundle_version"]

    def results():
        found = ok(ada.get("/api/v1/policies/silent", days=7))["policies"]
        return next(one for one in found if one["id"] == OUT)

    none = results()
    assert (none["changed"], none["few_people"]) == (0, True)
    ((published,),) = sql(
        "SELECT created_at FROM bundles WHERE tenant_id = $1 AND bundle_version = $2",
        ada.tenant_id,
        version,
    )
    assert none["since"][:19] == published.isoformat()[:19]
    names = ("priya", "leo", "sam", "ada", "mira")
    for number, name in enumerate(names):
        device, session = people[name].enroll(), new_id("ses")
        events = [question(device, session) for _ in range(3)]
        for one, decided_with in zip(events, (version, version, version - 1), strict=True):
            one["verdict"] |= {"silent_policy_ids": [OUT], "bundle_version": decided_with}
        ok(device.send(events))
        story(people[name], session, 3)
        found = results()
        # The one with the older number was decided before the policy was silent.
        assert (found["changed"], found["sessions"]) == (2 * (number + 1), number + 1)
        assert found["few_people"] is (number < 4)
    assert found["agents"] == [{"name": "codex", "count": 10}]
    assert found["effects"] == [{"name": "send_external", "count": 10}]
    assert sum(one["count"] for one in found["by_day"]) == 10
    lines = ok(people["mira"].get("/api/v1/access-log", action="silent_results", limit=1))["lines"]
    assert lines[0]["by"]["id"] == id_of(ada)


def test_drafts_that_the_engine_refuses(people):
    ada = people["ada"]
    for text in ("permit (", stops_everything("company.other"), stops_everything(title="")):
        answer = call(ada, "POST", "/policy-changes", new_policy(cedar=text))
        assert answer.status_code == 422 and answer.json()["problems"], text
    zero = call(ada, "POST", "/policy-changes", new_policy(cedar=stops_everything() + "\0"))
    assert zero.status_code == 422


def test_the_own_work_is_in_the_export(people):
    ada, sam = people["ada"], people["sam"]
    sql("DELETE FROM access_log WHERE action = 'export_own'")  # there is a limit for a day
    change = sent(ada, new_policy())
    ok(decide(sam, change, version_of(sam), "refused", "Not a good idea"))
    for person, decision, reason in (
        (ada, "drafted", NOTE), (sam, "refused", "Not a good idea")
    ):  # fmt: skip
        answer = call(person, "POST", "/me/export")
        lines = [json.loads(one) for one in answer.text.splitlines()]
        assert lines[-1] == {"type": "end", "complete": True}
        (found,) = [one for one in lines if one.get("change_id") == change["change_id"]]
        assert (found["type"], found["decision"], found["reason"]) == ("decision", decision, reason)
