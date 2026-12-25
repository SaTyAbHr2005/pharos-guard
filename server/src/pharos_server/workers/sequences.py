"""Find attacks that are spread over several harmless-looking steps.

The rules are the JSON files in the folder rules/. The store worker calls check()
for every batch that it has stored. This never blocks anything: it opens an
incident, one for each attack. Doing the same batch again changes nothing.

To try the rules on recorded events, one JSON message in each line:
    python -m pharos_server.workers.sequences <file>
"""

import json
import sys
from bisect import bisect_left
from collections import defaultdict
from collections.abc import Iterable, Mapping
from dataclasses import dataclass, field, replace
from datetime import datetime, timedelta
from fnmatch import fnmatchcase
from importlib import resources
from pathlib import Path
from typing import Annotated, Any, Literal, NamedTuple

import asyncpg
from pydantic import BaseModel, ConfigDict, Field, model_validator

from ..contracts import EffectType, Label
from ..database import Database
from ..ids import new_id
from ..queue import Batch

_MOST_FACTS = 5000  # of one person and one rule that are read together
_MOST_EVENTS = 200  # in one incident
_MOST_SESSIONS = 50
_KEEP = timedelta(days=2)  # longer than any rule looks back
_SEVERITIES = ("low", "medium", "high", "critical")

_Text = Annotated[str, Field(min_length=1, max_length=300)]


class Step(BaseModel):
    """One step. An event fits when it has one value of each list that is not empty."""

    model_config = ConfigDict(extra="forbid", frozen=True)

    says: _Text
    # One of these effects, or one of these events.
    effects: tuple[EffectType, ...] = ()
    events: tuple[Literal["prompt_submitted", "session_started", "session_ended"], ...] = ()
    targets: tuple[_Text, ...] = ()  # patterns such as *.zip, for the target of the effect
    kinds: tuple[Literal["path", "domain", "email", "command", "tool", "record"], ...] = ()
    labels: tuple[Label, ...] = ()  # the session has it, or the action reads it
    brings: tuple[Label, ...] = ()  # this action itself reads it
    result: Literal["ran", "stopped", "any"] = "ran"
    session: Literal["same", "other", "any"] = "same"  # compared with the step before
    count: Annotated[int, Field(ge=1, le=100)] = 1  # different actions in one session

    @model_validator(mode="after")
    def _is_about_something(self) -> "Step":
        if not self.effects and not self.events:
            raise ValueError("a step needs effects or events")
        if (self.targets or self.kinds) and not self.effects:
            raise ValueError("targets and kinds need effects")
        return self


class Rule(BaseModel):
    """A sequence. Raise the version with every change that can change what it finds."""

    model_config = ConfigDict(extra="forbid", frozen=True)

    format: Literal[1]
    id: Annotated[str, Field(pattern=r"^[a-z0-9_]+(\.[a-z0-9_]+)+$", max_length=100)]
    version: Annotated[int, Field(ge=1)]
    title: _Text
    why: _Text
    severity: Literal["low", "medium", "high", "critical"]
    within_minutes: Annotated[int, Field(ge=1, le=1440)]
    steps: Annotated[tuple[Step, ...], Field(min_length=1, max_length=6)]

    @property
    def name(self) -> str:
        """Return the name that incidents keep."""
        return f"{self.id}@{self.version}"

    @property
    def within(self) -> timedelta:
        """Return the longest time from the first step to the last one."""
        return timedelta(minutes=self.within_minutes)


def read_rules() -> tuple[Rule, ...]:
    """Return every rule. A broken one stops the worker, because nobody would miss it."""
    folder = resources.files(__package__) / "rules"
    found = []
    for one in sorted(folder.iterdir(), key=lambda one: one.name):
        rule = Rule.model_validate_json(one.read_text(encoding="utf-8"))
        if one.name != f"{rule.id}.json":
            raise ValueError(f"{one.name} holds the rule {rule.id}")
        found.append(rule)
    return tuple(found)


class Fact(NamedTuple):
    """An event that fits one step. The first three put facts in order."""

    at: datetime
    device_sequence: int
    event_id: str
    step: int
    action_id: str
    session_id: str


