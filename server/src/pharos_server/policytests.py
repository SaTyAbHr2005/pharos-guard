"""Test a change of a policy on past events, and say what the silent policies would have done.
See docs/contracts.md section 14, "Testing a change".

Only numbers for the company come out, and below 5 people only totals (D-075).
"""

import asyncio
import json
from collections import Counter
from collections.abc import AsyncIterator, Iterable
from datetime import UTC, datetime, timedelta
from typing import Any

from . import bundles, policies
from .accesslog import write_down
from .api.callers import write_time
from .bundles import DecisionError
from .datamap import PLACES
from .signin import Person

MOST_EVENTS = 50_000
MOST_IN_PART = 2000
MAX_PART = 16 << 20  # bytes of one request, with the policies
LONGEST = 45.0  # seconds
FEWEST_PEOPLE = 5
MOST_SHOWN = 20
_LEAST_ROOM = 6 << 20  # bytes for events. One event is never larger, see api/devices.py
_MOST_NAMES = 100_000  # that are counted at a time
_SILENT_PART = 200  # policies in one question. They are a part of its address
_TURNS = asyncio.Semaphore(2)  # tests at the same time in this process. Nobody waits for it

_ASKED = """event_type IN ('prompt_submitted', 'action_decided', 'action_finished')"""
# An answer that nobody checked has none of the two, so it was no question. One that went
# through has only the basis. Nobody was asked about what was imported.
_WAS_ASKED = """(NOT JSONExtractBool(body, 'imported')
    AND (JSONExtractRaw(body, 'verdict') NOT IN ('', 'null')
        OR JSONExtractRaw(body, 'basis') NOT IN ('', 'null')))"""
# The clock of the server counts, because the one of a device can be wrong.
_KEYS = f"""
SELECT toUnixTimestamp64Milli(received_at) AS at, event_id, size
FROM pharos.events FINAL
PREWHERE received_at >= fromUnixTimestamp64Milli({{start:Int64}}, 'UTC') AND {_ASKED}
WHERE tenant_id = {{tenant_id:String}} AND {_WAS_ASKED}
ORDER BY received_at DESC, event_id DESC LIMIT {{most:UInt32}}"""  # noqa: S608
FIELDS = ("actor", "agent", "tool", "effects", "findings", "verdict", "basis")
# Only what pharos-decision needs. The column with the previews is not read.
_EVENTS = (
    f"""
SELECT at, event_id, user_id, session_id, event_type, goals, {", ".join(FIELDS)}
FROM (
    SELECT toUnixTimestamp64Milli(received_at) AS at, event_id, user_id, session_id, event_type,
        {", ".join(f"JSONExtractRaw(body, '{name}') AS {name}" for name in FIELDS)},
"""  # noqa: S608
    + PLACES
    + f"""    FROM pharos.events FINAL
    PREWHERE received_at >= fromUnixTimestamp64Milli({{first:Int64}}, 'UTC')
        AND received_at <= fromUnixTimestamp64Milli({{last:Int64}}, 'UTC') AND {_ASKED}
    WHERE tenant_id = {{tenant_id:String}} AND {_WAS_ASKED}
    AND (toUnixTimestamp64Milli(received_at), event_id) >= ({{first:Int64}}, {{first_id:String}})
    AND (toUnixTimestamp64Milli(received_at), event_id) <= ({{last:Int64}}, {{last_id:String}})
)
ORDER BY at DESC, event_id DESC LIMIT {{most:UInt32}}"""
)
# One row for the total of each policy, and one for each name. An event with an older number was
# decided before the policy became silent.
_SILENT = f"""
SELECT policy, tupleElement(one, 1) AS what, tupleElement(one, 2) AS name, count() AS number,
    uniqExact((user_id, session_id)) AS sessions, uniqExact(user_id) AS people
FROM (
    SELECT user_id, session_id,
        arrayJoin(arrayFilter(
            one -> has({{ids:Array(String)}}, one)
                AND JSONExtractUInt(body, 'verdict', 'bundle_version')
                    >= arrayElement({{versions:Array(UInt64)}},
                        indexOf({{ids:Array(String)}}, one)),
            arrayDistinct(JSONExtract(body, 'verdict', 'silent_policy_ids', 'Array(String)'))
        )) AS policy,
        arrayConcat(
            [('total', ''), ('day', toString(toDate(received_at, 'UTC'))),
                ('agent', JSONExtractString(body, 'agent', 'product'))],
            arrayMap(one -> ('effect', one), multiIf(
                event_type = 'prompt_submitted', ['submit_prompt'],
                event_type = 'action_finished', ['receive_result'],
                arrayDistinct(arrayMap(one -> JSONExtractString(one, 'type'),
                    JSONExtractArrayRaw(body, 'effects')))))) AS names
    FROM pharos.events FINAL
    PREWHERE received_at >= fromUnixTimestamp64Milli({{start:Int64}}, 'UTC') AND {_ASKED}
    WHERE tenant_id = {{tenant_id:String}}
)
ARRAY JOIN names AS one
GROUP BY policy, what, name
ORDER BY number DESC, name LIMIT 100 BY policy, what"""  # noqa: S608


