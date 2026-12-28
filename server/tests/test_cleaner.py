"""What deletes, without the real databases. tests/live/test_live_cleaner.py has those."""

import asyncio
import json
import re
from contextlib import asynccontextmanager
from datetime import UTC, datetime, timedelta
from importlib import resources

import httpx
import pytest

from pharos_server import admin, retention
from pharos_server.history import _MOST_KEPT, History, HistoryError
from pharos_server.ids import new_id
from pharos_server.queue import Batch
from pharos_server.settings import Settings
from pharos_server.workers import store
from pharos_server.workers.cleaner import Cleaner, oldest_day

COMPANY, OTHER = new_id("ten"), new_id("ten")
PRIYA, LEO = new_id("usr"), new_id("usr")
DECIDED = datetime(2026, 3, 10, 12, 0, 0, 345600, UTC)


class Connection:
    """Writes down what is asked, and gives fixed answers."""

    def __init__(self, tables, tenant_id):
        self.tables, self.tenant_id = tables, tenant_id

    def _note(self, query, values):
        query = " ".join(query.split())
        assert not values or values[0] == self.tenant_id or "advisory" in query
        for word in self.tables.broken:
            if word in query:
                raise OSError("something private")
        self.tables.asked.append((query, values))
        return query

    async def execute(self, query, *values):
        query = self._note(query, values)
        return "DELETE 3" if query.startswith("DELETE") else "UPDATE 1"

    async def executemany(self, query, rows):
        for values in rows:
            self._note(query, values)

    async def fetchval(self, query, *values):
        query = self._note(query, values)
        if "EXISTS" in query:
            return self.tables.is_open
        return datetime.now(UTC) + self.tables.clock

    async def fetch(self, query, *values):
        query = self._note(query, values)
        if "FROM retention" in query:
            return self.tables.chosen
        if "max(decided_at)" in query:
            return [one for one in self.tables.erased if one["user_id"] in values[1]]
        if "FROM erasures" in query:
            return self.tables.approved if self.tenant_id == COMPANY else []
        if "unnest(event_ids)" in query:
            return [(one,) for one in self.tables.named]
        if query.startswith("UPDATE users"):
            return [{"user_id": values[2] or LEO}]
        raise AssertionError(query)


class Tables:
    def __init__(self):
        self.asked, self.broken, self.chosen, self.approved = [], [], [], []
        self.named, self.erased, self.is_open, self.held = [], [], False, 0
        self.clock = timedelta(0)  # how far the one of the database is ahead

    async def companies(self):
        return [COMPANY, OTHER]

    @asynccontextmanager
    async def company(self, tenant_id):
        self.held += 1
        yield Connection(self, tenant_id)
        self.held -= 1

    def queries(self, tenant_id=COMPANY, start=""):
        return [q for q, v in self.asked if v and v[0] == tenant_id and q.startswith(start)]


class Past:
    """Stands for the history."""

    def __init__(self, tables):
        self.tables, self.asked, self.later, self.broken = tables, [], {}, False

    def _note(self, *what):
        assert self.tables.held == 0, "a connection waits for ClickHouse"
        if self.broken:
            raise HistoryError("away")
        self.asked.append(what)
        return 7

    async def clear_previews(self, *what):
        return self._note("previews", *what)

    async def delete_events(self, *what):
        return self._note("events", *what)

    async def delete_person(self, *what):
        return self._note("person", *what)

    async def sessions_after(self, *what):
        self._note("after", *what)
        return self.later


def tidy(tables, past=None):
    past = past or Past(tables)
    asyncio.run(Cleaner(tables, past).once())
    return past


def ran(tables, tenant_id=COMPANY):
    return {v[1]: v[2] for q, v in tables.asked if "INTO retention" in q and v[0] == tenant_id}


# By age


def test_the_day_changes_at_midnight():
    late = datetime(2026, 3, 10, 23, 59, 59, tzinfo=UTC)
    india = datetime(2026, 3, 10, 4, 0, tzinfo=UTC).astimezone()
    assert oldest_day(30, late) == oldest_day(30, india) == datetime(2026, 2, 8, tzinfo=UTC)
    assert oldest_day(30, late + timedelta(seconds=1)) == datetime(2026, 2, 9, tzinfo=UTC)


