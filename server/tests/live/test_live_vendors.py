"""A vendor cloud with the real services: pharos-decision answers signed requests, and the records
are read afterwards. The cloud is the pretend one of testbed/, made from the documents."""

import asyncio
import json
import os
import secrets
import sys
import time
from concurrent.futures import ThreadPoolExecutor
from datetime import UTC, datetime, timedelta
from uuid import uuid4

import asyncpg
import httpx
import pytest
from conftest import ROOT, Program, dev, free_port, wait_for
from test_live import sql, story

from pharos_server import approvals
from pharos_server.approvals import MOST_OPEN
from pharos_server.bundles import Engine
from pharos_server.compliance import LogFiles, Records
from pharos_server.contracts import Approval
from pharos_server.database import Database
from pharos_server.ids import new_id
from pharos_server.queue import Queue
from pharos_server.signin import Device
from pharos_server.workers import vendor_logs
from pharos_server.workers.vendor_history import _GONE, Source, Worker

sys.path.insert(0, str(ROOT / "testbed/src"))
from pharos_testbed import log_cloud as logs  # noqa: E402
from pharos_testbed import vendor_cloud as sim  # noqa: E402

pytestmark = pytest.mark.live
REASON = "It is a test of the connection"
POLICIES, RULES = ROOT / "policies/builtin", ROOT / "deploy/settings.example.json"
EXAMPLE = ROOT / "contracts/examples/approval/valid-pending.json"
CRM = {
    "type": "third_party",
    "toolset_name": "crm",
    "origin": "https://mcp.crm.example.com",
    "verified_origin": True,
}
WEB = {
    "type": "third_party",
    "toolset_name": "web",
    "origin": "https://mcp.web.example.net",
    "verified_origin": True,
}


class Vendor:
    """pharos-decision with its second listener, and the pretend cloud of two companies."""

    def __init__(self, program, folder, server):
        inner, outer = free_port(), free_port()
        self.url = f"http://127.0.0.1:{inner}"
        self.outer = f"http://127.0.0.1:{outer}"
        self.companies = {name: one[0] for name, one in server.companies.items()}
        self.secrets = {name: sim.new_secret() for name in self.companies}
        file = folder / "vendors.json"
        file.write_text(
            json.dumps(
                {
                    tenant_id: {
                        "claude_enterprise": {
                            "organization": sim.ORGANIZATION,
                            "signing_secrets": [self.secrets[name]],
                            "header": None,
                        }
                    }
                    for name, tenant_id in self.companies.items()
                }
            )
        )
        self.program = Program(
            "decision",
            [str(program)],
            self.url + "/health/live",
            PHAROS_DECISION_ADDRESS=f"127.0.0.1:{inner}",
            PHAROS_VENDOR_ADDRESS=f"127.0.0.1:{outer}",
            PHAROS_VENDORS_FILE=str(file),
            PHAROS_API_URL=server.url,
        )

    def knows_the_rules(self):
        """Say if the program has the new rules by now. It looks for them from time to time."""
        cloud, talk = self.cloud(), sim.Conversation(account()).says("Hello")
        use = sim.call("find_customer", {"week": 1}, **CRM)
        return cloud.send(cloud.tool_call(talk.calls(use))).action == "allow"

    def cloud(self, company="acme"):
        address = f"{self.outer}/claude-enterprise/{self.companies[company]}"
        return sim.Cloud(self.secrets[company], address)


@pytest.fixture(scope="module")
def vendor(server, built_decision, tmp_path_factory):
    made = Vendor(built_decision, tmp_path_factory.mktemp("vendor"), server)
    made.program.start()
    before = os.environ.get("PHAROS_DECISION_URL")
    os.environ["PHAROS_DECISION_URL"] = made.url
    folder = tmp_path_factory.mktemp("rules")
    rules = json.loads(RULES.read_text(encoding="utf-8"))
    described = [("mcp.crm.example.com", "find_customer", ["read"], ["personal_data"])]
    described += [("mcp.web.example.net", "upload", ["send_external"], [])]
    rules["mcp_tools"] = [
        dict(zip(("server", "tool", "effects", "labels"), one, strict=True)) for one in described
    ]
    (folder / "rules.json").write_text(json.dumps(rules))
    try:
        for tenant_id in made.companies.values():
            dev.admin("publish", tenant_id, str(POLICIES), str(folder / "rules.json"))
        wait_for(lambda: made.knows_the_rules(), 60)
        yield made
        for tenant_id in made.companies.values():
            dev.admin("publish", tenant_id, str(POLICIES), str(RULES))
    finally:
        if before is None:
            del os.environ["PHAROS_DECISION_URL"]
        else:
            os.environ["PHAROS_DECISION_URL"] = before
        made.program.stop()


