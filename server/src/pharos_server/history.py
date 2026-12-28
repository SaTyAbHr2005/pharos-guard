"""ClickHouse: the event history. It speaks to its HTTP interface."""

import json
from collections.abc import Iterable
from dataclasses import dataclass
from datetime import UTC, datetime
from typing import Any, NamedTuple

import httpx

from .queue import Batch

_MAX_ANSWER = 64 << 20
_FIRST_WINS = 2**62
_MOST_KEPT = 5000  # IDs in one question. ClickHouse reads at most 256 KB of it

_SETUP = (
    "CREATE DATABASE IF NOT EXISTS pharos",
    # The sorting key holds the event ID, so the same event is one row. Of two rows
    # the one with the highest first_wins stays, and that is the one that came first.
    # There are no partitions by time, because a device can name any time.
    """
CREATE TABLE IF NOT EXISTS pharos.events (
    tenant_id       LowCardinality(String),
    session_id      String,
    device_id       String,
    device_sequence UInt64,
    event_id        String,
    event_type      LowCardinality(String),
    user_id         String,
    occurred_at     DateTime64(3, 'UTC'),
    received_at     DateTime64(3, 'UTC'),
    body            String CODEC(ZSTD(3)),
    size            UInt32,
    preview         String TTL toDateTime(received_at) + INTERVAL 30 DAY,
    first_wins      UInt64,
    INDEX by_device device_id TYPE bloom_filter GRANULARITY 4
) ENGINE = ReplacingMergeTree(first_wins)
ORDER BY (tenant_id, session_id, device_id, device_sequence, event_id)
SETTINGS fsync_after_insert = 1, fsync_part_directory = 1
""",
    """
CREATE ROW POLICY OR REPLACE one_company ON pharos.events
FOR SELECT USING tenant_id = getSetting('pharos_tenant_id') AND tenant_id != ''
TO pharos_reader, pharos_cleaner
""",
    "CREATE ROW POLICY OR REPLACE operator ON pharos.events FOR SELECT USING 1 TO CURRENT_USER",
)


MOST_EVENTS = 5000
# Imported events have the time in the place of a number, so that reading them twice gives the
# same row. They are far above every number that a device counts to, and nothing is missing
# between them. See workers/vendor_history.py.
IMPORTED_FROM = 10**15
_MAX_STORY = 16 << 20  # letters
_SIZES = """
SELECT device_id, device_sequence, event_id, size FROM pharos.events FINAL
WHERE tenant_id = {tenant_id:String} AND session_id = {session_id:String}
AND user_id = {user_id:String}
AND (device_id, device_sequence, event_id)
    > ({device_id:String}, {number:UInt64}, {event_id:String})
ORDER BY device_id, device_sequence, event_id LIMIT {most:UInt32}"""
_EVENTS = """
SELECT body, preview FROM pharos.events FINAL
WHERE tenant_id = {tenant_id:String} AND session_id = {session_id:String}
AND device_id = {device_id:String} AND user_id = {user_id:String}
AND (device_sequence, event_id) >= ({first:UInt64}, {first_id:String})
AND (device_sequence, event_id) <= ({last:UInt64}, {last_id:String})
ORDER BY device_sequence, event_id LIMIT {most:UInt32}"""
# A few fields of each event of one action, because an event can be large.
_ACTION = """
SELECT event_type, JSONExtractRaw(body, 'verdict') AS verdict, JSONExtractRaw(body, 'tool') AS tool
FROM pharos.events FINAL
WHERE tenant_id = {tenant_id:String} AND session_id = {session_id:String}
AND user_id = {user_id:String}
AND event_type IN ('prompt_submitted', 'action_decided', 'action_finished')
AND JSONExtractString(body, 'action_id') = {action_id:String}
ORDER BY occurred_at, device_sequence LIMIT 100"""
# The steps of an incident. The column with the previews is not read. An event can hold up to
# 1 MB of effects, so 200 of them would not fit into one answer.
_STEPS = """
SELECT event_id, event_type, session_id, JSONExtractString(body, 'occurred_at') AS moment,
    JSONExtractString(body, 'agent', 'product') AS agent,
    JSONExtractString(body, 'action_id') AS action, JSONExtractRaw(body, 'tool') AS tool,
    arraySlice(JSONExtractArrayRaw(body, 'effects'), 1, if(size > 30000, 2, 20)) AS effects,
    JSONExtractString(body, 'verdict', 'decision') AS decision,
    JSONExtractString(body, 'verdict', 'reason_code') AS reason_code,
    arraySlice(JSONExtract(body, 'verdict', 'policy_ids', 'Array(String)'), 1, 50) AS policy_ids,
    JSONExtractString(body, 'outcome', 'status') AS outcome
FROM pharos.events FINAL
WHERE tenant_id = {tenant_id:String} AND session_id IN {session_ids:Array(String)}
AND user_id = {user_id:String} AND event_id IN {event_ids:Array(String)}
ORDER BY occurred_at, device_id, device_sequence, event_id LIMIT 200"""
# How the actions of these steps ended. An incident can name only the event before.
_ENDS = """
SELECT session_id, JSONExtractString(body, 'action_id') AS action,
    JSONExtractString(body, 'outcome', 'status') AS outcome
FROM pharos.events FINAL
WHERE tenant_id = {tenant_id:String} AND session_id IN {session_ids:Array(String)}
AND user_id = {user_id:String} AND event_type = 'action_finished'
AND NOT JSONExtractBool(body, 'imported')
AND JSONExtractString(body, 'action_id') IN {action_ids:Array(String)}
LIMIT 1000"""
# Every number counts once, so doubles do not matter here.
_NUMBERS = """
SELECT uniqExact(device_sequence) AS found FROM pharos.events
WHERE tenant_id = {tenant_id:String} AND device_id = {device_id:String}
AND device_sequence BETWEEN {first:UInt64} AND {last:UInt64}"""