class BusyError(RuntimeError):
    """Another test is still running."""


class NamesPersonError(ValueError):
    """The policy is about one person, so a test would say what this person did."""


class TooLargeError(RuntimeError):
    """The policies leave no room for events."""


async def test_change(outside: Any, person: Person, change_id: str, days: int) -> dict[str, Any]:
    """Decide the questions of the last days again, with and without a change."""
    sets = await policies.find_sets(outside, person, change_id)
    # Once it was sent, only somebody else can test it again. Otherwise the person who made it
    # could replace the test that the second person has read.
    allowed = "draft" if sets.row["made_by"] == person.user_id else "waiting"
    if sets.row["status"] != allowed:
        raise policies.WrongStatusError
    before, after = await policies.words_of(outside, person, sets)
    if any(words[one]["names_person"] for words in (before, after) for one in sets.changed
           if one in words):  # fmt: skip
        raise NamesPersonError
    new, name = sets.after, sets.row["policy_id"]
    enforced = {one["id"] for one in sets.current.policies if one["mode"] == "enforce"}
    # A silent policy is tested as if it was enforced. But when it is enforced today, the test has
    # to show what nothing would stop any more.
    if sets.row["kind"] == "set" and name not in enforced:
        new = [one | {"mode": "enforce"} if one["id"] == name else one for one in new]
    start = await asyncio.to_thread(_start_of_request, sets.current.policies, new)
    if MAX_PART - len(start) < _LEAST_ROOM:
        raise TooLargeError
    if _TURNS.locked():
        raise BusyError
    async with _TURNS:
        tenant_id = person.tenant_id
        turn = await outside.database.take_turn(f"policy-test/{tenant_id}", tenant_id)
        if turn is None:
            raise BusyError
        try:
            async with outside.database.company(tenant_id) as connection:
                await write_down(connection, person, "test_policy", change_id=change_id)
            count = Count()
            complete = await _count(outside, tenant_id, days, start, count)
        finally:
            await outside.database.end_turn(turn, tenant_id)
    test = {
        "at": write_time(datetime.now(UTC)),
        "days": days,
        "bundle_version": sets.current.version,
        "asked": count.asked,
        "fixed": count.fixed,
        "unknown": count.unknown,
        "complete": complete,
        **count.result(),
    }
    await policies.keep_test(outside, person, sets, test)
    return test


def _start_of_request(before: list[dict[str, str]], after: list[dict[str, str]]) -> bytes:
    text = json.dumps({"before": before, "after": after}, ensure_ascii=False)
    return text[:-1].encode() + b', "events": ['


