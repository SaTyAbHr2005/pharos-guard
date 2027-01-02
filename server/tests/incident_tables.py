"""Stands in for PostgreSQL in the tests of incidents and stops. It keeps rows like the tables
do, and knows only the queries of these modules. The live tests have the real queries."""

import contextlib
from datetime import UTC, datetime, timedelta

from pharos_server import accesslog, incidents, orders, stops
from pharos_server.api.callers import ADMIN, SECURITY
from pharos_server.ids import new_id
from pharos_server.signin import Device, NotSignedIn, Person
from pharos_server.workers import sequences

COMPANY, DEVICE = new_id("ten"), new_id("dev")
START = datetime(2026, 12, 25, 10, tzinfo=UTC)
PEOPLE = {
    name: Person(COMPANY, new_id("usr"), (), frozenset(roles), client)
    for name, roles, client in (
        ("priya", (), "pharos-dashboard"),
        ("sam", (SECURITY,), "pharos-dashboard"),
        ("mia", (SECURITY,), "pharos-dashboard"),
        ("ada", (ADMIN,), "pharos-dashboard"),
        ("sam at the edge", (SECURITY,), "pharos-edge"),
    )
}
PEOPLE["sam at the edge"] = Person(
    COMPANY, PEOPLE["sam"].user_id, (), frozenset({SECURITY}), "pharos-edge"
)
PRIYA, SAM, MIA = (PEOPLE[name].user_id for name in ("priya", "sam", "mia"))
NAMES = {PRIYA: "Priya", SAM: "Sam", MIA: "Mia", PEOPLE["ada"].user_id: "Ada"}
THIS_DEVICE = Device(COMPANY, DEVICE, PRIYA, ("finance",), b"")
_RANKS = {name: number for number, name in enumerate(incidents.SEVERITIES, 1)}


class SignIn:
    async def person(self, token):
        if token not in PEOPLE:
            raise NotSignedIn
        return PEOPLE[token]

    async def device(self, token):
        if token != "device":  # noqa: S105 - no password
            raise NotSignedIn
        return THIS_DEVICE


