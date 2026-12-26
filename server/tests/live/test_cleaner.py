"""What deletes, with the real databases. The people here are made up for one test, because
deleting the data of Priya or Leo would disturb the other tests."""

import asyncio
import json
from datetime import UTC, datetime, timedelta

import asyncpg
import httpx
import pytest
from conftest import Device, dev, now, wait_for
from test_live import sql

from pharos_server.database import Database
from pharos_server.history import History, HistoryRefused
from pharos_server.ids import new_id
from pharos_server.queue import Batch, Queue
from pharos_server.workers.cleaner import Cleaner

pytestmark = pytest.mark.live
KINDS = {"previews": 1, "events": 30, "reports": 30, "approvals": 30, "incidents": 30,
         "access_log": 365, "people": 30}  # fmt: skip
OLD = {"events": 40, "reports": 40, "approvals": 40, "incidents": 40, "access_log": 370}


@pytest.fixture(autouse=True)
def clean(server):
    """No company keeps the short days of these tests."""
    sql("DELETE FROM retention")
    yield
    sql("DELETE FROM retention")


def ago(days):
    return now(-days * 86400)


def moment(text):
    return datetime.fromisoformat(text)


class Somebody(Device):
    """A person with a device who never signed in. Its events go into the queue directly."""

    def __init__(self, tenant_id, days_old=0):
        self.tenant_id, self.id, self.user_id = tenant_id, new_id("dev"), new_id("usr")
        self.sequence, self.enrolled = 0, {"groups": []}
        sql(
            """INSERT INTO users (tenant_id, user_id, subject, name, email, groups, created_at)
               VALUES ($1, $2, $2, 'Test Person', 'person@example.com', '{sales}', $3)""",
            tenant_id,
            self.user_id,
            moment(ago(days_old)),
        )
        sql(
            """INSERT INTO devices (tenant_id, device_id, user_id, public_key)
               VALUES ($1, $2, $3, sha256($2::text::bytea))""",
            tenant_id,
            self.id,
            self.user_id,
        )

    def about(self):
        return sql(
            """SELECT name, email, groups, subject, security_role, revoked_at IS NOT NULL
               FROM users JOIN devices USING (tenant_id, user_id) WHERE user_id = $1""",
            self.user_id,
        )[0]


def with_history(part, work, patience=60):
    values = dev.environment(part)

    async def run():
        history = History(
            values["PHAROS_CLICKHOUSE_URL"],
            values["PHAROS_CLICKHOUSE_USER"],
            values["PHAROS_CLICKHOUSE_PASSWORD"],
            patience,
        )
        try:
            return await work(history)
        finally:
            await history.close()

    return asyncio.run(run())


def tidy(between=timedelta(0)):
    async def work(history):
        database = Database(dev.environment("cleaner")["PHAROS_DATABASE_URL"], 60)
        await database.open()
        try:
            await Cleaner(database, history, between).once()
        finally:
            await database.close()

    with_history("cleaner", work)


def put(tenant_id, received_at, events):
    """Put a batch into the queue, as the API does."""
    values = dev.environment("api")

    async def run():
        queue = Queue(
            values["PHAROS_NATS_URL"], values["PHAROS_NATS_USER"], values["PHAROS_NATS_PASSWORD"]
        )
        try:
            await queue.put(Batch(tenant_id, received_at, events))
        finally:
            await queue.close()

    asyncio.run(run())


def stored(person):
    """Return event_id and preview of every row in an active part, without FINAL."""
    owner = dev.environment("owner")
    answer = httpx.post(
        owner["PHAROS_CLICKHOUSE_URL"],
        params={"param_user": person.user_id},
        content=b"SELECT event_id, preview FROM pharos.events WHERE user_id = {user:String} "
        b"FORMAT JSONEachRow",
        headers={
            "X-ClickHouse-User": owner["PHAROS_CLICKHOUSE_USER"],
            "X-ClickHouse-Key": owner["PHAROS_CLICKHOUSE_PASSWORD"],
        },
        timeout=30,
    )
    rows = [json.loads(line) for line in answer.raise_for_status().text.splitlines()]
    return {row["event_id"]: row["preview"] for row in rows}