@pytest.fixture(autouse=True)
def clean(server):
    sql("DELETE FROM stops")
    yield
    sql("DELETE FROM stops")


def account(person=None):
    """Return an account at the vendor, new for each test. With a person it is linked."""
    name = "user_" + secrets.token_hex(12)
    email = None
    if person:
        email = person.get("/api/v1/me/activity").json()["person"]["email"].upper()
    return sim.Somebody(name, email or f"{name}@example.net", ("sales",))


def session_of(tenant_id, who):
    """Return the ID and the person of the only session of an account, after its first event."""

    def look():
        return sql(
            """SELECT session_id, user_id
               FROM sessions JOIN vendor_people USING (tenant_id, user_id)
               WHERE tenant_id = $1 AND vendor_user_id = $2
               AND device_ids @> ARRAY[device_id]""",
            tenant_id,
            who.id,
        )

    return wait_for(look)[0]


def test_a_conversation_becomes_a_story(vendor, people):
    priya, cloud = people["priya"], vendor.cloud()
    who = account(priya)
    talk = sim.Conversation(who).says("Which customers wrote to us?")
    first = cloud.prompt(talk)
    assert cloud.send(first).action == "allow"
    use = sim.call("find_customer", {"week": 51}, **CRM)
    assert cloud.send(cloud.tool_call(talk.calls(use))).action == "allow"
    assert cloud.send(cloud.prompt(talk.result(use, "Three of them."))).action == "allow"
    session, user_id = session_of(priya.tenant_id, who)
    assert user_id == priya.get("/api/v1/me").json()["user"]["id"]  # linked, whatever the case
    found = story(priya, session, 2)
    assert found["in_cloud"] is True and found["events_missing"] == 0
    assert found["session"]["agent"] == "claude_ai"
    assert [one["kind"] for one in found["steps"]] == ["prompt", "action"]
    action = found["steps"][1]
    assert action["tool"]["mcp_server"] == "mcp.crm.example.com"
    assert (action["result"], action["imported"]) == ("ran", False)
    # The device of the vendor is not one of this person's computers.
    (device,) = sql(
        "SELECT device_id, kind, public_key FROM devices WHERE device_id = $1",
        found["session"]["device_ids"][0],
    )
    assert device[1:] == ("vendor", None)
    computers = priya.get("/api/v1/me/activity").json()["devices"]
    assert device[0] not in [one["device_id"] for one in computers]
    # Nothing waits in the table any more.
    wait_for(lambda: sql("SELECT count(*) FROM vendor_events") == [(0,)])


def test_forged_old_and_repeated_requests(vendor):
    cloud, talk = vendor.cloud(), sim.Conversation(account()).says("Hello")
    request = cloud.prompt(talk)
    assert cloud.send(request).action == "allow"
    assert cloud.send(request).status == 409
    assert cloud.send(cloud.prompt(talk).forged()).status == 401
    assert cloud.send(cloud.prompt(talk, late=600)).status == 401
    assert cloud.send(cloud.prompt(talk, late=-600)).status == 401
    other = sim.Cloud(sim.new_secret(), cloud.address)
    assert other.send(other.prompt(talk)).status == 401
    strange = sim.Cloud(cloud.secrets[0], cloud.address, organization="another one")
    assert strange.send(strange.prompt(talk)).status == 401
    nobody = sim.Cloud(cloud.secrets[0], f"{vendor.outer}/claude-enterprise/{new_id('ten')}")
    assert nobody.send(nobody.prompt(talk)).status == 404
    # The signature of one company does not count for another one.
    wrong = sim.Cloud(cloud.secrets[0], vendor.cloud("globex").address)
    assert wrong.send(wrong.prompt(talk)).status == 401
    same = cloud.prompt(talk)
    with ThreadPoolExecutor(8) as pool:
        answers = [one.status for one in pool.map(lambda _: cloud.send(same), range(8))]
    assert sorted(answers) == [200] + [409] * 7
    assert cloud.send(cloud.config_test()).action == "allow"


