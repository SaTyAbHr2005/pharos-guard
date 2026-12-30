"""Find attacks that are spread over several harmless-looking steps, and single events
that need somebody.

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
from copy import copy
from datetime import datetime, timedelta
from fnmatch import fnmatchcase
from importlib import resources
from pathlib import Path
from typing import Annotated, Any, Literal, NamedTuple

import asyncpg
from pydantic import BaseModel, ConfigDict, Field, model_validator

from ..contracts import EffectType, Label, ReasonCode
from ..database import Database
from ..ids import new_id
from ..incidents import KEPT, MOST_EVENTS, MOST_SESSIONS, SEVERITIES, Incident, save
from ..queue import Batch

_MOST_FACTS = 5000  # of one person and one rule that are read together
_KEEP = timedelta(days=2)  # longer than any rule looks back
# From the best level to the worst one
_LEVELS = ("protected", "partly_protected", "monitor_only")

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
    reason_codes: tuple[ReasonCode, ...] = ()  # of the verdict
    enforcement: tuple[Literal["enforced", "downgraded", "not_enforceable"], ...] = ()
    # What a device says about itself. It belongs to no session and to no action.
    # vendor_unchecked is what a vendor says. Only workers/vendor_history.py looks for it.
    # vendor_late is what pharos-decision counted, see workers/vendor_late.py.
    device: tuple[
        Literal[
            "bundle_rejected", "events_lost", "connector_removed", "vendor_unchecked", "vendor_late"
        ],
        ...,
    ] = ()
    result: Literal["ran", "stopped", "any"] = "ran"
    session: Literal["same", "other", "any"] = "same"  # compared with the step before
    count: Annotated[int, Field(ge=1, le=100)] = 1  # different actions in one session

    @model_validator(mode="after")
    def _is_about_something(self) -> "Step":
        if self.device:
            if set(self.model_dump(exclude_defaults=True)) != {"says", "device"}:
                raise ValueError("a step about a device has nothing else")
            return self
        if not (self.effects or self.events or self.reason_codes or self.enforcement):
            raise ValueError("a step needs effects, events, reason_codes or enforcement")
        if (self.targets or self.kinds) and not self.effects:
            raise ValueError("targets and kinds need effects")
        return self


class Rule(BaseModel):
    """A sequence. Raise the version with every change that can change what it finds."""

    model_config = ConfigDict(extra="forbid", frozen=True)

    # 2 has steps with reason_codes, enforcement or device.
    format: Literal[1, 2]
    id: Annotated[str, Field(pattern=r"^[a-z0-9_]+(\.[a-z0-9_]+)+$", max_length=100)]
    version: Annotated[int, Field(ge=1)]
    title: _Text
    why: _Text
    severity: Literal["low", "medium", "high", "critical"]
    within_minutes: Annotated[int, Field(ge=1, le=1440)]
    steps: Annotated[tuple[Step, ...], Field(min_length=1, max_length=6)]

    @model_validator(mode="after")
    def _has_the_right_format(self) -> "Rule":
        new = [one for one in self.steps if one.reason_codes or one.enforcement or one.device]
        if bool(new) != (self.format == 2):
            raise ValueError("only format 2 has these steps")
        if len(self.steps) > 1 and any(one.device for one in self.steps):
            raise ValueError("what a device says about itself is no part of a sequence")
        return self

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
    device_id: str = ""


def facts_in(rule: Rule, event: dict[str, Any], received_at: str) -> list[Fact]:
    """Return the steps of a rule that this event fits."""
    session = event["session"]
    if session is None or event.get("imported"):  # nobody could stop it, so it opens nothing
        return []
    return [
        Fact(
            _time(event, received_at),
            event["device_sequence"],
            event["event_id"],
            number,
            event["action_id"] or event["event_id"],
            session["id"],
            event["actor"]["device_id"],
        )
        for number, step in enumerate(rule.steps)
        if _fits(step, event)
    ]


def _time(event: dict[str, Any], received_at: str) -> datetime:
    # A clock that is ahead must not put a step behind the ones that follow.
    return min(datetime.fromisoformat(event["occurred_at"]), datetime.fromisoformat(received_at))


def _fits(step: Step, event: dict[str, Any]) -> bool:
    if step.device:
        return False
    if step.reason_codes and (event["verdict"] or {}).get("reason_code") not in step.reason_codes:
        return False
    if step.enforcement and event["enforcement"] not in step.enforcement:
        return False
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
    if not step.effects and not step.events:
        return True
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
        # In a cloud, one denied call also stops the ones that came with it.
        return "stopped" if (event["outcome"] or {}).get("status") == "not_run" else "ran"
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


def add(
    known: list[Incident], rule: Rule, user_id: str, chain: list[Fact], roots: Mapping[str, str]
) -> None:
    """Add a sequence to the incident that it belongs to, or make one.

    It belongs to one that shares a session with it at about the same time, also when
    another rule found that one. So one attack is one incident. A sub-agent and its parent
    are the same here as well. A closed one that is full cannot say that something new
    happened, so then there is a new one.
    """
    sessions = {roots.get(one.session_id, one.session_id) for one in chain}
    first, last = chain[0].at, chain[-1].at
    for incident in known:
        if (
            sessions.intersection(roots.get(one, one) for one in incident.session_ids)
            and first <= incident.last_at + rule.within
            and last >= incident.first_at - rule.within
            and (incident.status != "closed" or _has_room(incident, chain))
        ):
            break
    else:
        incident = Incident(new_id("inc"), user_id, [], rule.severity, [], [], first, last)
        known.append(incident)
    _grow(incident, rule, chain)


def _has_room(incident: Incident, facts: list[Fact]) -> bool:
    sessions = {*incident.session_ids, *(one.session_id for one in facts if one.session_id)}
    events = {*incident.event_ids, *(one.event_id for one in facts)}
    return len(sessions) <= MOST_SESSIONS and len(events) <= MOST_EVENTS


def _grow(incident: Incident, rule: Rule, facts: list[Fact]) -> None:
    incident.rules = sorted({*incident.rules, rule.name})
    sessions = _more(incident.session_ids, (one.session_id for one in facts), MOST_SESSIONS)
    # The steps of an incident are looked up by its sessions. So each event needs its own there.
    facts = [one for one in facts if one.session_id in sessions or not one.session_id]
    incident.session_ids = sessions
    incident.event_ids = _more(incident.event_ids, (one.event_id for one in facts), MOST_EVENTS)
    incident.sources |= {one.event_id: one.device_id for one in facts}
    incident.severity = max(incident.severity, rule.severity, key=SEVERITIES.index)
    if facts:
        incident.first_at = min(incident.first_at, *(one.at for one in facts))
        incident.last_at = max(incident.last_at, *(one.at for one in facts))


def _more(known: list[str], new: Iterable[str], most: int) -> list[str]:
    return list(dict.fromkeys([*known, *filter(None, new)]))[:most]


def _loaded(row: Iterable[Any]) -> Incident:
    incident = Incident(*row)
    incident.before = copy(incident)  # adding makes new lists, so this one stays as it is
    return incident


# What a device says about itself

Levels = dict[tuple[str, str], tuple[str | None, datetime]]  # of a device and a connector


def device_facts(
    rules: Iterable[Rule], events: Iterable[dict[str, Any]], levels: Levels
) -> dict[str, list[tuple[Rule, Fact]]]:
    """Return the problems that devices report, by the ID of the device.

    levels holds the last known level of each connector, and when it began. It is brought
    up to date here.
    """
    by_kind = {kind: rule for rule in rules for kind in rule.steps[0].device}
    found: dict[str, list[tuple[Rule, Fact]]] = {}
    for event in events:
        device_id, name = event["actor"]["device_id"], None
        if event["event_type"] == "edge_health":
            if event["details"]["kind"] == "bundle_rejected":
                name = "bundle_rejected"
            elif event["details"]["events_dropped"]:
                name = "events_lost"
        elif event["event_type"] == "connector_changed" and _fell(event, levels):
            name = "connector_removed"
        if name in by_kind:
            at = _time(event, event["received_at"] or event["occurred_at"])
            number, event_id = event["device_sequence"], event["event_id"]
            fact = Fact(at, number, event_id, 0, event_id, "", device_id)
            found.setdefault(device_id, []).append((by_kind[name], fact))
    return found


def _fell(event: dict[str, Any], levels: Levels) -> bool:
    """Say whether a connector is gone or protects less than before.

    The event does not say what was before. An event that is not newer than what is known
    comes a second time or too late, so nothing can be compared with it.
    """
    what, at = event["details"], datetime.fromisoformat(event["occurred_at"])
    level = None if what["change"] == "removed" else what["protection_level"]
    changed = what["change"] == "level_changed"
    name = (event["actor"]["device_id"], what["connector"])
    before, since = levels.get(name, (None, None))
    late = since is not None and at <= since
    if not late:
        levels[name] = (level, at)
    if level is None or (changed and level == _LEVELS[-1]):
        return True  # nothing is worse, so the level before does not matter
    if late:
        return False
    if before is None:
        # A change that nobody knows the start of. The stricter answer is that it fell.
        return changed and level != _LEVELS[0]
    return _LEVELS.index(level) > _LEVELS.index(before)


def add_to_device(known: list[Incident], rule: Rule, fact: Fact) -> None:
    """Add a problem to the open incident of the same rule and device, or make one."""
    same = [one for one in known if rule.id in (name.partition("@")[0] for name in one.rules)]
    for one in same:
        if fact.event_id in one.event_ids:
            return  # it came a second time
    for one in same:
        if one.status != "closed":
            break
    else:
        one = Incident(new_id("inc"), None, [], rule.severity, [], [], fact.at, fact.at)
        one.device_id = fact.device_id
        known.append(one)
    _grow(one, rule, [fact])


_LEVELS_NOW = """
SELECT device_id, connector, protection_level, changed_at FROM connectors
WHERE tenant_id = $1 AND device_id = ANY ($2)"""
_COLUMNS = """incident_id, user_id, rules, severity, session_ids, event_ids, first_at, last_at,
    status, device_id"""
_OF_DEVICE = f"""
SELECT {_COLUMNS} FROM incidents AS incident
WHERE tenant_id = $1 AND device_id = $2 AND {KEPT}
AND (status <> 'closed' OR event_ids && $3)
ORDER BY created_at, incident_id FOR UPDATE"""  # noqa: S608


async def check_devices(
    connection: asyncpg.Connection,
    tenant_id: str,
    rules: tuple[Rule, ...],
    events: list[dict[str, Any]],
) -> None:
    """Look for problems that devices report. Call it in the transaction that stores the new
    levels, and before that. Otherwise nobody could see any more that a level fell."""
    events = [
        one
        for one in events
        if one["event_type"] == "connector_changed"
        or (one["event_type"] == "edge_health" and one["details"]["kind"] != "heartbeat")
    ]
    if not events:
        return
    devices = sorted({one["actor"]["device_id"] for one in events})
    for device_id in devices:  # always in the same order, so that two workers never block
        await connection.execute(
            "SELECT pg_advisory_xact_lock(hashtextextended($1, 21))", f"{tenant_id}/{device_id}"
        )
    levels = {
        (row["device_id"], row["connector"]): (row["protection_level"], row["changed_at"])
        for row in await connection.fetch(_LEVELS_NOW, tenant_id, devices)
    }
    for device_id, facts in sorted(device_facts(rules, events, levels).items()):
        names = [fact.event_id for _, fact in facts]
        rows = await connection.fetch(_OF_DEVICE, tenant_id, device_id, names)
        known = [_loaded(row) for row in rows]
        for rule, fact in facts:
            add_to_device(known, rule, fact)
        await save(connection, tenant_id, known)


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
    device_sequence, device_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) ON CONFLICT DO NOTHING"""