def keep(person, days, event, status="closed"):
    """Store one of everything about a person, that many days ago. Return the IDs."""
    session, at = event["session"]["id"], moment(ago(days["events"]))
    with_history(
        "worker",
        lambda history: history.add([Batch(person.tenant_id, ago(days["events"]), [event])]),
    )
    sql(
        """INSERT INTO sessions (tenant_id, session_id, user_id, device_ids, agent, started_at,
               last_event_at, stopped, labels, stored_at)
           VALUES ($1, $2, $3, $4, 'codex', $5, $5, false, '{}', $5)""",
        person.tenant_id,
        session,
        person.user_id,
        [person.id],
        at,
    )
    made = {"session": session, "report": new_id("rep"), "approval": new_id("apr")}
    made["incident"] = incident(person, [event["event_id"]], status, days["incidents"])
    # The report has a session of its own, which is new. Otherwise it would go with the old one.
    newer = new_id("ses")
    sql(
        """INSERT INTO sessions (tenant_id, session_id, user_id, device_ids, agent, started_at,
               last_event_at, stopped, labels) VALUES ($1, $2, $3, $4, 'codex', now(), now(),
               false, '{}')""",
        person.tenant_id,
        newer,
        person.user_id,
        [person.id],
    )
    sql(
        """INSERT INTO reports (tenant_id, report_id, user_id, session_id, action_id, at,
               policy_ids, reason_code) VALUES ($1, $2, $3, $4, $5, $6, '{}', 'policy')""",
        person.tenant_id,
        made["report"],
        person.user_id,
        newer,
        new_id("act"),
        moment(ago(days["reports"])),
    )
    sql(
        """INSERT INTO approvals (tenant_id, approval_id, requested_by, device_id, session_id,
               action_id, action_hash, summary, context, policy_ids, approvers, requested_at,
               expires_at)
           VALUES ($1, $2, $3, $4, $5, $6, $7, 'send a file', '{}', '{}', '{security}', $8, $8)""",
        person.tenant_id,
        made["approval"],
        person.user_id,
        person.id,
        session,
        new_id("act"),
        "sha256:" + "0" * 64,
        moment(ago(days["approvals"])),
    )
    sql(
        """INSERT INTO access_log (tenant_id, user_id, action, session_id, owner_id, at)
           VALUES ($1, $2, 'open_session', $3, $2, $4)""",
        person.tenant_id,
        person.user_id,
        session,
        moment(ago(days["access_log"])),
    )
    return made


def incident(person, events, status="closed", days=0):
    made = new_id("inc")
    sql(
        """INSERT INTO incidents (tenant_id, incident_id, user_id, rules, severity, session_ids,
               event_ids, first_at, last_at, created_at, updated_at, status, result, closed_at)
           VALUES ($1, $2, $3, '{leak.packed@1}', 'high', $4, $5, $6, $6, $6, $6, $7,
               CASE WHEN $7::text = 'closed' THEN 'other' END,
               CASE WHEN $7::text = 'closed' THEN $6::timestamptz END)""",
        person.tenant_id,
        made,
        person.user_id,
        [new_id("ses")],
        events,
        moment(ago(days)),
        status,
    )
    sql(
        """INSERT INTO incident_history (tenant_id, incident_id, kind, after)
           VALUES ($1, $2, 'opened', 'high')""",
        person.tenant_id,
        made,
    )
    return made


def rows_of(made):
    """Say which of these things are still there."""
    found = {
        "session": sql("SELECT 1 FROM sessions WHERE session_id = $1", made["session"]),
        "report": sql("SELECT 1 FROM reports WHERE report_id = $1", made["report"]),
        "approval": sql("SELECT 1 FROM approvals WHERE approval_id = $1", made["approval"]),
        "incident": sql(
            "SELECT 1 FROM incidents JOIN incident_history USING (tenant_id, incident_id) "
            "WHERE incident_id = $1",
            made["incident"],
        ),
        "log": sql("SELECT 1 FROM access_log WHERE session_id = $1", made["session"]),
    }
    return {name for name, rows in found.items() if rows}


EVERYTHING = {"session", "report", "approval", "incident", "log"}


# By age