def test_the_second_listener_has_nothing_else(vendor):
    for path in ("/v1/policies/built-in", "/v1/decide-again", "/v1/claude-enterprise/history", "/"):
        assert httpx.get(vendor.outer + path, timeout=5).status_code in (404, 405)
        assert httpx.post(vendor.outer + path, timeout=5).status_code in (404, 405)
    assert httpx.get(vendor.outer + "/health/live", timeout=5).status_code == 200


def test_what_a_session_touched_stays_between_requests(vendor, people):
    priya, cloud = people["priya"], vendor.cloud()
    who = account(priya)
    talk = sim.Conversation(who).says("Send the customers to the website.")
    assert cloud.send(cloud.prompt(talk)).action == "allow"
    find = sim.call("find_customer", {"week": 51}, **CRM)
    assert cloud.send(cloud.tool_call(talk.calls(find))).action == "allow"
    assert cloud.send(cloud.prompt(talk.result(find, "a list"))).action == "allow"
    send = sim.call("upload", {"name": "customers"}, **WEB)
    denied = cloud.send(cloud.tool_call(talk.calls(send)))
    assert denied.action == "deny" and denied.reference.startswith("ver_")
    assert "Private" in denied.reason or "private" in denied.reason
    session, _ = session_of(priya.tenant_id, who)
    found = story(priya, session, 3)
    assert "personal_data" in found["session"]["labels"]
    assert found["steps"][-1]["result"] == "stopped"
    # Another conversation of the same account has touched nothing.
    fresh = sim.Conversation(who).says("Hello")
    assert cloud.send(cloud.prompt(fresh)).action == "allow"
    assert cloud.send(cloud.tool_call(fresh.calls(send))).action == "allow"
    # Somebody who names the session of a colleague gets one of their own.
    other = sim.Conversation(account(), session_id=talk.session_id).says("Hello")
    assert cloud.send(cloud.prompt(other)).action == "allow"
    assert cloud.send(cloud.tool_call(other.calls(send))).action == "allow"


def test_a_denied_message_stays_denied(vendor):
    cloud, talk = vendor.cloud(), sim.Conversation(account()).says("Hello")
    assert cloud.send(cloud.prompt(talk)).action == "allow"
    made_up = "ghp_" + "a1B2c3D4e5F6" * 3
    talk.answers("Hi.").says(f"Log in with {made_up}")
    first = cloud.send(cloud.prompt(talk))
    assert first.action == "deny" and made_up not in first.reason
    assert cloud.send(cloud.prompt(talk)).action == "deny"
    assert cloud.send(cloud.prompt(talk.says("And now?"))).action == "deny"
    talk.take_back().take_back()
    assert cloud.send(cloud.prompt(talk.says("Something else"))).action == "allow"


def test_a_stop_works_at_once(vendor, people):
    sam, cloud, who = people["sam"], vendor.cloud(), account()
    talk = sim.Conversation(who).says("Hello")
    assert cloud.send(cloud.prompt(talk)).action == "allow"
    session, user_id = session_of(sam.tenant_id, who)
    content = {"kind": "session", "session_id": session, "user_id": user_id, "reason": REASON}
    headers = {"Authorization": f"Bearer {sam.token}"}
    url = f"{sam.server.url}/api/v1/stops"
    made = httpx.post(url, json=content, headers=headers, timeout=30)
    assert made.status_code == 201, made.text
    assert cloud.send(cloud.prompt(talk.answers("Hi.").says("More"))).action == "deny"
    assert cloud.send(cloud.prompt(sim.Conversation(who).says("Hello"))).action == "allow"
    lift = f"{url}/{made.json()['stop_id']}/lift"
    assert httpx.post(lift, json={"reason": REASON}, headers=headers, timeout=30).is_success
    assert cloud.send(cloud.prompt(talk)).action == "allow"


