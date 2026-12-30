"""A pretend Copilot Studio against the real pharos-decision, server, workers and databases."""

import json
import secrets
import sys
import time
from uuid import uuid4

import httpx
import pytest
from conftest import ROOT, Program, dev, free_port, wait_for
from test_live import sql, story
from test_live_vendors import POLICIES, REASON, RULES

from pharos_server.ids import new_id
from pharos_server.workers import vendor_late

sys.path.insert(0, str(ROOT / "testbed/src"))
from pharos_testbed import studio_cloud as sim  # noqa: E402

pytestmark = pytest.mark.live
SERVER = f"copilot:{sim.ENVIRONMENT}/{sim.AGENT}"
FIND, SEND, ODD = sim.tool("Find customer"), sim.tool("Send file"), sim.tool("Something else")


class Vendor:
    """pharos-decision for the company acme, and the two pretend parts of Microsoft."""

    def __init__(self, program, folder, server, entra, keys):
        inner, outer = free_port(), free_port()
        self.url, self.entra = f"http://127.0.0.1:{inner}", entra
        self.company = server.companies["acme"][0]
        self.address = f"http://127.0.0.1:{outer}/copilot-studio/{self.company}"
        agreed = {"tenant": sim.TENANT, "audiences": [sim.AUDIENCE], "apps": [sim.APP]}
        file = folder / "vendors.json"
        file.write_text(json.dumps({self.company: {"copilot_studio": agreed}}))
        self.program = Program(
            "decision",
            [str(program)],
            self.url + "/health/live",
            PHAROS_DECISION_ADDRESS=f"127.0.0.1:{inner}",
            PHAROS_VENDOR_ADDRESS=f"127.0.0.1:{outer}",
            PHAROS_VENDORS_FILE=str(file),
            PHAROS_API_URL=server.url,
            PHAROS_ENTRA_URL=keys,
        )
        self.studio = sim.Studio(entra, self.address)

    def ask(self, talk, tool, values, **agent):
        answer = self.studio.send(talk.wants(tool, values, **agent))
        assert answer.status == 200 and answer.seconds < 1, answer
        return answer


@pytest.fixture(scope="module")
def vendor(server, built_decision, tmp_path_factory):
    entra, patch = sim.Entra(), pytest.MonkeyPatch()
    with entra.serve() as keys:
        made = Vendor(built_decision, tmp_path_factory.mktemp("studio"), server, entra, keys)
        made.program.start()
        patch.setenv("PHAROS_DECISION_URL", made.url)
        rules = json.loads(RULES.read_text(encoding="utf-8"))
        rules["mcp_tools"] = [
            {
                "server": SERVER,
                "tool": f"{one['name']} [{one['id']}]",
                "effects": [effect],
                "labels": labels,
            }
            for one, effect, labels in (
                (FIND, "read", ["personal_data"]),
                (SEND, "send_external", []),
            )
        ]  # fmt: skip
        file = tmp_path_factory.mktemp("rules") / "rules.json"
        file.write_text(json.dumps(rules))
        try:
            dev.admin("publish", made.company, str(POLICIES), str(file))
            wait_for(lambda: made.studio.send(b"", "validate").status == 200, 60)
            wait_for(lambda: made.studio.send(sim.Talk().wants(FIND, {})).blocked is False, 60)
            yield made
            dev.admin("publish", made.company, str(POLICIES), str(RULES))
        finally:
            patch.undo()
            made.program.stop()


def session_of(tenant_id, talk):
    """Return the session and the person of a conversation, after its first event."""

    def look():
        return sql(
            """SELECT session_id, user_id
               FROM sessions JOIN vendor_people USING (tenant_id, user_id)
               WHERE tenant_id = $1 AND vendor = 'copilot_studio' AND vendor_user_id = $2
               AND device_ids @> ARRAY[device_id]""",
            tenant_id,
            f"{sim.TENANT}/{talk.user}" if talk.user else "",
        )

    return wait_for(look)[0]


def test_an_agent_becomes_a_story(vendor, people):
    sam, talk = people["sam"], sim.Talk().says("Which customers wrote to us?")
    assert vendor.ask(talk, FIND, {"week": 52}).blocked is False
    talk.got(FIND, "Three of them.").answers("Three customers wrote.").says("Send me the list.")
    blocked = vendor.ask(talk, SEND, {"name": "customers"})
    assert blocked.blocked and "rivate" in blocked.reason and blocked.body["reasonCode"] in (1, 2)
    assert json.loads(blocked.body["diagnostics"])["verdict_id"].startswith("ver_")
    session, _ = session_of(sam.tenant_id, talk)
    found = story(sam, session, 4, REASON)
    assert found["in_cloud"] is True and found["events_missing"] == 0
    assert found["session"]["agent"] == "copilot_studio"
    assert [one["kind"] for one in found["steps"]] == ["prompt", "action", "prompt", "action"]
    first, last = found["steps"][1], found["steps"][3]
    assert first["tool"]["name"] == "Find customer [find-customer]" and first["result"] == "ran"
    assert last["result"] == "stopped" and "personal_data" in found["session"]["labels"]


def test_a_token_for_something_else_is_refused(vendor):
    talk = sim.Talk().says("Hello")
    for changes in (
        {"aud": "https://graph.microsoft.com"}, {"azp": str(uuid4())}, {"tid": str(uuid4())},
        {"iss": f"{sim.LOGIN}/{uuid4()}/v2.0"}, {"exp": int(time.time()) - 900}, {"scp": "x"},
    ):  # fmt: skip
        answer = vendor.studio.send(talk.wants(FIND, {}), token=vendor.entra.token(**changes))
        assert (answer.status, answer.blocked) == (401, None), changes
    stranger = sim.Entra()
    stranger.name = vendor.entra.name  # the right name of a key, and another key
    assert vendor.studio.send(talk.wants(FIND, {}), token=stranger.token()).status == 401
    old = vendor.entra.token(
        iss=f"https://sts.windows.net/{sim.TENANT}/", ver="1.0", azp=None, appid=sim.APP
    )
    assert vendor.studio.send(talk.wants(FIND, {}), token=old).blocked is False