def test_every_kind_of_every_company():
    tables = Tables()
    tables.chosen = [{"kind": "previews", "days": 5, "ran_at": None, "deleted": None}]
    past = tidy(tables)
    counts = {"previews": 7, "events": 10, "people": 1}
    expected = {kind: counts.get(kind, 3) for kind in retention.KINDS}
    assert ran(tables) == ran(tables, OTHER) == expected
    assert [one[0] for one in past.asked] == ["previews", "events"] * 2
    today = oldest_day(0, datetime.now(UTC))
    assert past.asked[0] == ("previews", COMPANY, today - timedelta(days=5))
    assert past.asked[1] == ("events", COMPANY, today - timedelta(days=400))
    when = {q: v[1] for q, v in tables.asked if q.startswith("DELETE") and " < $2" in q}
    assert when["DELETE FROM sessions WHERE tenant_id = $1 AND stored_at < $2"] == past.asked[1][2]
    assert {(today - one).days for one in when.values()} == {400, 180, 365, 730}
    # Nobody loses a case that is open, and requests that wait stay.
    (incidents,) = tables.queries(start="DELETE FROM incidents")
    assert "status = 'closed'" in incidents
    (asked,) = tables.queries(start="DELETE FROM erasures")
    assert "NOT IN ('waiting', 'approved')" in asked


@pytest.mark.parametrize("hours", [-9000, -2, 2, 9000])
def test_a_wrong_clock_deletes_nothing(hours, caplog):
    tables = Tables()
    tables.clock = timedelta(hours=hours)
    past = tidy(tables)
    assert past.asked == [] and "ClockError" in caplog.text
    assert not any(q.startswith(("DELETE", "UPDATE users")) for q, _ in tables.asked)


def test_a_problem_stops_nothing_else(caplog):
    tables = Tables()
    tables.broken = ["FROM reports"]
    past = Past(tables)
    past.broken = True
    tidy(tables, past)
    for tenant_id in (COMPANY, OTHER):
        assert set(ran(tables, tenant_id)) == {"approvals", "incidents", "access_log", "people"}
        # The list of sessions stays as long as the events are still there.
        assert not any("FROM sessions" in one for one in tables.queries(tenant_id))
    assert "OSError" in caplog.text and "private" not in caplog.text


def test_the_loop_goes_on_after_a_problem():
    class Away(Tables):
        async def companies(self):
            stop.set()
            raise OSError

    async def run():
        nonlocal stop
        stop = asyncio.Event()
        await asyncio.wait_for(Cleaner(Away(), None).run(stop), 5)

    stop = None
    asyncio.run(run())


# One person


def request(**changes):
    row = {"erasure_id": new_id("ers"), "user_id": PRIYA, "person_left": False}
    return {**row, "decided_at": DECIDED, "first_at": None, **changes}


def erase(tables, **changes):
    tables.approved = [request(**changes)]
    past = Past(tables)
    past.later = {"ses_later": DECIDED + timedelta(minutes=1)}
    tidy(tables, past)
    return past


def test_the_first_pass():
    tables = Tables()
    tables.named = [new_id("evt")]
    past = erase(tables)
    assert ("person", COMPANY, PRIYA, DECIDED, tables.named) in past.asked
    mine = [(q, v) for q, v in tables.asked if v[:2] == (COMPANY, PRIYA)]
    gone = {q.split()[2] for q, _ in mine if q.startswith("DELETE")}
    assert gone == {
        "sequence_events", "reports", "approvals", "chat_accounts", "chat_codes", "sessions",
        "vendor_events", "vendor_sessions",
    }  # fmt: skip
    (rest,) = [v for q, v in mine if q.startswith("DELETE FROM sessions")]
    assert rest[2] == ["ses_later"] and rest[3] > DECIDED
    assert "UPDATE sessions SET started_at" in " ".join(q for q, _ in mine)
    (marked,) = tables.queries(start="UPDATE erasures")
    assert "first_at = now()" in marked and "done" not in marked
    # An old name goes only by age here.
    assert all(v[2] is None for q, v in tables.asked if q.startswith("UPDATE users"))