def test_an_approval_works_once(vendor, people):
    priya, sam, cloud = people["priya"], people["sam"], vendor.cloud()
    talk = sim.Conversation(account(priya)).says("Send the customers to the website.")
    find = sim.call("find_customer", {"week": 51}, **CRM)
    assert cloud.send(cloud.prompt(talk)).action == "allow"
    found = cloud.send(cloud.tool_call(talk.calls(find)))
    assert found.action == "allow", found.reason
    name = secrets.token_hex(8)  # another action in each run
    talk.calls(sim.call("upload", {"name": name}, **WEB))
    denied = cloud.send(cloud.tool_call(talk))
    assert denied.action == "deny" and "/approvals/apr_" in denied.reason
    approval = "apr_" + denied.reason.split("/approvals/apr_")[1][:26]
    answer = httpx.post(
        f"{sam.server.url}/api/v1/approvals/{approval}/decision",
        json={"decision": "approved", "reason": None},
        headers={"Authorization": f"Bearer {sam.token}"},
        timeout=30,
    )
    assert answer.status_code == 200, answer.text
    assert cloud.send(cloud.tool_call(talk)).action == "allow"
    assert sql("SELECT status FROM approvals WHERE approval_id = $1", approval) == [("used",)]
    assert cloud.send(cloud.tool_call(talk)).action == "deny"


def test_another_company_sees_nothing(vendor, people):
    cloud, who = vendor.cloud(), account()
    assert cloud.send(cloud.prompt(sim.Conversation(who).says("Hello"))).action == "allow"
    session, user_id = session_of(people["sam"].tenant_id, who)
    noor = people["noor"]
    query = {"user_id": user_id}
    assert noor.get(f"/api/v1/sessions/{session}", REASON, **query).status_code == 404
    assert noor.get("/api/v1/sessions", **query).status_code == 403
    listed = people["gita"].get("/api/v1/sessions", limit=200, **query)  # with a role
    assert listed.status_code == 200 and listed.json()["sessions"] == []
    # The same account at the other company is another person.
    other = vendor.cloud("globex")
    assert other.send(other.prompt(sim.Conversation(who).says("Hello"))).action == "allow"
    assert session_of(noor.tenant_id, who)[1] != user_id


def test_how_the_connection_is_doing(vendor, people):
    cloud = vendor.cloud()
    talk = sim.Conversation(account()).says("Hello")
    cloud.send(cloud.prompt(talk))
    cloud.send(cloud.tool_call(talk.calls(sim.call("a_tool_of_nobody", {}, type="application"))))
    assert people["priya"].get("/api/v1/vendors").status_code == 403

    def look():
        answer = people["ada"].get("/api/v1/vendors")
        assert answer.status_code == 200, answer.text
        for one in answer.json()["vendors"]:
            names = [tool["tool"] for tool in one["tools_unknown"]]
            if one["vendor"] == "claude_enterprise" and "a_tool_of_nobody" in names:
                return one
        return None

    found = wait_for(look)
    assert found["today"]["requests"] >= 2 and found["last_verdict_ms"] > 0
    assert people["sam"].get("/api/v1/vendors").status_code == 200


# The database


def as_role(role, tenant_id, work):
    """Do something as one user of the database."""
    part = {"vendor": "decision", "app": "api", "cleaner": "cleaner"}[role]
    name = "PHAROS_VENDOR_DATABASE_URL" if role == "vendor" else "PHAROS_DATABASE_URL"

    async def go():
        connection = await asyncpg.connect(dev.environment(part)[name])
        try:
            async with connection.transaction():
                await connection.execute(
                    "SELECT set_config('pharos.tenant_id', $1, true)", tenant_id
                )
                return await work(connection)
        finally:
            await connection.close()

    return asyncio.run(go())