_EMPTY = "UPDATE preview = ''"
_HAS_TEXT = " AND preview.size > 0"  # the cleaner may not read the text itself

# What is recorded about one person. The sorting key does not start with the person, so these look
# at the column with the person first. An event that came twice has one ID, so it counts once.
_PERSON_NUMBERS = """
SELECT uniqExact(event_id) AS events, min(received_at) AS oldest,
    uniqExactIf(event_id, preview != '') AS previews, minIf(received_at, preview != '') AS oldest_preview
FROM pharos.events WHERE tenant_id = {tenant_id:String} AND user_id = {user_id:String}"""  # noqa: E501
_PERSON_SESSIONS = """
SELECT DISTINCT session_id FROM pharos.events
WHERE tenant_id = {tenant_id:String} AND user_id = {user_id:String}
AND session_id >= {session_id:String}
ORDER BY session_id LIMIT {most:UInt32}"""
_PERSON_KEY = "(session_id, device_id, device_sequence, event_id)"
_PERSON_SIZES = f"""
SELECT session_id, device_id, device_sequence, event_id, size FROM pharos.events FINAL
WHERE tenant_id = {{tenant_id:String}} AND session_id IN {{session_ids:Array(String)}}
AND user_id = {{user_id:String}} AND {_PERSON_KEY}
    > ({{session_id:String}}, {{device_id:String}}, {{number:UInt64}}, {{event_id:String}})
ORDER BY session_id, device_id, device_sequence, event_id LIMIT {{most:UInt32}}"""  # noqa: S608
_PERSON_EVENTS = f"""
SELECT body, preview FROM pharos.events FINAL
WHERE tenant_id = {{tenant_id:String}} AND session_id IN {{session_ids:Array(String)}}
AND user_id = {{user_id:String}}
AND {_PERSON_KEY}
    > ({{session_id:String}}, {{device_id:String}}, {{number:UInt64}}, {{event_id:String}})
AND {_PERSON_KEY}
    <= ({{last_session:String}}, {{last_device:String}}, {{last:UInt64}}, {{last_id:String}})
ORDER BY session_id, device_id, device_sequence, event_id LIMIT {{most:UInt32}}"""  # noqa: S608
_MAX_PART = 4 << 20  # letters
_PART_SESSIONS = 100


class PersonPlace(NamedTuple):
    """The last event of a part of what one person did. An event of a device has no session."""

    session_id: str = ""
    device_id: str = ""
    number: int = 0
    event_id: str = ""


class Place(NamedTuple):
    """The last event of a part."""

    device_id: str = ""
    number: int = 0
    event_id: str = ""


@dataclass
class Found:
    """The events of a session, and how many are missing between them."""

    events: list[dict[str, Any]]
    missing: int
    next: Place | None  # where the next part starts, when there is one


class HistoryError(RuntimeError):
    """ClickHouse did not do it. The text holds no data."""


class HistoryRefused(HistoryError):  # noqa: N818 - it says what happened
    """ClickHouse is there, but it does not take this."""