class Tables:
    def __init__(self):
        self.now = START
        self.incidents, self.history, self.news, self.log = {}, [], [], []
        self.stops, self.wanted, self.facts, self.levels = {}, [], {}, {}
        self.sessions = set()  # session, person and agent
        self.watched = set()  # the agents whose records are only read
        self.parents, self.devices, self.asked = {}, {DEVICE: PRIYA}, []
        self.hours, self.orders_at, self.held = 0, None, []

    @contextlib.asynccontextmanager
    async def company(self, tenant_id):
        assert tenant_id == COMPANY
        yield self

    # What the code of the evidence offers

    async def want(self, connection, tenant_id, incident_id, events):
        assert connection is self and incident_id in self.incidents
        self.wanted.append((incident_id, events))

    async def evidence_wanted(self, connection, tenant_id, device_id):
        assert (connection, tenant_id, device_id) == (self, COMPANY, DEVICE)
        return self.held

    async def listed(self, connection, tenant_id, incident_id):
        return [{"evidence_id": "evd_1"}]

    # Queries

    async def execute(self, query, *values):
        self.asked.append(query)
        if query == incidents._INSERT:
            names = ("user_id", "device_id", "rules", "severity", "session_ids", "event_ids")
            names += ("first_at", "last_at")
            self.incidents[values[1]] = {
                "incident_id": values[1], **dict(zip(names, values[2:], strict=True)),
                "status": "new", "result": None, "owner_id": None, "closed_at": None,
                "created_at": self.now, "updated_at": self.now,
            }  # fmt: skip
        elif query == incidents._UPDATE:
            names = ("rules", "severity", "session_ids", "event_ids", "first_at", "last_at")
            row = self.incidents[values[1]]
            row |= dict(zip(names, values[2:], strict=True)) | {"result": None, "closed_at": None}
            row["updated_at"] = self.now
            row["status"] = "new" if row["status"] == "closed" else row["status"]
        elif query == incidents._NEWS:
            self.news.append(values[1:])
        elif "INSERT INTO incident_history" in query:
            self.history.append((*values[1:], self.now))
        elif "INSERT INTO access_log" in query:
            line = dict(zip(accesslog.COLUMNS, values, strict=True))
            names = ("action", "incident_id", "stop_id", "session_id", "owner_id", "reason")
            self.log.append((NAMES[line["user_id"]], *(line[name] for name in (*names, "people"))))
        elif "SET owner_id" in query:
            self.incidents[values[1]]["owner_id"] = values[2]
        elif "SET status = $3" in query:
            at = self.now if values[2] == "closed" else None
            self.incidents[values[1]] |= dict(status=values[2], result=values[3], closed_at=at)
        elif "INSERT INTO stops" in query:
            names = ("kind", "session_id", "user_id", "agent", "stop_id", "reason", "incident_id")
            row = dict(zip((*names, "made_by"), values[1:], strict=True))
            self.stops[row["stop_id"]] = row | {
                "made_at": self.now, "lifted_by": None, "lifted_at": None
            }  # fmt: skip
        elif "UPDATE stops SET lifted_by" in query:
            self.stops[values[1]] |= {"lifted_by": values[2], "lifted_at": self.now}
        else:
            known = ("pg_advisory_xact_lock", "DELETE FROM", "SET status = 'expired'")
            assert any(one in query for one in known), query

    async def executemany(self, query, rows):
        if query == sequences._ADD_FACT:
            for row in rows:
                self.facts.setdefault((row[2], row[3], row[4]), row)
        elif "INSERT INTO connectors" in query:
            for _, device_id, connector, level, at in rows:
                self.levels[device_id, connector] = (level, at)

    def cursor(self, query, tenant_id, user_id, rule, first, last):
        assert query == sequences._FACTS
        found = sorted(
            (at, number, event, step, action, session, device)
            for _, person, name, step, event, action, session, at, number, device
            in self.facts.values() if (person, name) == (user_id, rule) and first <= at <= last
        )  # fmt: skip

        async def ready():
            return _Cursor(found)

        return ready()

    def _loaded(self, row):
        names = ("incident_id", "user_id", "rules", "severity", "session_ids", "event_ids")
        names += ("first_at", "last_at", "status", "device_id")
        return _Row((name, row[name]) for name in names)

    def _seen(self, row):
        about = row["user_id"] or self.devices[row["device_id"]]
        rank = 0 if row["status"] == "closed" else _RANKS[row["severity"]]
        names = {"about_name": NAMES[about], "owner_name": NAMES.get(row["owner_id"])}
        return row | names | {"about_id": about, "rank": rank}

    def _stop(self, row):
        people = {"name": NAMES.get(row["user_id"]), "made_by_name": NAMES[row["made_by"]]}
        return row | people | {"lifted_by_name": NAMES.get(row["lifted_by"])}

    async def fetch(self, query, *values):
        self.asked.append(query)
        if query == sequences._INCIDENTS:
            _, user_id, first, last = values
            return [
                self._loaded(one) for one in self.incidents.values()
                if one["user_id"] == user_id and one["last_at"] >= first and one["first_at"] <= last
            ]  # fmt: skip
        if query == sequences._OF_DEVICE:
            return [
                self._loaded(one) for one in self.incidents.values()
                if one["device_id"] == values[1] and (one["status"] != "closed"
                    or {*one["event_ids"]} & {*values[2]})
            ]  # fmt: skip
        if query == sequences._PARENTS:
            pairs = ((one, self.parents.get(one)) for one in values[2])
            return [{"session_id": a, "parent_session_id": b} for a, b in pairs if b]
        if query == sequences._LEVELS_NOW:
            names = ("device_id", "connector", "protection_level", "changed_at")
            return [
                dict(zip(names, (*name, *level), strict=True))
                for name, level in self.levels.items() if name[0] in values[1]
            ]  # fmt: skip
        if query == orders._STOPS:
            names = ("stop_id", "kind", "session_id", "agent")
            return [
                {name: one[name] for name in names} for one in self.stops.values()
                if one["lifted_at"] is None and one["user_id"] in (values[1], None)
            ]  # fmt: skip
        if "FROM incident_history" in query:
            keys = ("kind", "user_id", "text", "before", "after", "at")
            lines = [dict(zip(keys, one[1:], strict=True)) for one in self.history
                     if one[0] == values[1]]  # fmt: skip
            return [one | {"name": NAMES.get(one["user_id"])} for one in lines]
        if query.startswith(incidents._SELECT):
            _, is_open, owner, *after, limit = values
            rows = [self._seen(one) for one in self.incidents.values()]
            place = lambda one: (one["rank"], one["created_at"], one["incident_id"])  # noqa: E731
            rows = [
                one for one in rows
                if is_open in (None, one["status"] != "closed") and owner in (None, one["owner_id"])
                and (after[0] is None or place(one) < tuple(after))
            ]  # fmt: skip
            return sorted(rows, key=place, reverse=True)[:limit]
        assert query.startswith(stops._SELECT), query
        rows = [self._stop(one) for one in self.stops.values()]
        if "stop.incident_id = $2" in query:
            _, incident_id, user_id, sessions = values
            return [
                one for one in rows
                if one["incident_id"] == incident_id
                or (one["user_id"] == user_id and one["session_id"] in sessions)
            ]  # fmt: skip
        _, is_open, at, stop_id, limit = values
        place = lambda one: (one["made_at"], one["stop_id"])  # noqa: E731
        rows = [
            one for one in rows
            if is_open in (None, one["lifted_at"] is None)
            and (at is None or place(one) < (at, stop_id))
        ]  # fmt: skip
        return sorted(rows, key=place, reverse=True)[:limit]

    async def fetchrow(self, query, *values):
        self.asked.append(query)
        if query == orders._SEEN:
            step = timedelta(milliseconds=1)
            self.orders_at = max(self.now, (self.orders_at or self.now - step) + step)
            return {"orders_at": self.orders_at, "evidence_hours": self.hours}
        if query.startswith(incidents._SELECT):
            row = self.incidents.get(values[1])
            return row and self._seen(row)
        assert query.startswith(stops._SELECT), query
        if "stop.stop_id = $2" in query:
            row = self.stops.get(values[1])
            return row and self._stop(row)
        for one in self.stops.values():
            what = tuple(one[name] for name in ("kind", "session_id", "user_id", "agent"))
            if one["lifted_at"] is None and what == values[1:]:
                return self._stop(one)
        return None

    async def fetchval(self, query, *values):
        self.asked.append(query)
        if "count(*) FROM incidents" in query:
            return sum(one["status"] != "closed" for one in self.incidents.values())
        if "count(*) FROM stops" in query:
            return sum(one["lifted_at"] is None for one in self.stops.values())
        if "max(bundle_version)" in query:
            return 3
        if "security_role" in query:
            person = next((one for one in PEOPLE.values() if one.user_id == values[1]), None)
            return person and SECURITY in person.roles
        if "AND session_id = $3" in query:
            agents = [one[2] for one in self.sessions if one[:2] == (values[2], values[1])]
            return agents[0] in self.watched if agents else None
        if "SELECT 1 FROM users" in query:
            return values[1] in NAMES or None
        if "AND agent = $2" in query:
            known = values[1] in {one[2] for one in self.sessions}
            return values[1] in self.watched if known else None
        assert "SELECT 1 FROM incidents" in query, query
        return values[1] in self.incidents or None


class _Row(dict):
    """Gives its values when somebody goes through it, like a row of asyncpg."""

    def __iter__(self):
        return iter(self.values())


class _Cursor:
    def __init__(self, rows):
        self.rows = rows

    async def fetch(self, count):
        part, self.rows = self.rows[:count], self.rows[count:]
        return part