@dataclass
class Incident:
    """What was found, without any content."""

    incident_id: str
    user_id: str
    rules: list[str]
    severity: str
    session_ids: list[str]
    event_ids: list[str]
    first_at: datetime
    last_at: datetime
    changed: bool = field(default=False, compare=False)


def facts_in(rule: Rule, event: dict[str, Any], received_at: str) -> list[Fact]:
    """Return the steps of a rule that this event fits."""
    session = event["session"]
    if session is None:
        return []
    # A clock that is ahead must not put a step behind the ones that follow.
    at = min(datetime.fromisoformat(event["occurred_at"]), datetime.fromisoformat(received_at))
    return [
        Fact(
            at,
            event["device_sequence"],
            event["event_id"],
            number,
            event["action_id"] or event["event_id"],
            session["id"],
        )
        for number, step in enumerate(rule.steps)
        if _fits(step, event)
    ]


def _fits(step: Step, event: dict[str, Any]) -> bool:
    brings = set(event["labels_added"])
    for effect in event["effects"]:
        if effect["type"] in ("read", "fetch_external"):
            brings.update(effect["target"]["labels"])
    if step.brings and brings.isdisjoint(step.brings):
        return False
    if step.labels and brings.union(event["labels"]).isdisjoint(step.labels):
        return False
    if step.result != "any" and step.result != _result(event):
        return False
    return event["event_type"] in step.events or any(
        effect["type"] in step.effects
        and (not step.kinds or effect["target"]["kind"] in step.kinds)
        and (
            not step.targets
            or any(fnmatchcase(effect["target"]["value"].lower(), one) for one in step.targets)
        )
        for effect in event["effects"]
    )


def _result(event: dict[str, Any]) -> str:
    if event["event_type"] == "action_finished" or event["verdict"] is None:
        return "ran"
    if event["verdict"]["decision"] != "deny":
        return "ran"
    if event["event_type"] == "action_decided" and event["outcome"] is None:
        return "asked"  # when the person agrees, action_finished follows
    return "stopped"


def chains(
    rule: Rule, facts: Iterable[Fact], roots: Mapping[str, str], ends: Iterable[Fact] | None = None
) -> list[list[Fact]]:
    """Return the facts of every complete sequence, oldest first.

    roots names the first session above each one, because a sub-agent and its parent
    are one task. With ends, only sequences that end with one of these facts count.
    """
    by_task: list[dict[str, list[Fact]]] = [defaultdict(list) for _ in rule.steps]

    def task(fact: Fact) -> str:
        return roots.get(fact.session_id, fact.session_id)

    facts = sorted(set(facts))
    for fact in facts:
        by_task[fact.step][task(fact)].append(fact)

    def before(step: int, need: int, relation: str, taken: list[Fact]) -> list[Fact]:
        """Return the newest facts of a step that come before the last one taken."""
        last, mine, oldest = taken[-1], task(taken[-1]), taken[0].at - rule.within
        used, best = {one.action_id for one in taken}, []
        for name, rows in by_task[step].items():
            if relation == "same" and name != mine or relation == "other" and name == mine:
                continue
            found: dict[str, Fact] = {}  # an action can have two events
            for at in range(bisect_left(rows, last) - 1, -1, -1):
                one = rows[at]
                if one.at < oldest or len(found) == need:
                    break
                if one.action_id not in used:
                    found.setdefault(one.action_id, one)
            if len(found) == need and (not best or best[0] < next(iter(found.values()))):
                best = list(found.values())
        return best

    complete = []
    end = len(rule.steps) - 1
    wanted = facts if ends is None else ends
    for last in sorted({one for one in wanted if one.step == end}):
        taken = [last]
        for step in range(end, -1, -1):
            need = rule.steps[step].count - (1 if step == end else 0)
            relation = "same" if step == end else rule.steps[step + 1].session
            found = before(step, need, relation, taken) if need else []
            if len(found) < need:
                break
            taken += found
        else:
            complete.append(taken[::-1])
    return complete