class History:
    """The event history as one user of ClickHouse sees it."""

    def __init__(self, url: str, user: str, password: str, patience: float = 30) -> None:
        self._client = httpx.AsyncClient(
            base_url=url,
            headers={"X-ClickHouse-User": user, "X-ClickHouse-Key": password},
            timeout=httpx.Timeout(patience, connect=5),
            trust_env=False,
        )

    async def close(self) -> None:
        """Close every connection."""
        await self._client.aclose()

    async def setup(self) -> None:
        """Make the table and its row rules. Only the owner may do this."""
        for command in _SETUP:
            await self._send({}, command.encode())

    async def add(self, batches: Iterable[Batch]) -> None:
        """Store batches of any companies. When this returns, they are on the disk. Doing it
        again changes nothing."""
        rows = [
            json.dumps(_row(batch.tenant_id, batch.received_at, event), ensure_ascii=False)
            for batch in batches
            for event in batch.events
        ]
        if rows:
            await self._send(
                {"query": "INSERT INTO pharos.events FORMAT JSONEachRow", "async_insert": "0"},
                "\n".join(rows).encode(),
            )

    async def find(self, tenant_id: str, query: str, **values: str | int) -> list[dict[str, Any]]:
        """Ask a question about one company. The query needs FINAL."""
        asked = {f"param_{name}": str(value) for name, value in values.items()}
        answer = await self._send(
            {"pharos_tenant_id": tenant_id, "param_tenant_id": tenant_id, **asked},
            f"{query} FORMAT JSONEachRow".encode(),
        )
        return [json.loads(line) for line in answer.splitlines()]

    async def session(
        self,
        tenant_id: str,
        session_id: str,
        user_id: str,
        after: Place | None = None,
        most: int = MOST_EVENTS,
    ) -> Found:
        """Return a part of one person's session, in the order of each device."""
        after = after or Place()
        who = {"session_id": session_id, "user_id": user_id}
        rows = await self.find(tenant_id, _SIZES, **who, **after._asdict(), most=most + 1)
        # What one answer can hold is limited, so a huge session comes in parts.
        chosen: dict[str, list[Place]] = {}
        size, end = 0, None
        for row in rows[:most]:
            size += row["size"]
            if size > _MAX_STORY and end:
                break
            end = Place(row["device_id"], int(row["device_sequence"]), row["event_id"])
            chosen.setdefault(end.device_id, []).append(end)
        taken = sum(map(len, chosen.values()))
        found, parts = Found([], 0, end if taken < len(rows) else None), []
        for device, places in chosen.items():
            first, last = places[0], places[-1]
            asked = {
                "device_id": device,
                "first": first.number,
                "first_id": first.event_id,
                "last": last.number,
                "last_id": last.event_id,
                "most": len(places),
            }
            parts.append(
                [_event(one) for one in await self.find(tenant_id, _EVENTS, **who, **asked)]
            )
            counted = [one.number for one in places if one.number < IMPORTED_FROM]
            if not counted:
                continue
            # A gap between two parts belongs to the second one.
            start = after.number if after.device_id == device else counted[0]
            numbers = await self.find(
                tenant_id, _NUMBERS, device_id=device, first=start, last=counted[-1]
            )
            found.missing += counted[-1] - start + 1 - int(numbers[0]["found"])
        # A session that went on at another device
        for events in sorted((one for one in parts if one), key=lambda one: one[0]["occurred_at"]):
            found.events.extend(events)
        # An imported event can have two numbers, when the vendor added something to its moment.
        found.events = list({one["event_id"]: one for one in found.events[::-1]}.values())[::-1]
        return found

    async def action(
        self, tenant_id: str, session_id: str, user_id: str, action_id: str
    ) -> list[dict[str, Any]]:
        """Return the type, the verdict and the tool of each event of one action or message."""
        who = {"session_id": session_id, "user_id": user_id, "action_id": action_id}
        return [
            {
                "event_type": row["event_type"],
                "verdict": json.loads(row["verdict"] or "null"),
                "tool": json.loads(row["tool"] or "null"),
            }
            for row in await self.find(tenant_id, _ACTION, **who)
        ]

    async def steps(
        self, tenant_id: str, user_id: str, session_ids: list[str], event_ids: list[str]
    ) -> list[dict[str, Any]]:
        """Return these events of one person, oldest first and without their previews. An event
        that belongs to no session, only to a device, has the session ID ''."""
        if not event_ids:  # what a vendor says about its hook is no event
            return []
        who = {"user_id": user_id, "session_ids": _array(session_ids or [""])}
        rows = await self.find(tenant_id, _STEPS, **who, event_ids=_array(event_ids))
        actions = sorted({row["action"] for row in rows if row["event_type"] == "action_decided"})
        ends = {}
        if actions:
            found = await self.find(tenant_id, _ENDS, **who, action_ids=_array(actions))
            ends = {(row["session_id"], row["action"]): row["outcome"] for row in found}
        return [
            {
                "event_id": row["event_id"],
                "event_type": row["event_type"],
                "session_id": row["session_id"] or None,
                "at": row["moment"],
                "agent": row["agent"] or None,
                "action_id": row["action"] or None,
                "tool": json.loads(row["tool"] or "null"),
                "effects": [json.loads(one) for one in row["effects"]],
                "decision": row["decision"] or None,
                "reason_code": row["reason_code"] or None,
                "policy_ids": row["policy_ids"],
                "outcome": row["outcome"] or None,
                "end": ends.get((row["session_id"], row["action"])),
            }
            for row in rows
        ]

    # What deletes. Only the user of the cleaner may do this. The clock of the server counts,
    # so everything here looks at received_at.

    async def clear_previews(self, tenant_id: str, before: datetime) -> int:
        """Empty the texts of events that came before a time. Return how many there were."""
        return await self._change(tenant_id, _EMPTY, f"received_at < {_moment(before)}{_HAS_TEXT}")

    async def delete_events(self, tenant_id: str, before: datetime) -> int:
        """Delete the events that came before a time. Return how many there were."""
        return await self._change(tenant_id, "DELETE", f"received_at < {_moment(before)}")

    async def delete_person(
        self, tenant_id: str, user_id: str, until: datetime, keep: list[str]
    ) -> int:
        """Delete the events of one person that came until a time. The events in keep stay,
        without their texts."""
        who = f"user_id IN {_ids([user_id])} AND received_at <= {_moment(until)}"
        keep, deleted, after = sorted(set(keep)), 0, ""
        parts = [keep[at : at + _MOST_KEPT] for at in range(0, len(keep), _MOST_KEPT)] or [[]]
        # A long list would not fit into one question. So each part has a range of IDs.
        for number, part in enumerate(parts, 1):
            where = who + after
            if part:
                where += f" AND event_id NOT IN {_ids(part)}"
                if number < len(parts):
                    where += f" AND event_id <= {_ids(part[-1:])}"
                after = f" AND event_id > {_ids(part[-1:])}"
            deleted += await self._change(tenant_id, "DELETE", where)
        await self._change(tenant_id, _EMPTY, who + _HAS_TEXT)
        return deleted

    async def sessions_after(
        self, tenant_id: str, user_id: str, after: datetime
    ) -> dict[str, datetime]:
        """Return the sessions of a person with events that came after a time, and when the
        first of these events happened."""
        rows = await self.find(
            tenant_id,
            f"""SELECT session_id, min(occurred_at) AS first FROM pharos.events
                WHERE tenant_id = {{tenant_id:String}} AND user_id = {{user_id:String}}
                AND received_at > {_moment(after)} AND session_id != '' GROUP BY session_id""",  # noqa: S608
            user_id=user_id,
        )
        return {
            row["session_id"]: datetime.fromisoformat(row["first"]).replace(tzinfo=UTC)
            for row in rows
        }

    async def _change(self, tenant_id: str, change: str, where: str) -> int:
        """Rewrite the parts with these rows. When this returns, no active part has them."""
        where = f"tenant_id = {_ids([tenant_id])} AND {where}"
        # Every mutation reads all parts, so there is none without a reason. Doubles count too.
        rows = await self.find(
            tenant_id,
            f"SELECT count() AS found FROM pharos.events WHERE {where}",  # noqa: S608
        )
        found = int(rows[0]["found"])
        if found:
            await self._send(
                {"pharos_tenant_id": tenant_id, "mutations_sync": "2"},
                f"ALTER TABLE pharos.events {change} WHERE {where}".encode(),
            )
        return found

    async def person_numbers(self, tenant_id: str, user_id: str) -> dict[str, Any]:
        """Count the events of one person, and those whose text is not deleted yet. Each has
        the time when the server got the oldest one, or None."""
        (row,) = await self.find(tenant_id, _PERSON_NUMBERS, user_id=user_id)
        return {
            name: {
                "count": int(row[name]),
                "oldest_at": f"{row[oldest].replace(' ', 'T')}Z" if int(row[name]) else None,
            }
            for name, oldest in (("events", "oldest"), ("previews", "oldest_preview"))
        }

    async def person_events(
        self, tenant_id: str, user_id: str, after: PersonPlace | None = None, most: int = 500
    ) -> tuple[list[dict[str, Any]], PersonPlace | None]:
        """Return a part of the events of one person, session by session, and where the next
        part starts. A part can be empty. After the last one there is no next."""
        after = after or PersonPlace()
        found = await self.find(
            tenant_id,
            _PERSON_SESSIONS,
            user_id=user_id,
            session_id=after.session_id,
            most=_PART_SESSIONS,
        )
        sessions = [row["session_id"] for row in found]
        if not sessions:
            return [], None
        who = {"user_id": user_id, "session_ids": _array(sessions), **after._asdict()}
        rows = await self.find(tenant_id, _PERSON_SIZES, **who, most=most + 1)
        size, taken = 0, 0
        for row in rows[:most]:
            size += row["size"]
            if size > _MAX_PART and taken:
                break
            taken += 1
        if taken < len(rows):
            following = _person_place(rows[taken - 1])
        elif len(sessions) == _PART_SESSIONS:
            # Every ID comes before this sign, so this is the end of the last session.
            following = PersonPlace(sessions[-1], "~")
        else:
            following = None
        if not rows:
            return [], following
        last = _person_place(rows[taken - 1])
        events = await self.find(
            tenant_id,
            _PERSON_EVENTS,
            **who,
            last_session=last.session_id,
            last_device=last.device_id,
            last=last.number,
            last_id=last.event_id,
            most=taken + most,  # more can have come since then. The place says where it ends
        )
        return [_event(row) for row in events], following

    async def check(self) -> None:
        """Fail when ClickHouse does not answer."""
        await self._send({}, b"SELECT 1")

    async def _send(self, settings: dict[str, str], body: bytes) -> bytes:
        # With this, an error in the middle of an answer is an error, and not a short answer.
        settings = {**settings, "wait_end_of_query": "1"}
        try:
            answer = await self._client.post("/", params=settings, content=body)
        except httpx.HTTPError as problem:
            raise HistoryError(f"ClickHouse does not answer: {type(problem).__name__}") from None
        if answer.status_code != httpx.codes.OK or len(answer.content) > _MAX_ANSWER:
            code = answer.headers.get("X-ClickHouse-Exception-Code", "")
            raise HistoryRefused(f"ClickHouse: status {answer.status_code}, code {code}")
        return answer.content