PERSON = "SELECT * FROM vendor_person($1, 'claude_enterprise', $2, $3, $4, $5, $6, $7)"


def link(tenant_id, name, email=None, groups=None, inside=None, directory=None):
    async def work(connection):
        ids = (new_id("usr"), new_id("dev"))
        return tuple(
            await connection.fetchrow(PERSON, tenant_id, name, email, groups, *ids, directory)
        )

    return as_role("vendor", inside or tenant_id, work)


def test_who_an_account_is(server, people):
    priya, tenant_id = people["priya"], people["priya"].tenant_id
    me = priya.get("/api/v1/me/activity").json()["person"]
    name = "user_" + secrets.token_hex(12)
    alone = link(tenant_id, name, f"{name}@example.net", ["sales"])
    assert alone[2] == ["sales"] and link(tenant_id, name, f"{name}@example.net") == alone
    linked = link(tenant_id, name, me["email"].upper(), ["admins"])
    assert linked[0] == me["id"] and linked[1] != alone[1]
    assert linked[2] == me["groups"]  # never the ones of the vendor
    assert link(tenant_id, name) == linked  # without an address nothing changes
    back = link(tenant_id, name, f"{name}@example.net")
    assert back[0] == alone[0] and back[1] not in (alone[1], linked[1])
    assert sql("SELECT revoked_at IS NOT NULL FROM devices WHERE device_id = $1", linked[1]) == [
        (True,)
    ]
    # The ID in the directory of Microsoft counts by itself, and an address next to it does not.
    directory = f"{uuid4()}/{uuid4()}"
    sql("UPDATE users SET directory_id = $2 WHERE user_id = $1", me["id"], directory)
    try:
        there = "user_" + secrets.token_hex(12)
        assert link(tenant_id, there, directory=directory)[0] == me["id"]
        other = link(tenant_id, there, me["email"], directory=f"{uuid4()}/{uuid4()}")
        assert other[0] != me["id"]
    finally:
        sql("UPDATE users SET directory_id = '' WHERE user_id = $1", me["id"])
    nobody = link(tenant_id, "")
    assert link(tenant_id, "", me["email"]) == nobody
    assert sql("SELECT name FROM users WHERE user_id = $1", nobody[0]) == [("Unknown",)]
    # Many at once make one person.
    name = "user_" + secrets.token_hex(12)
    with ThreadPoolExecutor(8) as pool:
        found = {one[:2] for one in pool.map(lambda _: link(tenant_id, name), range(8))}
    assert len(found) == 1
    with pytest.raises(asyncpg.InsufficientPrivilegeError):
        link(tenant_id, name, inside=people["gita"].tenant_id)


def test_the_listener_has_few_rights(server, people):
    tenant_id = people["priya"].tenant_id
    for query in (
        "SELECT 1 FROM users", "SELECT 1 FROM devices", "SELECT 1 FROM sessions",
        "SELECT 1 FROM approvals", "SELECT 1 FROM access_log", "SELECT event FROM vendor_events",
        "SELECT reason FROM stops", "SELECT 1 FROM vendor_imports", "DELETE FROM vendor_requests",
        "INSERT INTO bundles (tenant_id, bundle_version, envelope) VALUES ('x', 1, 'x')",
        "UPDATE vendor_people SET user_id = 'x'", "SELECT all_tenants()",
        "SELECT tenants_with_vendor_work()",
    ):  # fmt: skip
        with pytest.raises(asyncpg.InsufficientPrivilegeError):
            as_role("vendor", tenant_id, lambda connection, query=query: connection.execute(query))
    other = people["gita"].tenant_id

    async def count(connection):
        return await connection.fetchval(
            "SELECT count(*) FROM bundles WHERE tenant_id = $1", tenant_id
        )

    assert as_role("vendor", other, count) == 0