class Count:
    """The numbers of a test. The people stay in here."""

    def __init__(self) -> None:
        self.asked = self.fixed = self.unknown = self.changed = 0
        self.people: set[str] = set()
        self.sessions: set[tuple[str, str]] = set()
        self.outcomes: Counter[tuple[str, str]] = Counter()
        self.names = {one: Counter() for one in ("agents", "effects", "places")}
        self.days: Counter[str] = Counter()

    def add(self, rows: list[dict[str, Any]], answer: dict[str, Any]) -> None:
        """Count one part. Nothing of it counts when the answer is not right."""
        try:
            numbers = [int(answer[name]) for name in ("asked", "fixed", "unknown")]
            changed = [
                (rows[one["index"]], (one["before"]["outcome"], one["after"]["outcome"]))
                for one in answer["changed"]
                if one["index"] >= 0
            ]
        except (KeyError, IndexError, TypeError, ValueError):
            raise DecisionError("pharos-decision answered something else") from None
        self.asked += numbers[0]
        self.fixed += numbers[1]
        self.unknown += numbers[2]
        for row, outcome in changed:
            self.changed += 1
            self.outcomes[outcome] += 1
            self.people.add(row["user_id"])
            self.sessions.add((row["user_id"], row["session_id"]))
            day = datetime.fromtimestamp(int(row["at"]) / 1000, UTC)
            self.days[day.strftime("%Y-%m-%d")] += 1
            event = row["event"]
            self._add("agents", [(event["agent"] or {}).get("product")])
            self._add("effects", _effects(event))
            self._add("places", row["goals"])

    def _add(self, kind: str, names: Iterable[str | None]) -> None:
        counter = self.names[kind]
        counter.update({one for one in names if one})
        # An agent can name any number of places. The rare ones are not shown anyway.
        if len(counter) > _MOST_NAMES:
            self.names[kind] = Counter(dict(counter.most_common(_MOST_NAMES // 2)))

    def result(self) -> dict[str, Any]:
        """Return what may be shown."""
        few = len(self.people) < FEWEST_PEOPLE
        outcomes = sorted(self.outcomes.items(), key=lambda one: (-one[1], one[0]))
        return {
            "changed": self.changed,
            "sessions": len(self.sessions),
            "few_people": few,
            "outcomes": [
                {"before": before, "after": after, "count": number}
                for (before, after), number in outcomes
            ],
            **{kind: [] if few else _most(names.items()) for kind, names in self.names.items()},
            "by_day": [] if few else _by_day(self.days.items()),
        }


def _effects(event: dict[str, Any]) -> set[str]:
    """Return the effects of a question, as the policies saw them."""
    whole = {"prompt_submitted": "submit_prompt", "action_finished": "receive_result"}
    if name := whole.get(event["event_type"]):
        return {name}
    return {one["type"] for one in event["effects"] or []}


def _most(names: Iterable[tuple[str, int]]) -> list[dict[str, Any]]:
    found = sorted(names, key=lambda one: (-one[1], one[0]))[:MOST_SHOWN]
    return [{"name": name, "count": number} for name, number in found]


def _by_day(days: Iterable[tuple[str, int]]) -> list[dict[str, Any]]:
    return [{"day": day, "count": number} for day, number in sorted(days)]


async def _count(outside: Any, tenant_id: str, days: int, start: bytes, count: Count) -> bool:
    """Ask about one part after the other, the newest first. Return whether it was everything."""
    begin = _milliseconds(datetime.now(UTC) - timedelta(days=days))
    complete = True
    try:
        async with asyncio.timeout(LONGEST) as limit:
            keys = await outside.history.find(tenant_id, _KEYS, start=begin, most=MOST_EVENTS + 1)
            complete = len(keys) <= MOST_EVENTS
            for part in _parts(keys[:MOST_EVENTS], MAX_PART - len(start)):
                rows = await _read(outside.history, tenant_id, part)
                # Something was deleted since then, or there were too many doubles.
                complete = complete and len(rows) == len(part)
                async for some, body in _requests(rows, start):
                    count.add(some, await outside.engine.decide_again(body))
    except TimeoutError:
        if not limit.expired():
            raise
        return False
    return complete


def _parts(keys: list[dict[str, Any]], room: int) -> Iterable[list[dict[str, Any]]]:
    """Cut the list so that no part is too large. A letter has at most 4 bytes."""
    part, size = [], 0
    for one in keys:
        if part and (len(part) == MOST_IN_PART or size + one["size"] > room // 4):
            yield part
            part, size = [], 0
        part.append(one)
        size += one["size"]
    if part:
        yield part


async def _read(history: Any, tenant_id: str, part: list[dict[str, Any]]) -> list[dict[str, Any]]:
    """Return the events of one part."""
    newest, oldest = part[0], part[-1]
    rows = await history.find(
        tenant_id,
        _EVENTS,
        first=int(oldest["at"]),
        first_id=oldest["event_id"],
        last=int(newest["at"]),
        last_id=newest["event_id"],
        most=len(part) + 100,
    )
    # An event that a device sent again later can be in two parts. It counts where the list has it.
    wanted = {(int(one["at"]), one["event_id"]) for one in part}
    return [one for one in rows if (int(one["at"]), one["event_id"]) in wanted]


async def _requests(
    rows: list[dict[str, Any]], start: bytes
) -> AsyncIterator[tuple[list[dict[str, Any]], bytes]]:
    """Return the events with the body of the request about them. This is almost always one, but
    how large it is is only known here."""
    texts = await asyncio.to_thread(lambda: [_write(row) for row in rows])
    first, size = 0, len(start)
    for number, text in enumerate(texts):
        if number > first and size + len(text) + 3 > MAX_PART:
            yield rows[first:number], start + b",".join(texts[first:number]) + b"]}"
            first, size = number, len(start)
        size += len(text) + 1
    if texts:
        yield rows[first:], start + b",".join(texts[first:]) + b"]}"


def _write(row: dict[str, Any]) -> bytes:
    """Read the fields of an event, keep them for the numbers, and write them for the engine."""
    event = {"event_type": row["event_type"]}
    event |= {name: json.loads(row.pop(name) or "null") for name in FIELDS}
    if not _fits(event):  # an older or a wrong event. The engine counts it as unknown
        del event["basis"]
    text = json.dumps(event, ensure_ascii=False, separators=(",", ":")).encode()
    # The rest is not needed any more.
    row["event"] = {name: event[name] for name in ("event_type", "agent", "effects")}
    return text


def _fits(event: dict[str, Any]) -> bool:
    """Say whether the basis belongs to this event. A device can send anything, and one wrong
    event would make the engine refuse the whole part."""
    basis = event["basis"]
    if basis is None or event["agent"] is None:
        return False
    if (event["event_type"] == "prompt_submitted") != (event["tool"] is None):
        return False
    asked, removable = basis["asked"], basis["removable"]
    if asked and len(asked) != len(event["effects"]):
        return False
    return removable is None or removable <= len(event["findings"])


def _milliseconds(moment: datetime) -> int:
    return int(moment.timestamp() * 1000)


# Silent policies


async def silent(outside: Any, person: Person, days: int) -> dict[str, Any]:
    """Say what the silent policies of the newest bundle would have changed."""
    start = datetime.now(UTC) - timedelta(days=days)
    async with outside.database.company(person.tenant_id) as connection:
        current = await bundles.read(connection, outside.keys, person.tenant_id)
        since = {}
        if current:
            since = await policies.silent_since(connection, person.tenant_id, current)
        await write_down(connection, person, "silent_results")
    words = await policies.words_now(outside, current) if since else {}
    found: dict[str, dict[str, list[dict[str, Any]]]] = {one: {} for one in since}
    ids = list(since)
    for first in range(0, len(ids), _SILENT_PART):
        part = ids[first : first + _SILENT_PART]
        rows = await outside.history.find(
            person.tenant_id,
            _SILENT,
            start=_milliseconds(start),
            ids="[" + ",".join(f"'{one}'" for one in part) + "]",  # only a-z, 0-9, _ and dots
            versions="[" + ",".join(str(since[one][0]) for one in part) + "]",
        )
        for row in rows:
            found[row["policy"]].setdefault(row["what"], []).append(row)
    return {
        "from": write_time(start),
        "policies": [_silent_policy(one, words[one], since[one][1], found[one]) for one in ids],
    }


def _silent_policy(
    policy_id: str, words: dict[str, Any], since: datetime, found: dict[str, list[dict[str, Any]]]
) -> dict[str, Any]:
    total = found["total"][0] if "total" in found else {"number": 0, "sessions": 0, "people": 0}
    few = int(total["people"]) < FEWEST_PEOPLE

    def names(what: str) -> list[tuple[str, int]]:
        rows = [] if few else found.get(what, [])
        return [(row["name"], int(row["number"])) for row in rows if row["name"]]

    return {
        "id": policy_id,
        "title": words["title"],
        "result": words["result"],
        "since": write_time(since),
        "changed": int(total["number"]),
        "sessions": int(total["sessions"]),
        "few_people": few,
        "agents": _most(names("agent")),
        "effects": _most(names("effect")),
        "by_day": _by_day(names("day")),
    }