@pytest.mark.parametrize("left", [True, False])
def test_the_second_pass(left):
    tables = Tables()
    tables.is_open = True  # it was looked at before the first pass
    erase(tables, first_at=DECIDED + timedelta(minutes=1), person_left=left)
    (marked,) = tables.queries(start="UPDATE erasures")
    assert "status = 'done'" in marked
    people = [v for q, v in tables.asked if q.startswith("UPDATE users") and v[2]]
    assert people == ([(COMPANY, DECIDED, PRIYA)] if left else [])


def test_an_open_incident_makes_it_wait(caplog):
    caplog.set_level("INFO")
    tables = Tables()
    tables.is_open = True
    past = erase(tables)
    assert not any(one[0] == "person" for one in past.asked)
    assert tables.queries(start="UPDATE erasures") == []
    assert not any(v[1:2] == (PRIYA,) for q, v in tables.asked if q.startswith("DELETE"))
    said = " ".join(one.getMessage() for one in caplog.records)
    assert tables.approved[0]["erasure_id"] in said
    assert PRIYA not in said and "incident" not in said


def test_it_is_not_marked_when_the_history_is_away():
    tables = Tables()
    tables.approved = [request(), request()]
    past = Past(tables)
    past.broken = True
    tidy(tables, past)
    assert tables.queries(start="UPDATE erasures") == []


# What ClickHouse is asked


def history(work, found=2):
    seen = []

    def answer(asked):
        seen.append(asked)
        return httpx.Response(200, text=json.dumps({"found": str(found)}) + "\n")

    async def run():
        made = History("http://history.test", "cleaner", "only for tests")
        await made.close()
        made._client = httpx.AsyncClient(
            transport=httpx.MockTransport(answer), base_url="http://history.test"
        )
        try:
            return await work(made)
        finally:
            await made.close()

    return asyncio.run(run()), seen


def test_a_mutation_only_with_a_reason():
    before = datetime(2026, 3, 1, tzinfo=UTC)
    count, seen = history(lambda one: one.clear_previews(COMPANY, before), 0)
    assert count == 0 and len(seen) == 1
    count, seen = history(lambda one: one.clear_previews(COMPANY, before))
    assert count == 2 and len(seen) == 2
    where = (
        f"tenant_id = ('{COMPANY}') AND "
        "received_at < toDateTime64('2026-03-01 00:00:00.000', 3, 'UTC') AND preview.size > 0"
    )
    assert seen[1].content.decode() == (
        f"ALTER TABLE pharos.events UPDATE preview = '' WHERE {where}"
    )
    assert where in seen[0].content.decode()
    assert seen[1].url.params["mutations_sync"] == "2"
    assert seen[1].url.params["pharos_tenant_id"] == COMPANY
    _, seen = history(lambda one: one.delete_events(COMPANY, before))
    assert seen[1].content.startswith(b"ALTER TABLE pharos.events DELETE WHERE tenant_id")


def test_the_events_of_one_person():
    _, seen = history(lambda one: one.delete_person(COMPANY, PRIYA, DECIDED, []))
    delete, empty = (one.content.decode() for one in seen if one.content.startswith(b"ALTER"))
    for one in (delete, empty):
        assert (
            f"user_id IN ('{PRIYA}') AND received_at <= toDateTime64('2026-03-10 12:00:00.345'"
            in one
        )  # noqa: E501
    assert "event_id" not in delete and "UPDATE preview" in empty


def test_a_long_list_of_events_that_stay():
    kept = [new_id("evt") for _ in range(2 * _MOST_KEPT + 1)]
    _, seen = history(lambda one: one.delete_person(COMPANY, PRIYA, DECIDED, [*kept, *kept]))
    asked = [one.content.decode() for one in seen if b" DELETE " in one.content]
    assert len(asked) == 3 and max(map(len, asked)) < 256 << 10
    assert max(len(str(one.url)) for one in seen) < 500

    def goes(event_id):
        """How many of the questions delete this event."""
        count = 0
        for one in asked:
            names = re.search(r"NOT IN \(([^)]*)\)", one)[1]
            low = re.search(r"event_id > \('(\w+)'\)", one)
            high = re.search(r"event_id <= \('(\w+)'\)", one)
            count += (
                f"'{event_id}'" not in names
                and (not low or event_id > low[1])
                and (not high or event_id <= high[1])
            )
        return count

    assert not any(map(goes, kept[::97])) and not any(
        map(goes, sorted(kept)[_MOST_KEPT - 1 :: 1000])
    )
    assert {goes(new_id("evt")) for _ in range(20)} == {1}
    assert goes("evt_0") == goes("evt_Z") == 1