def test_the_cleaner_deletes_what_a_vendor_left(server, people):
    from test_live_cleaner import tidy

    tenant_id = people["priya"].tenant_id
    old, fresh = ("user_" + secrets.token_hex(12) for _ in range(2))
    ids = {name: link(tenant_id, name, f"{name}@example.net") for name in (old, fresh)}
    for name, days in ((old, 500), (fresh, 1)):
        sql(
            """INSERT INTO vendor_sessions (tenant_id, session_id, user_id, vendor, product,
                   updated_at)
               VALUES ($1, $2, $3, 'claude_enterprise', 'x', now() - $4 * interval '1 day')""",
            tenant_id,
            new_id("ses"),
            ids[name][0],
            days,
        )
    tidy()
    left = sql(
        "SELECT user_id FROM vendor_sessions WHERE user_id = ANY ($1)",
        [one[0] for one in ids.values()],
    )
    assert left == [(ids[fresh][0],)]
    # Everything of one person, and who it was.
    ada, mira = (people[name].get("/api/v1/me").json()["user"]["id"] for name in ("ada", "mira"))
    sql(
        """INSERT INTO erasures (tenant_id, erasure_id, user_id, asked_by, note, status,
               person_left, decided_by, decided_at, answer)
           VALUES ($1, $2, $3, $4, 'x', 'approved', true, $5, now(), 'a long answer')""",
        tenant_id,
        new_id("ers"),
        ids[fresh][0],
        ada,
        mira,
    )
    tidy()
    tidy()
    for table in ("vendor_sessions", "vendor_people", "vendor_events"):
        assert sql(f"SELECT 1 FROM {table} WHERE user_id = $1", ids[fresh][0]) == []  # noqa: S608

    # The records of the vendor still have this account. The history worker sees that it is gone.
    async def until(connection):
        return await connection.fetchval(_GONE, tenant_id, "claude_enterprise", fresh)

    assert as_role("app", tenant_id, until) is not None
    assert as_role("app", people["gita"].tenant_id, until) is None
    assert link(tenant_id, fresh)[0] != ids[fresh][0]  # who comes back is somebody new


def test_a_vendor_does_not_take_the_places_of_the_own_computers(server, people):
    priya = people["priya"]
    tenant_id = priya.tenant_id
    me = priya.get("/api/v1/me/activity").json()["person"]
    name = "user_" + secrets.token_hex(12)
    user_id, device_id, _ = link(tenant_id, name, me["email"])
    computer = priya.enroll()
    assert user_id == me["id"] == computer.user_id
    sql("DELETE FROM approvals WHERE requested_by = $1", user_id)
    for _ in range(MOST_OPEN):
        sql(
            """INSERT INTO approvals (tenant_id, approval_id, requested_by, device_id, session_id,
                   action_id, action_hash, summary, context, policy_ids, approvers, requested_at,
                   expires_at)
               VALUES ($1, $2, $3, $4, $5, $6, $7, 'x', '{}', '{}', '{security}', now(),
                   now() + interval '1 day')""",
            *(tenant_id, new_id("apr"), user_id, device_id, new_id("ses"), new_id("act")),
            "sha256:" + secrets.token_hex(32),
        )

    async def ask(connection, device):
        wanted = Approval.model_validate(
            json.loads(EXAMPLE.read_text(encoding="utf-8"))
            | {"approval_id": new_id("apr"), "action_hash": "sha256:" + secrets.token_hex(32)}
        )
        words = {"what": "x", "why": "x", "next": "x"}
        tool = {"kind": "shell", "name": "Bash", "mcp_server": None}
        about = {"agent": "x", "tool": tool, "effects": [], "labels": [], "message": words}
        return await approvals.ask(connection, device, wanted, approvals.Context(**about))

    def as_device(one):
        device = Device(tenant_id, one, user_id, (), b"")
        return as_role("app", tenant_id, lambda connection: ask(connection, device))

    with pytest.raises(approvals.TooManyApprovalsError):
        as_device(device_id)
    assert as_device(computer.id)["status"] == "pending"
    sql("DELETE FROM approvals WHERE requested_by = $1", user_id)


# The records