def add(known: list[Incident], rule: Rule, user_id: str, chain: list[Fact]) -> None:
    """Add a sequence to the incident that it belongs to, or make one.

    It belongs to one that shares a session with it at about the same time, also when
    another rule found that one. So one attack is one incident.
    """
    sessions = {one.session_id for one in chain}
    first, last = chain[0].at, chain[-1].at
    for incident in known:
        if (
            sessions.intersection(incident.session_ids)
            and first <= incident.last_at + rule.within
            and last >= incident.first_at - rule.within
        ):
            break
    else:
        incident = Incident(new_id("inc"), user_id, [], rule.severity, [], [], first, last, True)
        known.append(incident)
    before = replace(incident)
    incident.rules = sorted({*incident.rules, rule.name})
    incident.session_ids = _more(incident.session_ids, chain, "session_id", _MOST_SESSIONS)
    incident.event_ids = _more(incident.event_ids, chain, "event_id", _MOST_EVENTS)
    incident.severity = max(incident.severity, rule.severity, key=_SEVERITIES.index)
    incident.first_at = min(incident.first_at, first)
    incident.last_at = max(incident.last_at, last)
    incident.changed = incident.changed or incident != before


def _more(known: list[str], chain: list[Fact], name: str, most: int) -> list[str]:
    return list(dict.fromkeys([*known, *(getattr(one, name) for one in chain)]))[:most]


async def check(database: Database, rules: tuple[Rule, ...], batches: list[Batch]) -> None:
    """Look for sequences that these stored batches complete, and keep the incidents."""
    found: dict[str, dict[str, dict[str, list[Fact]]]] = {}
    by_name = {rule.name: rule for rule in rules}
    for batch in batches:
        for event in batch.events:
            for rule in rules:
                facts = facts_in(rule, event, batch.received_at)
                if facts:
                    people = found.setdefault(batch.tenant_id, {})
                    names = people.setdefault(event["actor"]["user_id"], {})
                    names.setdefault(rule.name, []).extend(facts)
    for tenant_id in sorted(found):
        for user_id, new in sorted(found[tenant_id].items()):
            async with database.company(tenant_id) as connection:
                await _check_person(connection, tenant_id, user_id, by_name, new)


_ADD_FACT = """
INSERT INTO sequence_events (tenant_id, user_id, rule, step, event_id, action_id, session_id, at,
    device_sequence)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) ON CONFLICT DO NOTHING"""
_FACTS = """
SELECT at, device_sequence, event_id, step, action_id, session_id FROM sequence_events
WHERE tenant_id = $1 AND user_id = $2 AND rule = $3 AND at BETWEEN $4 AND $5
ORDER BY at"""
_PARENTS = """
SELECT session_id, parent_session_id FROM sessions
WHERE tenant_id = $1 AND user_id = $2 AND session_id = ANY($3) AND parent_session_id IS NOT NULL"""
_INCIDENTS = """
SELECT incident_id, user_id, rules, severity, session_ids, event_ids, first_at, last_at
FROM incidents WHERE tenant_id = $1 AND user_id = $2 AND last_at >= $3 AND first_at <= $4
ORDER BY first_at, incident_id"""
_SAVE = """
INSERT INTO incidents (tenant_id, incident_id, user_id, rules, severity, session_ids, event_ids,
    first_at, last_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (tenant_id, incident_id) DO UPDATE SET
    rules = excluded.rules, severity = excluded.severity, session_ids = excluded.session_ids,
    event_ids = excluded.event_ids, first_at = excluded.first_at, last_at = excluded.last_at,
    updated_at = now()"""


async def _check_person(
    connection: asyncpg.Connection,
    tenant_id: str,
    user_id: str,
    rules: dict[str, Rule],
    new: dict[str, list[Fact]],
) -> None:
    # Two workers that find the same attack at the same moment would open two incidents.
    await connection.execute(
        "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", f"{tenant_id}/{user_id}"
    )
    await connection.execute(
        "DELETE FROM sequence_events WHERE tenant_id = $1 AND stored_at < now() - $2::interval",
        tenant_id,
        _KEEP,
    )
    for name in sorted(new):
        rule, facts = rules[name], new[name]
        await connection.executemany(
            _ADD_FACT,
            [
                (tenant_id, user_id, name, f.step, f.event_id, f.action_id, f.session_id, f.at,
                 f.device_sequence)
                for f in facts
            ],
        )  # fmt: skip
        for first, last in spans([one.at for one in facts], rule.within):
            await _check_span(connection, tenant_id, user_id, rule, first, last)