def test_only_ids_get_into_a_question():
    with pytest.raises(HistoryError):
        history(lambda one: one.delete_events("x') OR 1 --", DECIDED))
    with pytest.raises(HistoryError):
        history(lambda one: one.delete_person(COMPANY, PRIYA, DECIDED, ["x') OR ('1"]))


# The store worker


def test_a_late_batch_of_an_erased_person():
    tables = Tables()
    tables.erased = [{"user_id": PRIYA, "until": DECIDED}]

    def batch(at, tenant_id=COMPANY):
        events = [{"actor": {"user_id": one}} for one in (PRIYA, LEO)]
        return Batch(tenant_id, at, events)

    def left(*batches):
        worker = store.Worker(tables, None, None)
        found = asyncio.run(worker._without_erased(list(batches)))
        return [[one["actor"]["user_id"] for one in batch.events] for batch in found]

    early, late = batch("2026-03-10T12:00:00.345Z"), batch("2026-03-10T12:00:00.346Z")
    assert left(early, late) == [[LEO], [PRIYA, LEO]]
    assert len(early.events) == 2  # the queue still has it as it was
    assert left(Batch(COMPANY, early.received_at, [])) == [[]]


# The days, and the commands


def test_the_days_are_the_ones_of_the_database():
    text = (resources.files("pharos_server") / "migrations/0010_privacy.sql").read_text("utf-8")
    found = re.findall(r"WHEN '(\w+)' THEN days BETWEEN (\d+) AND (\d+)", text)
    assert {one: (int(a), int(b)) for one, a, b in found} == retention.BOUNDS
    assert tuple(one[0] for one in found) == retention.KINDS
    for kind, days in retention.DEFAULTS.items():
        assert retention.BOUNDS[kind][0] <= days <= retention.BOUNDS[kind][1]


def test_what_people_see():
    tables = Tables()
    tables.chosen = [
        {"kind": "events", "days": None, "ran_at": DECIDED, "deleted": 0},
        {"kind": "people", "days": 30, "ran_at": None, "deleted": None},
    ]
    found = asyncio.run(retention.listed(Connection(tables, COMPANY), COMPANY))
    assert [one["kind"] for one in found] == list(retention.KINDS)
    assert found[1]["days"] == 400 and found[1]["deleted"] == 0
    assert found[1]["ran_at"].startswith("2026-03-10T12:00:00")
    assert found[6] == {"kind": "people", "days": 30, "ran_at": None, "deleted": None}


@pytest.mark.parametrize(
    ("kind", "days"), [("previews", 31), ("previews", 0), ("access_log", 364), ("notes", 30)]
)
def test_wrong_days(kind, days):
    with pytest.raises(admin.AdminError):
        asyncio.run(admin.keep(Settings(), COMPANY, kind, days))


@pytest.mark.parametrize(
    "address", ["http://127.0.0.1/x", "x", "https://", "https://a.test/" + "x" * 500]
)
def test_wrong_addresses(address):
    with pytest.raises(admin.AdminError):
        asyncio.run(admin.set_notice(Settings(), COMPANY, address))


def test_the_commands(monkeypatch, capsys):
    asked = []

    def stand_in(name):
        async def work(settings, *words):
            asked.append((name, *words))
            return "done"

        monkeypatch.setattr(admin, name, work)

    for name in ("keep", "set_notice", "repeat_erasures"):
        stand_in(name)
    assert admin.main(["keep", COMPANY, "events", "90"]) == 0
    assert admin.main(["notice", COMPANY, "none"]) == 0
    assert admin.main(["repeat-erasures", COMPANY]) == 0
    assert asked == [
        ("keep", COMPANY, "events", 90),
        ("set_notice", COMPANY, "none"),
        ("repeat_erasures", COMPANY),
    ]
    assert capsys.readouterr().out == "done\n" * 3