_FACTS = """
SELECT at, device_sequence, event_id, step, action_id, session_id, COALESCE(device_id, '')
FROM sequence_events
WHERE tenant_id = $1 AND user_id = $2 AND rule = $3 AND at BETWEEN $4 AND $5
ORDER BY at"""
_PARENTS = """
SELECT session_id, parent_session_id FROM sessions
WHERE tenant_id = $1 AND user_id = $2 AND session_id = ANY($3) AND parent_session_id IS NOT NULL"""
# Somebody can close one at this moment, so this waits for them.
_INCIDENTS = f"""
SELECT {_COLUMNS} FROM incidents AS incident
WHERE tenant_id = $1 AND user_id = $2 AND last_at >= $3 AND first_at <= $4 AND {KEPT}
ORDER BY first_at, incident_id FOR UPDATE"""  # noqa: S608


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
    known: dict[str, Incident] = {}
    for name in sorted(new):
        rule, facts = rules[name], new[name]
        await connection.executemany(
            _ADD_FACT,
            [
                (tenant_id, user_id, name, f.step, f.event_id, f.action_id, f.session_id, f.at,
                 f.device_sequence, f.device_id)
                for f in facts
            ],
        )  # fmt: skip
        for first, last in spans([one.at for one in facts], rule.within):
            await _check_span(connection, tenant_id, user_id, rule, first, last, known)
    # All rules together, so that one batch writes one line of history and not several.
    await save(connection, tenant_id, known.values())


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
    known: dict[str, Incident],
) -> None:
    """Read the facts from the oldest one on, a part at a time, so that none is left out."""
    loaded, roots = False, {}
    before: list[Fact] = []
    cursor = await connection.cursor(_FACTS, tenant_id, user_id, rule.name, first, last)
    while rows := await cursor.fetch(_MOST_FACTS):
        part = [Fact(*row) for row in rows]
        # Facts of the same moment can be in two parts, so this looks at them again.
        ends = [one for one in before if one.at == part[0].at] + part
        near = before + part
        roots |= await _roots(connection, tenant_id, user_id, {one.session_id for one in near})
        if complete := chains(rule, near, roots, ends):
            if not loaded:
                loaded = True
                asked = (tenant_id, user_id, first - rule.within, last + rule.within)
                for row in await connection.fetch(_INCIDENTS, *asked):
                    known.setdefault(row["incident_id"], _loaded(row))
                sessions = {one for incident in known.values() for one in incident.session_ids}
                roots |= await _roots(connection, tenant_id, user_id, sessions - set(roots))
            incidents = list(known.values())
            for chain in complete:
                add(incidents, rule, user_id, chain, roots)
            known |= {one.incident_id: one for one in incidents}
        oldest = part[-1].at - rule.within
        before = [one for one in near if one.at >= oldest][-_MOST_FACTS:]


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
                add(known, rule, user_id, chain, roots)
        found += known
    for facts in device_facts(rules, events, {}).values():
        known = []
        for rule, fact in facts:
            add_to_device(known, rule, fact)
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