def test_what_is_old_goes_and_nothing_else(server):
    acme, globex = server.companies["acme"][0], server.companies["globex"][0]
    for kind, days in KINDS.items():
        dev.admin("keep", acme, kind, str(days))
    new = dict.fromkeys(OLD, 5)
    old, recent, other = Somebody(acme, 40), Somebody(acme, 5), Somebody(globex, 40)
    # Nobody of the four may be 30 days old, so that only what they did tells them apart.
    called = Somebody(acme, 40)
    sql("UPDATE devices SET last_seen_at = now() WHERE device_id = $1", called.id)
    mine, theirs, far = (one.action(new_id("ses"), "a text") for one in (old, recent, other))
    fresh = recent.action(new_id("ses"), "a new text")
    with_history("worker", lambda history: history.add([Batch(acme, now(), [fresh])]))
    gone, stay, away = keep(old, OLD, mine), keep(recent, new, theirs), keep(other, OLD, far)
    assert len(stored(old)) == len(stored(other)) == 1

    tidy()

    assert stored(old) == {} and rows_of(gone) == set()
    # 5 days are more than the one day of the texts, and less than all others.
    assert stored(recent) == {theirs["event_id"]: "", fresh["event_id"]: "a new text"}
    assert rows_of(stay) == rows_of(away) == EVERYTHING
    assert set(stored(other)) == {far["event_id"]}
    assert old.about() == ("Erased person", "", [], f"gone:{old.user_id}", False, True)
    assert recent.about()[0] == called.about()[0] == other.about()[0] == "Test Person"
    ran = dict(
        sql("SELECT kind, deleted FROM retention WHERE tenant_id = $1 AND ran_at > now() - "
            "interval '5 minutes'", acme)
    )  # fmt: skip
    assert set(ran) == set(KINDS) and all(ran.values())

    # Nothing is left to do, so ClickHouse has no more work.
    count = "SELECT count() FROM system.mutations WHERE table = 'events'"
    before = as_owner(count)
    tidy()
    assert as_owner(count) == before
    assert set(dict(sql("SELECT kind, days FROM retention WHERE tenant_id = $1", acme)).values()) \
        == set(KINDS.values())  # fmt: skip


def as_owner(query):
    owner = dev.environment("owner")
    answer = httpx.post(
        owner["PHAROS_CLICKHOUSE_URL"],
        content=query.encode(),
        headers={
            "X-ClickHouse-User": owner["PHAROS_CLICKHOUSE_USER"],
            "X-ClickHouse-Key": owner["PHAROS_CLICKHOUSE_PASSWORD"],
        },
        timeout=30,
    )
    return answer.raise_for_status().text


def test_an_open_case_stays_and_keeps_its_person(server):
    acme = server.companies["acme"][0]
    for kind in ("incidents", "people"):
        dev.admin("keep", acme, kind, "30")
    working, stopped = Somebody(acme, 40), Somebody(acme, 40)
    made = keep(working, OLD, working.action(new_id("ses"), "a text"), status="working")
    sql(
        """INSERT INTO stops (tenant_id, stop_id, kind, user_id, agent, reason, made_by)
           VALUES ($1, $2, 'agent', $3, 'codex', 'only for a test', $3)""",
        acme,
        new_id("stp"),
        stopped.user_id,
    )
    tidy()
    assert "incident" in rows_of(made)
    assert working.about()[0] == stopped.about()[0] == "Test Person"


def test_the_api_cannot_make_something_old(server):
    """The cleaner deletes by these times, so nobody else may set them back."""
    acme = server.companies["acme"][0]
    person = Somebody(acme)
    made = keep(person, dict.fromkeys(OLD, 1), person.action(new_id("ses"), "a text"))
    changes = {
        "sessions": ("stored_at", "session_id", made["session"]),
        "incidents": ("updated_at", "incident_id", made["incident"]),
        "users": ("groups_seen_at", "user_id", person.user_id),
    }
    sql("UPDATE users SET groups_seen_at = now() WHERE user_id = $1", person.user_id)

    async def run(table, column, key, value):
        connection = await asyncpg.connect(dev.environment("api")["PHAROS_DATABASE_URL"])
        try:
            await connection.execute("SELECT set_config('pharos.tenant_id', $1, false)", acme)
            return await connection.fetchval(
                f"""UPDATE {table} SET {column} = '2000-01-01' WHERE {key} = $1
                    RETURNING {column} > now() - interval '2 days'""",  # noqa: S608
                value,
            )
        finally:
            await connection.close()

    for table, change in changes.items():
        assert asyncio.run(run(table, *change)) is True, table


