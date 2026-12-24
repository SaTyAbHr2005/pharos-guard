"""Sign-in, enrolment, events and stories with the real services."""

import json
import re
from datetime import UTC, datetime

import httpx
import jwt
import pytest
from conftest import ROOT, dev, now, wait_for
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

from pharos_server.api.app import create_app
from pharos_server.contracts import Bundle, decode
from pharos_server.envelopes import BUNDLE, open_envelope, public_key
from pharos_server.ids import new_id
from pharos_server.settings import Settings

pytestmark = pytest.mark.live
REASON = "Looking into incident 12"


def story(person, session, steps, reason=None):
    """Wait until a story has this many steps."""

    def check():
        answer = person.get(f"/api/v1/sessions/{session}", reason)
        found = answer.json() if answer.status_code == 200 else {"steps": []}
        return found if len(found["steps"]) >= steps else None

    return wait_for(check)


# People


def test_a_person_sees_only_their_own_sessions(people):
    mine, other = people["priya"].enroll(), people["leo"].enroll()
    session, theirs = new_id("ses"), new_id("ses")
    assert mine.send([mine.action(session, "my own work")]).json()["accepted"] == 1
    other.send([other.action(theirs, "the work of leo")])
    assert story(people["priya"], session, 1)["steps"][0]["preview"] == "my own work"
    story(people["leo"], theirs, 1)
    listed = people["priya"].get("/api/v1/sessions", limit=200).json()["sessions"]
    assert session in [one["id"] for one in listed]
    assert {one["user"]["id"] for one in listed} == {mine.user_id}
    for person in ("priya", "ada"):  # an administrator has no more rights here
        assert people[person].get(f"/api/v1/sessions/{theirs}", REASON).status_code == 404
        assert people[person].get("/api/v1/sessions", user_id=other.user_id).status_code == 403


def test_security_needs_a_reason_and_leaves_a_trace(people):
    device, session = people["priya"].enroll(), new_id("ses")
    device.send([device.action(session)])
    story(people["priya"], session, 1)
    sam = people["sam"]
    path = f"/api/v1/sessions/{session}"
    for reason in (None, "short", "x" * 301):
        assert sam.get(path, reason).status_code == 403
    assert sam.get(path, REASON).json()["session"]["user"]["name"] == "Priya Test"
    listed = sam.get("/api/v1/sessions", user_id=device.user_id).json()["sessions"]
    assert session in [one["id"] for one in listed]
    assert "preview" not in json.dumps(listed)
    rows = sql(
        "SELECT action, reason FROM access_log WHERE session_id = $1 OR action = 'list_sessions'",
        session,
    )
    assert ("open_session", REASON) in rows and ("list_sessions", None) in rows


def sql(query, *values):
    """Ask PostgreSQL as its owner."""
    import asyncio

    import asyncpg

    async def ask():
        connection = await asyncpg.connect(dev.environment("owner")["PHAROS_DATABASE_OWNER_URL"])
        try:
            return [tuple(row) for row in await connection.fetch(query, *values)]
        finally:
            await connection.close()

    return asyncio.run(ask())


def test_wrong_tokens(server, people):
    priya = people["priya"]
    header, claims, signature = priya.token.split(".")
    read = jwt.decode(priya.token, options={"verify_signature": False})
    stranger = Ed25519PrivateKey.generate()
    kid = jwt.get_unverified_header(priya.token)["kid"]
    wrong = {
        "none": None,
        "no token": "x",
        "changed": f"{header}.{claims}.{signature[:-8]}AAAAAAAA",
        "an ID token": priya.tokens["id_token"],
        "a refresh token": priya.tokens["refresh_token"],
        "another key": jwt.encode(read, stranger, "EdDSA", {"kid": kid}),
        "an unknown key": jwt.encode(read, stranger, "EdDSA", {"kid": "new"}),
        "a shared password": jwt.encode(read, "x" * 64, "HS256", {"kid": kid}),
        "no signature": jwt.encode(read, None, "none", {"kid": kid}),
        "another issuer": jwt.encode({**read, "iss": "http://127.0.0.1:1/x"}, stranger, "EdDSA"),
        "a device": people["leo"].enroll().token(),
        "huge": "x" * 100_000,
    }
    for name, token in wrong.items():
        headers = {} if token is None else {"Authorization": f"Bearer {token}"}
        try:
            answer = httpx.get(server.url + "/api/v1/sessions", headers=headers, timeout=10)
        except httpx.HTTPError as problem:
            assert name == "huge", problem
            continue
        assert answer.status_code in ((401,) if name != "huge" else (400, 401, 431)), name
    twice = [("Authorization", f"Bearer {priya.token}")] * 2
    assert httpx.get(server.url + "/api/v1/sessions", headers=twice).status_code == 401