def test_what_cannot_be_read_is_a_block(vendor):
    for body in (b"", b"{}", b"[" * 20_000, b'{"plannerContext": {}}', b" " * (17 << 20)):
        answer = vendor.studio.send(body)
        assert (answer.status, answer.blocked, answer.body["reasonCode"]) == (200, True, 4)
    other = vendor.ask(sim.Talk().says("Hello"), FIND, {}, tenantId=str(uuid4()))
    assert other.blocked


def test_a_name_alone_proves_nothing(vendor):
    talk = sim.Talk().says("Hello")
    assert vendor.ask(talk, sim.tool("Find customer", "other-id"), {}).blocked
    assert vendor.ask(talk, FIND, {}, id=str(uuid4())).blocked  # the same tool of another agent


def test_a_secret_in_a_message_stops_the_tool(vendor):
    made_up = "ghp_" + "a1B2c3D4e5F6" * 3
    talk = sim.Talk().says(f"Log in with {made_up}")
    for _ in range(2):
        answer = vendor.ask(talk, FIND, {})
        assert answer.blocked and made_up not in json.dumps(answer.body)
    assert vendor.ask(sim.Talk(user=talk.user).says("Hello"), FIND, {}).blocked is False


def test_who_somebody_is(vendor, people):
    priya, user = people["priya"], str(uuid4())
    me = priya.get("/api/v1/me").json()["user"]["id"]
    sql("UPDATE users SET directory_id = $2 WHERE user_id = $1", me, f"{sim.TENANT}/{user}")
    try:
        talk = sim.Talk(user=user).says("Hello")
        assert vendor.ask(talk, FIND, {}).blocked is False
        assert session_of(priya.tenant_id, talk)[1] == me
        other = sim.Talk(conversation=talk.conversation).says("Hello")  # not the same session
        vendor.ask(other, FIND, {})
        session, somebody = session_of(priya.tenant_id, other)
        assert somebody != me and session != session_of(priya.tenant_id, talk)[0]
        assert sql("SELECT name FROM users WHERE user_id = $1", somebody) == [(other.user,)]
    finally:
        sql("UPDATE users SET directory_id = '' WHERE user_id = $1", me)
    nobody = sim.Talk(user=None).says("Hello")
    assert vendor.ask(nobody, FIND, {}).blocked is False


def test_a_stop_and_an_approval(vendor, people):
    sam, talk = people["sam"], sim.Talk().says("Do it")
    name = secrets.token_hex(8)
    denied = vendor.ask(talk, ODD, {"name": name})
    assert denied.blocked and denied.body["reasonCode"] == 2
    approval = "apr_" + denied.reason.split("/approvals/apr_")[1][:26]
    answer = httpx.post(
        f"{sam.server.url}/api/v1/approvals/{approval}/decision",
        json={"decision": "approved", "reason": None},
        headers={"Authorization": f"Bearer {sam.token}"},
        timeout=30,
    )
    assert answer.status_code == 200, answer.text
    assert vendor.ask(talk, ODD, {"name": name}).blocked is False
    assert vendor.ask(talk, ODD, {"name": name}).blocked  # one yes is for one time
    stop = {"kind": "agent", "agent": "copilot_studio", "user_id": None, "reason": REASON}
    headers = {"Authorization": f"Bearer {sam.token}"}
    made = httpx.post(f"{sam.server.url}/api/v1/stops", json=stop, headers=headers, timeout=30)
    assert made.status_code == 201, made.text
    try:
        stopped = vendor.ask(sim.Talk().says("Hello"), FIND, {})
        assert stopped.blocked and stopped.body["reasonCode"] == 3
    finally:
        sql("DELETE FROM stops WHERE stop_id = $1", made.json()["stop_id"])


def test_a_late_answer_opens_an_incident(vendor, people):
    tenant_id, sam = people["sam"].tenant_id, people["sam"]
    sql("DELETE FROM incidents WHERE 'gap.vendor_late@1' = ANY (rules)")
    vendor.ask(sim.Talk().says("Hello"), FIND, {})
    find = "SELECT 1 FROM vendor_connections WHERE tenant_id = $1 AND vendor = 'copilot_studio'"
    wait_for(lambda: sql(find, tenant_id), 30)
    late = """UPDATE vendor_connections SET late = late + 3, late_total = late_total + 3,
        late_told_at = NULL WHERE tenant_id = $1 AND vendor = 'copilot_studio'"""
    sql(late, tenant_id)  # pharos-decision counts them, see TestLateAnswers there

    def look():
        listed = sam.get("/api/v1/incidents", status="all").json()["incidents"]
        return [one for one in listed if "gap.vendor_late@1" in one["rules"]]

    (one,) = wait_for(look)
    found = sam.get(f"/api/v1/incidents/{one['incident_id']}", REASON).json()
    assert (found["severity"], found["person"]["name"]) == ("high", "Unknown")
    assert any("too late: 3 more" in (line["text"] or "") for line in found["history"])
    vendors = people["ada"].get("/api/v1/vendors").json()["vendors"]
    (now,) = [one for one in vendors if one["vendor"] == "copilot_studio"]
    assert now["today"]["late"] >= 3 and now["history"] is None
    assert vendor_late._RULE == "gap.vendor_late" and new_id("inc")