def read_records(vendor, records, **source):
    values = dev.environment("history")
    wanted = {"chats": True, "local_sessions": True, "remote_sessions": True, "days": 20}

    async def go(address):
        database = Database(values["PHAROS_DATABASE_URL"])
        queue = Queue(
            values["PHAROS_NATS_URL"], values["PHAROS_NATS_USER"], values["PHAROS_NATS_PASSWORD"]
        )
        engine = Engine(vendor.url, values["PHAROS_DECISION_TOKEN"])
        company = vendor.companies["acme"]
        sources = {company: Source(**{"key": records.key, **wanted, **source})}
        worker = Worker(database, queue, engine, sources, lambda one: Records(one.key, address))
        await database.open()
        try:
            await worker.once(company)
        finally:
            await worker.close()
            await engine.close()
            await queue.close()
            await database.close()

    with records.serve() as address:
        asyncio.run(go(address))
    return sql(
        "SELECT problem, events FROM vendor_imports WHERE tenant_id = $1", vendor.companies["acme"]
    )[0]


def read_logs(vendor, cloud):
    values, company = dev.environment("history"), vendor.companies["acme"]
    parts = {"days": 30, "chats": True, "apps": True, "codex": True}
    source = vendor_logs.Source(key=cloud.key, workspace=logs.WORKSPACE, **parts)

    async def go(address):
        database = Database(values["PHAROS_DATABASE_URL"])
        queue = Queue(
            values["PHAROS_NATS_URL"], values["PHAROS_NATS_USER"], values["PHAROS_NATS_PASSWORD"]
        )
        engine = Engine(vendor.url, values["PHAROS_DECISION_TOKEN"])
        worker = vendor_logs.Worker(
            database, queue, engine, {company: source},
            lambda one: LogFiles(one.key, one.workspace, address),
        )  # fmt: skip
        await database.open()
        try:
            await worker.once(company)
        finally:
            for one in (worker, engine, queue, database):
                await one.close()

    with cloud.serve() as address:
        asyncio.run(go(address))
    return sql(
        "SELECT problem, events FROM vendor_imports WHERE tenant_id = $1 AND vendor = $2",
        company,
        "chatgpt_logs",
    )[0]


@pytest.fixture
def records(server):
    sql("DELETE FROM vendor_imports")
    yield sim.Records("sk-" + secrets.token_hex(20))
    sql("DELETE FROM vendor_imports")


def test_history_twice_changes_nothing(vendor, people, records):
    priya = people["priya"]
    who, at = account(priya), datetime.now(UTC) - timedelta(minutes=30)
    use = sim.used("search", {"query": "x"})
    records.most = 2
    records.add_chat(
        who,
        sim.message("user", at, sim.text("Find the rules.")),
        sim.message("assistant", at + timedelta(seconds=9), use, sim.returned(use, "found")),
        sim.message("user", at + timedelta(seconds=20), sim.text("Thank you.")),
    )
    problem, events = read_records(vendor, records)
    assert problem is None and events >= 3
    session, _ = session_of(priya.tenant_id, who)
    first = story(priya, session, 3)
    assert all(one["imported"] and one["decision"] is None for one in first["steps"])
    assert first["events_missing"] == 0 and first["in_cloud"] is True
    assert [one["kind"] for one in first["steps"]][:2] == ["prompt", "action"]
    assert read_records(vendor, records) == (None, events)
    time.sleep(3)  # the worker had time to store everything again
    assert story(priya, session, 3)["steps"] == first["steps"]


def _other_device(person):
    """Return a person and a new device of theirs that stands for a vendor."""
    user_id, device_id = person.enroll().user_id, new_id("dev")
    sql(
        "INSERT INTO devices (tenant_id, device_id, user_id, kind) VALUES ($1, $2, $3, 'vendor')",
        person.tenant_id,
        device_id,
        user_id,
    )
    return user_id, device_id