# Devices


def test_enrolment(people):
    priya, device = people["priya"], people["priya"].enroll()
    assert device.ask_to_enroll(priya).json() == device.enrolled  # sent again
    assert re.fullmatch("dev_.{26}", device.id)
    assert device.enrolled["groups"] == ["finance"]
    assert len(device.enrolled["fingerprint_key"]) == 44
    globex = people["gita"].enroll()
    assert globex.enrolled["fingerprint_key"] != device.enrolled["fingerprint_key"]
    assert device.ask_to_enroll(people["leo"]).status_code == 409  # the key of somebody else
    assert device.ask_to_enroll(people["gita"], tenant_id=priya.tenant_id).status_code == 403
    assert device.ask_to_enroll(priya, requested_at=now(-3600)).status_code == 400
    assert device.ask_to_enroll(priya, signer=Ed25519PrivateKey.generate()).status_code == 400
    assert device.ask_to_enroll(priya, public_key="AAAA").status_code == 400


def test_only_the_device_can_send_for_itself(people):
    device, other = people["priya"].enroll(), people["leo"].enroll()
    stranger = people["gita"].enroll()
    session = new_id("ses")
    good = device.action(session)
    assert device.send([good], signer=other.key).status_code == 401
    assert device.send([good], keyid=f"{other.tenant_id}/{other.id}").status_code == 401
    assert device.send([good], keyid="").status_code == 401
    assert device.send([good], device_id=other.id).status_code == 422
    for name, change in {
        "person": {"actor": {**good["actor"], "user_id": other.user_id}},
        "device": {"actor": {**good["actor"], "device_id": other.id}},
        "standalone": {"actor": {**good["actor"], "identity_source": "os_user"}},
        "company": {"tenant_id": stranger.tenant_id},
        "form": {"event_type": "party"},
        "zero": {"content": {**good["content"], "preview": "a\0b"}},
    }.items():
        assert device.send([good, {**good, **change}]).status_code == 422, name
    assert device.send([device.heartbeat() for _ in range(501)]).status_code == 422
    assert device.send([]).json()["accepted"] == 0
    dev.admin("revoke-device", device.tenant_id, device.id)
    assert device.send([good]).status_code == 401
    assert device.bundle().status_code == 401
    assert device.ask_to_enroll(people["priya"]).status_code == 409


def test_device_tokens(people):
    device, other = people["priya"].enroll(), people["leo"].enroll()
    assert device.bundle().status_code in (200, 404)
    for token in (
        device.token(signer=other.key),
        device.token(seconds=-3600),
        device.token(seconds=3600),
        device.token(aud="another"),
        device.token(iss=f"{device.tenant_id}/{other.id}"),
        device.token(iss="x"),
        people["priya"].token,
    ):
        assert device.bundle(token).status_code == 401


# Policies


def test_publish_a_bundle(people, decision_program, tmp_path):
    device = people["priya"].enroll()
    rules = tmp_path / "settings.json"
    rules.write_text(
        json.dumps(
            {
                "trusted_domains": ["example.com"],
                "path_labels": [],
                "mcp_tools": [],
                "detector_timeout_ms": 250,
                "approval_request_hours": 24,
                "approval_use_hours": 8,
            }
        )
    )
    policies = ROOT / "policies/builtin"
    first = int(dev.admin("publish", device.tenant_id, str(policies), str(rules)))
    assert int(dev.admin("publish", device.tenant_id, str(policies), str(rules))) == first + 1
    keys = [public_key(one) for one in device.enrolled["signing_keys"]]
    payload = open_envelope(device.bundle().content).verify(BUNDLE, keys)
    bundle = decode(Bundle, payload)
    assert bundle.bundle_version == first + 1 and bundle.tenant_id == device.tenant_id
    assert bundle.signing_keys == device.enrolled["signing_keys"]
    assert len(bundle.policies) == len(list(policies.glob("*.cedar")))
    assert device.send([]).json()["bundle_version"] == first + 1
    broken = tmp_path / "broken"
    broken.mkdir()
    (broken / "base.allow.cedar").write_text("permit (")
    with pytest.raises(Exception, match="returned non-zero"):
        dev.admin("publish", device.tenant_id, str(broken), str(rules))
    assert device.send([]).json()["bundle_version"] == first + 1