# Who may delete


def refused(part, tenant_id, *commands):
    async def run():
        connection = await asyncpg.connect(dev.environment(part)["PHAROS_DATABASE_URL"])
        try:
            await connection.execute("SELECT set_config('pharos.tenant_id', $1, false)", tenant_id)
            for command in commands:
                with pytest.raises(asyncpg.InsufficientPrivilegeError):
                    await connection.execute(command)
        finally:
            await connection.close()

    asyncio.run(run())


def test_nobody_else_can_delete(server):
    acme = server.companies["acme"][0]
    person = Somebody(acme)
    event = person.action(new_id("ses"), "a text")
    made = keep(person, dict.fromkeys(OLD, 5), event)
    erasure = ask(person)
    for part in ("api", "worker"):
        refused(
            part,
            acme,
            "DELETE FROM sessions",
            "DELETE FROM access_log",
            "UPDATE access_log SET reason = 'x'",
            "DELETE FROM erasures",
            "UPDATE retention SET days = 30",
            "INSERT INTO retention (tenant_id, kind) VALUES ('x', 'events')",
            "SELECT all_tenants()",
            f"UPDATE erasures SET status = 'done' WHERE erasure_id = '{erasure}'",  # noqa: S608
            f"UPDATE erasures SET first_at = now() WHERE erasure_id = '{erasure}'",  # noqa: S608
            f"""INSERT INTO erasures (tenant_id, erasure_id, user_id, asked_by, first_at)
                SELECT tenant_id, '{new_id("ers")}', user_id, user_id, now() FROM users
                WHERE user_id = '{person.user_id}'""",  # noqa: S608
        )

        async def delete(history):
            tomorrow = datetime.now(UTC) + timedelta(days=1)
            # The reader finds the rows, and then ClickHouse refuses. The writer cannot even look.
            with pytest.raises(HistoryRefused):
                await history.delete_events(acme, tomorrow)
            with pytest.raises(HistoryRefused):
                await history._send({}, b"ALTER TABLE pharos.events DELETE WHERE 1")
            with pytest.raises(HistoryRefused):
                await history._send({}, b"DELETE FROM pharos.events WHERE 1")
            with pytest.raises(HistoryRefused):
                await history._send({}, b"TRUNCATE TABLE pharos.events")

        with_history(part, delete)
    refused(
        "cleaner",
        acme,
        "SELECT name FROM users",
        "SELECT reason FROM access_log",
        "SELECT summary FROM approvals",
        "UPDATE access_log SET reason = 'x'",
        "UPDATE retention SET days = 30",
        "DELETE FROM users",
        "DELETE FROM stops",
    )

    async def look(history):
        for command in (
            b"SELECT body FROM pharos.events",
            b"SELECT preview FROM pharos.events",
            b"ALTER TABLE pharos.events UPDATE body = '' WHERE 1",
            b"TRUNCATE TABLE pharos.events",
        ):
            with pytest.raises(HistoryRefused):
                await history._send({"pharos_tenant_id": acme}, command)
        count = "SELECT count() AS found FROM pharos.events WHERE tenant_id != {tenant_id:String}"
        assert int((await history.find(acme, count))[0]["found"]) == 0

    with_history("cleaner", look)
    assert rows_of(made) == EVERYTHING and stored(person) == {event["event_id"]: "a text"}


def test_a_decision_counts_once_and_has_the_time_of_the_database(server):
    person = Somebody(server.companies["acme"][0])
    erasure = ask(person)
    decide(erasure, person.tenant_id, until="now() + interval '1 year'")
    ((until,),) = sql("SELECT decided_at FROM erasures WHERE erasure_id = $1", erasure)
    assert until < datetime.now(UTC) + timedelta(minutes=5)
    refused(
        "api",
        person.tenant_id,
        f"UPDATE erasures SET status = 'refused' WHERE erasure_id = '{erasure}'",  # noqa: S608
        f"UPDATE erasures SET person_left = true WHERE erasure_id = '{erasure}'",  # noqa: S608
    )


# One person


def ask(person):
    made = new_id("ers")
    sql(
        "INSERT INTO erasures (tenant_id, erasure_id, user_id, asked_by) VALUES ($1, $2, $3, $3)",
        person.tenant_id,
        made,
        person.user_id,
    )
    return made