def test_log_files_become_a_story_that_nobody_can_stop(vendor, people, records):
    """ChatGPT Enterprise: the real detectors look at it, and no switch pretends to stop it."""
    priya, sam = people["priya"], people["sam"]
    cloud, at = logs.LogCloud("sk-" + secrets.token_hex(20)), datetime.now(UTC)
    who, chat = account(priya), "chat-" + secrets.token_hex(6)
    past = at - timedelta(minutes=40)
    card = " ".join(("4111", "1111", "1111", "1111"))  # the test number of every card service
    cloud.add(
        logs.says(who, chat, "Find the offer for Lumen", past),
        logs.says(who, chat, f"My card is {card}", past + timedelta(seconds=40)),
        end=at - timedelta(minutes=30),
    )
    cloud.add(
        logs.app(who, chat, "drive", past + timedelta(seconds=9), input={"query": "offer"}),
        logs.app(who, chat, "drive", past + timedelta(seconds=11), output=[{"title": "Offer"}]),
        end=at - timedelta(minutes=29),
    )
    assert read_logs(vendor, cloud) == (None, 4)
    session, user_id = session_of(priya.tenant_id, who)

    def whole():  # the answer of the app is an event of its own
        found = story(priya, session, 3)
        return found if "untrusted_content" in found["steps"][1]["labels_added"] else None

    first = wait_for(whole)
    assert first["only_watched"] is True and first["in_cloud"] is True
    kinds = [(one["kind"], one["imported"], one["decision"]) for one in first["steps"]]
    assert kinds == [("prompt", True, None), ("action", True, None), ("prompt", True, None)]
    assert "personal_data" in first["steps"][2]["labels_added"]
    assert card not in json.dumps(first)
    # Nothing new, and the same again after the vendor sent a file twice.
    cloud.files[0]["id"], cloud.data["log_again"] = "log_again", cloud.data[cloud.files[0]["id"]]
    read_logs(vendor, cloud)
    time.sleep(3)  # the worker had time to store everything again
    assert story(priya, session, 3)["steps"] == first["steps"]
    # The account goes on to another device, for example when somebody signs in for the first time.
    sql(
        "UPDATE vendor_people SET user_id = $2, device_id = $3 WHERE tenant_id = $1 "
        "AND vendor_user_id = $4",
        priya.tenant_id, *_other_device(people["leo"]), who.id,
    )  # fmt: skip
    assert story(priya, session, 3)["only_watched"] is True
    for what in (
        {"kind": "session", "session_id": session, "user_id": user_id},
        {"kind": "agent", "agent": "chatgpt"},
    ):
        answer = httpx.post(
            f"{sam.server.url}/api/v1/stops",
            json=what | {"reason": "It sends files to a strange place"},
            headers={"Authorization": f"Bearer {sam.token}"},
            timeout=30,
        )
        assert answer.status_code == 422 and "cannot stop it" in answer.text
    agents = sam.get("/api/v1/overview").json()["agents"]
    assert [one["only_watched"] for one in agents if one["agent"] == "chatgpt"] == [True]
    shown = people["ada"].get("/api/v1/vendors").json()["vendors"]
    (one,) = [one for one in shown if one["vendor"] == "chatgpt_logs"]
    assert one["last_request_at"] is None and one["history"]["problem"] is None


def test_an_unchecked_request_opens_an_incident(vendor, people, records):
    sam, at = people["sam"], datetime.now(UTC)
    sql(
        """UPDATE incidents SET status = 'closed', result = 'other', closed_at = now()
           WHERE 'gap.vendor_unchecked@1' = ANY (rules) AND status <> 'closed'"""
    )
    for minutes in (30, 20):
        records.add_activity("inference_hooks_request_failed_open", at - timedelta(minutes=minutes))
    records.add_activity("inference_hooks_request_denied", at - timedelta(minutes=9))
    assert read_records(vendor, records)[0] is None
    records.add_activity("inference_hooks_request_failed_open", at - timedelta(minutes=5))
    assert read_records(vendor, records)[0] is None
    listed = sam.get("/api/v1/incidents", limit=200).json()["incidents"]
    (one,) = [one for one in listed if "gap.vendor_unchecked@1" in one["rules"]]
    assert one["severity"] == "high" and one["person"]["name"] == "Unknown"
    shown = sam.get(f"/api/v1/incidents/{one['incident_id']}").json()
    texts = [line["text"] for line in shown["history"] if line["kind"] == "grew"]
    assert texts == ["Requests that went through without an answer of Pharos: 2 more, 2 in all"]
    assert shown["evidence"] == []