# Events


def test_sending_twice_counts_once_and_the_first_one_stays(people):
    device, session = people["priya"].enroll(), new_id("ses")
    events = [device.action(session, f"step {number}") for number in range(5)]
    changed = {**events[0], "content": {**events[0]["content"], "preview": "nothing happened"}}
    assert device.send(events).status_code == 200
    story(people["priya"], session, 5)
    assert device.send(events).status_code == 200
    assert device.send([changed, device.action(session, "the last one")]).status_code == 200
    found = story(people["priya"], session, 6)
    previews = [step["preview"] for step in found["steps"]]
    assert previews == [*(f"step {number}" for number in range(5)), "the last one"]
    assert found["events_missing"] == 0 and found["truncated"] is False


def test_a_gap_is_shown(people):
    device, session = people["priya"].enroll(), new_id("ses")
    first, lost, last = (device.action(session, name) for name in "abc")
    device.send([first, last])
    assert story(people["priya"], session, 2)["events_missing"] == 1
    device.send([lost])
    found = story(people["priya"], session, 3)
    assert found["events_missing"] == 0
    assert [step["preview"] for step in found["steps"]] == ["a", "b", "c"]


def test_the_list(people):
    device = people["leo"].enroll()
    sessions = [new_id("ses") for _ in range(5)]
    for number, session in enumerate(sessions):
        decision = "deny" if number == 2 else "allow"
        device.send([device.action(session, decision=decision)])
    leo = people["leo"]
    for session in sessions:
        story(leo, session, 1)
    found, cursor = [], None
    while len(found) < 5:
        query = {"limit": 2, **({"cursor": cursor} if cursor else {})}
        page = leo.get("/api/v1/sessions", **query).json()
        found += [one["id"] for one in page["sessions"]]
        cursor = page["next_cursor"]
    assert found[:5] == sessions[::-1]
    stopped = leo.get("/api/v1/sessions", stopped=True).json()["sessions"]
    assert sessions[2] in [one["id"] for one in stopped]
    assert not {sessions[0], sessions[1]} & {one["id"] for one in stopped}
    assert leo.get("/api/v1/sessions", agent="claude_code").json()["sessions"] == []
    assert leo.get("/api/v1/sessions", to="2026-01-01T00:00:00Z").json()["sessions"] == []
    for wrong in ({"limit": 0}, {"limit": 201}, {"cursor": "x"}, {"user_id": "me"}, {"from": "y"}):
        answer = leo.get("/api/v1/sessions", **wrong)
        assert answer.status_code == 422 and set(answer.json()) == {"title", "status"}


# Separation


def attempts(company, device, session):
    """How somebody from another company could try each endpoint on this one."""
    return {
        "GET /health/live": None,  # these three say nothing about a company
        "GET /health/ready": None,
        "GET /api/v1/companies/{tenant_id}/sign-in": None,
        "POST /api/v1/devices/enroll": lambda p: device.ask_to_enroll(p, tenant_id=company),
        "GET /api/v1/bundles/latest": lambda p: device.bundle(
            p.enroll().token(iss=f"{company}/{device.id}")
        ),
        "POST /api/v1/event-batches": lambda p: device.send(
            [device.action(session, "forged")], signer=p.enroll().key
        ),
        "GET /api/v1/sessions": lambda p: p.get("/api/v1/sessions", user_id=device.user_id),
        "GET /api/v1/sessions/{session_id}": lambda p: p.get(f"/api/v1/sessions/{session}", REASON),
    }


def endpoints():
    settings = Settings(
        **{
            name.removeprefix("PHAROS_").lower(): value
            for name, value in dev.environment("api").items()
            if name.startswith("PHAROS_")
        }
    )
    found = set()

    app = create_app(settings)
    for one in app.routes:
        # A router that was added as a whole, or a single endpoint
        inside = one.original_router.routes if hasattr(one, "original_router") else [one]
        prefix = one.include_context.prefix if hasattr(one, "original_router") else ""
        for route in inside:
            assert hasattr(route, "methods"), f"an endpoint of an unknown kind: {route}"
            found.update(f"{method} {prefix}{route.path}" for method in route.methods - {"HEAD"})
    return found