def decide(erasure, tenant_id, left=False, until="now()"):
    """Approve it as the API does, with its user of the database."""
    officer = Somebody(tenant_id)

    async def run():
        database = Database(dev.environment("api")["PHAROS_DATABASE_URL"])
        await database.open()
        try:
            async with database.company(tenant_id) as connection:
                await connection.execute(
                    f"""UPDATE erasures SET status = 'approved', person_left = $3,
                            decided_by = $4, decided_at = {until}, answer = 'We delete it all'
                        WHERE tenant_id = $1 AND erasure_id = $2""",  # noqa: S608
                    tenant_id,
                    erasure,
                    left,
                    officer.user_id,
                )
        finally:
            await database.close()

    asyncio.run(run())


def state(erasure):
    return sql(
        """SELECT status, first_at IS NOT NULL, done_at IS NOT NULL FROM erasures
           WHERE erasure_id = $1""",
        erasure,
    )[0]


def test_from_the_approval_to_the_end(server):
    acme = server.companies["acme"][0]
    person, other = Somebody(acme), Somebody(acme)
    new = dict.fromkeys(OLD, 5)
    named, theirs = (one.action(new_id("ses"), "a text") for one in (person, other))
    made, foreign = keep(person, new, named), keep(other, new, theirs)
    more = person.action(new_id("ses"), "nobody needs it")
    going_on = person.action(new_id("ses"), "before")
    put(acme, now(), [more, going_on])
    wait_for(lambda: len(stored(person)) == 3)
    wait_for(lambda: sql("SELECT 1 FROM sessions WHERE session_id = $1", going_on["session"]["id"]))
    opened = incident(person, [more["event_id"]], "new")
    erasure = ask(person)
    tidy()
    assert state(erasure) == ("waiting", False, False) and len(stored(person)) == 3

    waiting = person.action(new_id("ses"), "still in the queue")
    received = now()
    decide(erasure, acme, left=True)
    tidy()
    assert state(erasure) == ("approved", False, False)  # an incident is open
    assert len(stored(person)) == 3
    sql("DELETE FROM incidents WHERE incident_id = $1", opened)

    # What came before the approval and is stored only now, and what came after it.
    after = person.action(going_on["session"]["id"], "after")
    put(acme, received, [waiting])
    put(acme, now(1), [after])
    wait_for(lambda: after["event_id"] in stored(person))
    tidy(timedelta(hours=1))
    assert state(erasure) == ("approved", True, False)
    # The event that a closed incident names stays without its text.
    assert stored(person) == {named["event_id"]: "", after["event_id"]: "after"}
    assert rows_of(made) == {"incident", "log"}
    assert sql("SELECT session_id FROM sessions WHERE user_id = $1", person.user_id) == [
        (going_on["session"]["id"],)
    ]
    tidy(timedelta(hours=1))
    assert state(erasure) == ("approved", True, False)  # it is too early for the second pass

    # A batch that was being stored during the first pass.
    late = person.action(new_id("ses"), "on its way")
    with_history("worker", lambda history: history.add([Batch(acme, received, [late])]))
    tidy()
    assert state(erasure) == ("done", True, True)
    assert set(stored(person)) == {named["event_id"], after["event_id"]}
    assert person.about()[:4] == ("Erased person", "", [], f"gone:{person.user_id}")
    assert rows_of(foreign) == EVERYTHING and stored(other) == {theirs["event_id"]: "a text"}

    # An old backup was restored.
    with_history("worker", lambda history: history.add([Batch(acme, received, [more])]))
    assert dev.admin("repeat-erasures", acme)
    assert state(erasure) == ("approved", False, False)
    tidy()
    tidy()
    assert state(erasure) == ("done", True, True)
    assert set(stored(person)) == {named["event_id"], after["event_id"]}


def test_somebody_who_left_loses_the_name_also_after_a_sign_in(server):
    person = Somebody(server.companies["acme"][0])
    erasure = ask(person)
    decide(erasure, person.tenant_id, left=True)
    sql("UPDATE users SET groups_seen_at = now() WHERE user_id = $1", person.user_id)
    tidy()
    tidy()
    assert state(erasure)[0] == "done"
    assert person.about()[0] == "Erased person"