def _person_place(row: dict[str, Any]) -> PersonPlace:
    number = int(row["device_sequence"])
    return PersonPlace(row["session_id"], row["device_id"], number, row["event_id"])


def _array(ids: list[str]) -> str:
    """Write a list of IDs as ClickHouse reads it."""
    if not all(one.replace("_", "").isalnum() for one in ids if one):
        raise HistoryError("this is not an ID")
    return "[" + ",".join(f"'{one}'" for one in ids) + "]"


def _ids(ids: list[str]) -> str:
    """Write IDs into a question. A mutation cannot be sure of parameters."""
    return f"({_array(ids)[1:-1]})"


def _moment(time: datetime) -> str:
    text = time.astimezone(UTC).strftime("%Y-%m-%d %H:%M:%S.%f")[:-3]
    return f"toDateTime64('{text}', 3, 'UTC')"


def _row(tenant_id: str, received_at: str, event: dict[str, Any]) -> dict[str, Any]:
    content = dict(event["content"] or {})
    preview = content.pop("preview", None)
    body = {**event, "content": {**content, "preview": None} if content else None}
    text = json.dumps(body, ensure_ascii=False)
    return {
        "tenant_id": tenant_id,
        "session_id": event["session"]["id"] if event["session"] else "",
        "device_id": event["actor"]["device_id"],
        "device_sequence": event["device_sequence"],
        "event_id": event["event_id"],
        "event_type": event["event_type"],
        "user_id": event["actor"]["user_id"],
        "occurred_at": event["occurred_at"].replace("T", " ").rstrip("Z"),
        "received_at": received_at.replace("T", " ").rstrip("Z"),
        "body": text,
        "size": len(text) + len(preview or ""),
        "preview": preview or "",
        "first_wins": _FIRST_WINS - _milliseconds(received_at),
    }


def _event(row: dict[str, Any]) -> dict[str, Any]:
    event = json.loads(row["body"])
    if event["content"] is not None:
        event["content"]["preview"] = row["preview"] or None  # it is gone after 30 days
    return event


def _milliseconds(time: str) -> int:
    moment = datetime.strptime(time, "%Y-%m-%dT%H:%M:%S.%fZ").replace(tzinfo=UTC)
    return round(moment.timestamp() * 1000)