def spans(times: list[datetime], within: timedelta) -> list[tuple[datetime, datetime]]:
    """Return the times in which a new fact can be part of a sequence.

    A computer that was offline sends old and new events together. What happened far
    away from both does not matter.
    """
    found: list[tuple[datetime, datetime]] = []
    for at in sorted(times):
        if found and at - within <= found[-1][1]:
            found[-1] = (found[-1][0], at + within)
        else:
            found.append((at - within, at + within))
    return found


async def _check_span(
    connection: asyncpg.Connection,
    tenant_id: str,
    user_id: str,
    rule: Rule,
    first: datetime,
    last: datetime,
) -> None:
    """Read the facts from the oldest one on, a part at a time, so that none is left out."""
    known: list[Incident] | None = None
    before: list[Fact] = []
    cursor = await connection.cursor(_FACTS, tenant_id, user_id, rule.name, first, last)
    while rows := await cursor.fetch(_MOST_FACTS):
        part = [Fact(*row) for row in rows]
        # Facts of the same moment can be in two parts, so this looks at them again.
        ends = [one for one in before if one.at == part[0].at] + part
        near = before + part
        roots = await _roots(connection, tenant_id, user_id, {one.session_id for one in near})
        if complete := chains(rule, near, roots, ends):
            if known is None:
                asked = (tenant_id, user_id, first - rule.within, last + rule.within)
                known = [Incident(*row) for row in await connection.fetch(_INCIDENTS, *asked)]
            for chain in complete:
                add(known, rule, user_id, chain)
        oldest = part[-1].at - rule.within
        before = [one for one in near if one.at >= oldest][-_MOST_FACTS:]
    await connection.executemany(
        _SAVE,
        [
            (tenant_id, i.incident_id, i.user_id, i.rules, i.severity, i.session_ids,
             i.event_ids, i.first_at, i.last_at)
            for i in known or () if i.changed
        ],
    )  # fmt: skip


async def _roots(
    connection: asyncpg.Connection, tenant_id: str, user_id: str, sessions: set[str]
) -> dict[str, str]:
    parents: dict[str, str] = {}
    wanted = sessions
    for _ in range(10):  # deeper than sub-agents go
        rows = await connection.fetch(_PARENTS, tenant_id, user_id, sorted(wanted))
        parents.update({row["session_id"]: row["parent_session_id"] for row in rows})
        wanted = {one for one in parents.values() if one not in parents and one not in wanted}
        if not wanted:
            break
    return find_roots(parents)


def find_roots(parents: Mapping[str, str]) -> dict[str, str]:
    """Return the first session above each one. Sessions in a circle end somewhere in it."""
    roots = {}
    for session in parents:
        seen, one = {session}, session
        while one in parents and parents[one] not in seen:
            one = parents[one]
            seen.add(one)
        roots[session] = one
    return roots


def check_events(rules: tuple[Rule, ...], events: list[dict[str, Any]]) -> list[Incident]:
    """Do the same without a database, for events of one company."""
    people: dict[str, dict[str, list[Fact]]] = defaultdict(lambda: defaultdict(list))
    parents = {}
    for event in events:
        session = event["session"]
        if session is not None and session["parent_session_id"]:
            parents[session["id"]] = session["parent_session_id"]
        for rule in rules:
            facts = facts_in(rule, event, event["received_at"] or event["occurred_at"])
            people[event["actor"]["user_id"]][rule.name] += facts
    found, roots = [], find_roots(parents)
    for user_id, names in people.items():
        known: list[Incident] = []
        for rule in rules:
            for chain in chains(rule, names[rule.name], roots):
                add(known, rule, user_id, chain)
        found += known
    return found


def main(words: list[str]) -> int:
    """Print the incidents in a file of events."""
    if len(words) != 1:
        print("name one file with events", file=sys.stderr)
        return 2
    with Path(words[0]).open(encoding="utf-8") as file:
        events = [json.loads(line) for line in file if line.strip()]
    found = check_events(read_rules(), events)
    for one in found:
        times = f"{one.first_at:%Y-%m-%d %H:%M} to {one.last_at:%H:%M}"
        print(f"{one.severity}: {', '.join(one.rules)}, {times}")
        print(f"  sessions {' '.join(one.session_ids)}, {len(one.event_ids)} events")
    print(f"{len(events)} events, {len(found)} incidents")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