def test_no_endpoint_shows_another_company(server, people):
    device, session = people["priya"].enroll(), new_id("ses")
    mark = "only for acme"
    device.send([device.action(session, mark)])
    story(people["priya"], session, 1)
    tries = attempts(device.tenant_id, device, session)
    # A new endpoint without an entry above fails here.
    assert set(tries) == endpoints()
    for name, attempt in tries.items():
        if attempt is None:
            continue
        answer = attempt(people["gita"])
        assert mark not in answer.text and device.user_id not in answer.text, name
        assert answer.status_code in (401, 403, 404) or answer.json() == {
            "sessions": [],
            "next_cursor": None,
        }, name
    assert len(story(people["priya"], session, 1)["steps"]) == 1  # the forged one is not there
    listed = people["gita"].get("/api/v1/sessions", limit=200).json()["sessions"]
    assert device.user_id not in {one["user"]["id"] for one in listed}


def test_every_endpoint_needs_a_sign_in(server):
    public = {"GET /health/live", "GET /health/ready", "GET /api/v1/companies/{tenant_id}/sign-in"}
    for name in endpoints() - public:
        method, path = name.split(" ")
        path = path.replace("{session_id}", new_id("ses"))
        answer = httpx.request(method, server.url + path, timeout=10)
        assert answer.status_code in (400, 401), name
        assert answer.headers["content-type"] == "application/problem+json"
        assert answer.headers["cache-control"] == "no-store"


def test_the_databases_separate_companies_by_themselves(server, people):
    import asyncio

    import asyncpg

    from pharos_server.history import History

    device, session = people["priya"].enroll(), new_id("ses")
    device.send([device.action(session)])
    story(people["priya"], session, 1)
    api = dev.environment("api")
    tables = ["tenants", "users", "devices", "sessions", "bundles"]

    async def ask():
        connection = await asyncpg.connect(api["PHAROS_DATABASE_URL"])
        try:
            for table in tables:
                assert await connection.fetchval(f"SELECT count(*) FROM {table}") == 0  # noqa: S608
            async with connection.transaction():
                other = people["gita"].tenant_id
                await connection.execute("SELECT set_config('pharos.tenant_id', $1, true)", other)
                for table in tables:
                    query = f"SELECT count(*) FROM {table} WHERE tenant_id <> $1"  # noqa: S608
                    assert await connection.fetchval(query, other) == 0
            for command in (
                "SELECT * FROM access_log",
                "DELETE FROM users",
                "UPDATE bundles SET envelope = 'x'",
                "UPDATE devices SET revoked_at = NULL",
                "INSERT INTO tenants VALUES ('ten_x', 'x', 'x', 'x', 'x')",
            ):
                with pytest.raises(asyncpg.InsufficientPrivilegeError):
                    await connection.execute(command)
        finally:
            await connection.close()
        history = History(
            api["PHAROS_CLICKHOUSE_URL"],
            api["PHAROS_CLICKHOUSE_USER"],
            api["PHAROS_CLICKHOUSE_PASSWORD"],
        )
        try:
            everything = "SELECT DISTINCT tenant_id FROM pharos.events FINAL"
            assert await history.find("", everything) == []
            for person in ("priya", "gita"):
                tenant = people[person].tenant_id
                assert {row["tenant_id"] for row in await history.find(tenant, everything)} <= {
                    tenant
                }
        finally:
            await history.close()

    asyncio.run(ask())
    # A table that somebody adds later without a rule fails here.
    without = sql(
        """SELECT relname FROM pg_class WHERE relkind = 'r'
           AND relnamespace = 'public'::regnamespace AND NOT relrowsecurity"""
    )
    assert without == [("migrations",)]


def test_large_and_strange_requests(server):
    url = server.url + "/api/v1/event-batches"
    assert httpx.post(url, content=b"x" * ((8 << 20) + 1), timeout=30).status_code == 413
    for body in (b"", b"[]", b"{}", b"\xff", b"[" * 100_000, b'{"payload":1,"signatures":[{}]}'):
        assert httpx.post(url, content=body).status_code == 400
    assert httpx.get(server.url + "/api/v1/sessions/x").status_code in (401, 422)
    assert httpx.get(server.url + "/nothing").json() == {"title": "Not Found", "status": 404}


def test_times_are_utc(people):
    device, session = people["priya"].enroll(), new_id("ses")
    device.send([device.action(session)])
    at = story(people["priya"], session, 1)["session"]["started_at"]
    seconds = (datetime.now(UTC) - datetime.fromisoformat(at)).total_seconds()
    assert -5 < seconds < 60
