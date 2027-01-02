"""Changes of policies: draft, send, decide and publish. See docs/contracts.md section 14, from
"Policies" to "Changes of policies".

Nobody holds a connection while pharos-decision works. So a change is read first, then checked,
and the last transaction looks again at everything that could be different by then.
"""

import asyncio
import hashlib
import json
from dataclasses import dataclass
from datetime import datetime
from typing import Any, Literal, Self

import asyncpg
from pydantic import BaseModel, ConfigDict, model_validator

from . import bundles, policyforms
from .api.callers import write_time
from .bundles import DecisionError, PoliciesRefusedError, PolicySet
from .contracts import ContractError, Number, PolicyId
from .ids import new_id
from .signin import Person
from .stops import ONLY_WATCHED

MOST_DRAFTS = 20  # of one person
MOST_NAMES = 200  # of agents and of groups
_WALK = 50  # bundles at a time
_MAX_CEDAR = 65536  # characters, as in a bundle

Kind = Literal["set", "remove", "restore"]
Listed = Literal["open", "decided", "all"]

# A draft is only for the person who made it, also after it was withdrawn. $2 is the caller.
_SEEN = "(change.made_by = $2 OR change.sent_at IS NOT NULL)"
_SHORT = """change.change_id, change.kind, change.policy_id, change.title, change.mode,
    change.restore_version, change.note, change.status, change.made_by, maker.name AS made_by_name,
    change.made_at, change.sent_at, change.decided_by, decider.name AS decided_by_name,
    change.decided_at, change.answer, change.bundle_version, change.base"""
_FROM = f"""FROM policy_changes AS change
    JOIN users AS maker ON maker.tenant_id = change.tenant_id AND maker.user_id = change.made_by
    LEFT JOIN users AS decider
        ON decider.tenant_id = change.tenant_id AND decider.user_id = change.decided_by
    WHERE change.tenant_id = $1 AND {_SEEN}"""
_ONE = f"""SELECT {_SHORT}, change.cedar, change.form, change.before, change.after, change.test,
    change.revision {_FROM} AND change.change_id = $3"""
_STATUSES = {
    "open": ["draft", "waiting"],
    "decided": ["refused", "published"],
    "all": ["draft", "waiting", "withdrawn", "refused", "published"],
}


class ChangeNotThereError(LookupError):
    """There is no such change that this person can see."""


class PolicyNotThereError(LookupError):
    """There is no such policy in the newest bundle, or no such older set."""


class NoPoliciesError(RuntimeError):
    """The company has no bundle yet."""


class NotTheMakerError(PermissionError):
    """Only the one who made the change can do this."""


class SomebodyElseError(PermissionError):
    """Two people are needed, and this is the same one."""


class WrongStatusError(RuntimeError):
    """The change is not a draft, or not waiting any more."""


class StaleError(RuntimeError):
    """A policy in the change is another one by now."""


class NotTestedError(RuntimeError):
    """This content was never tested."""


class MovedError(RuntimeError):
    """There is a newer bundle than the one that the person saw."""


class NothingChangesError(ValueError):
    """Everything is as this change wants it already."""


class TooManyDraftsError(RuntimeError):
    """This person has too many drafts."""


class Wanted(BaseModel):
    """What somebody wants to change."""

    model_config = ConfigDict(strict=True, frozen=True, extra="ignore")

    kind: Kind
    policy_id: PolicyId | None = None
    mode: Literal["enforce", "silent"] | None = None
    form: policyforms.Form | None = None
    cedar: str | None = None
    restore_version: Number | None = None
    note: str

    @model_validator(mode="after")
    def _belongs_to_the_kind(self) -> Self:
        text = self.form is not None or self.cedar is not None
        if self.kind == "restore":
            good = self.restore_version is not None and self.policy_id is None
            good = good and self.mode is None and not text
        elif self.kind == "remove":
            good = self.policy_id is not None and self.restore_version is None
            good = good and self.mode is None and not text
        else:
            # Only a form can make a new ID.
            good = self.mode is not None and self.restore_version is None
            good = good and (self.policy_id is not None or self.form is not None)
            good = good and (self.form is None or self.cedar is None)
        if not good:
            raise ValueError("the fields do not belong together")
        return self


@dataclass(frozen=True)
class Sets:
    """A change with the policies before and after it."""

    row: Any
    current: PolicySet
    after: list[dict[str, str]]
    stale: bool

    @property
    def changed(self) -> list[str]:
        """Return the policies that differ, in the order of the sets."""
        old, new = _by_id(self.current.policies), _by_id(self.after)
        return [one for one in {**old, **new} if old.get(one) != new.get(one)]


def _by_id(policies: list[dict[str, str]]) -> dict[str, dict[str, str]]:
    return {one["id"]: one for one in policies}


def _digest(kind: Kind, policy_id: str | None, policies: list[dict[str, str]]) -> str:
    """Return the hash of what a change replaces: one policy or none, or the whole set."""
    known = _by_id(policies)
    part = known.get(policy_id) if kind != "restore" else [known[name] for name in sorted(known)]
    return hashlib.sha256(json.dumps(part, sort_keys=True).encode()).hexdigest()


def _is_stale(row: Any, current: PolicySet | None) -> bool:
    """Say whether a policy in an open change is another one than when it was drafted."""
    if row["status"] not in _STATUSES["open"]:
        return False
    policies = current.policies if current else []
    return row["base"] != _digest(row["kind"], row["policy_id"], policies)


def _apply(change: Any, current: PolicySet, old: PolicySet | None) -> list[dict[str, str]]:
    """Return the policies with this change."""
    if change["kind"] == "restore":
        return old.policies
    name, known = change["policy_id"], _by_id(current.policies)
    if change["kind"] == "remove":
        known.pop(name, None)
    else:  # a new one comes last, and another one stays in its place
        known[name] = {"id": name, "mode": change["mode"], "cedar": change["cedar"]}
    return list(known.values())


def _payload(
    outside: Any,
    tenant_id: str,
    current: PolicySet,
    after: list[dict[str, str]],
    created_at: datetime | None = None,
) -> bytes:
    """Return the next bundle. The settings of the newest one stay."""
    try:
        return bundles.build(
            outside.keys, tenant_id, current.version + 1, after, current.settings, created_at
        )
    except ContractError:  # such as too many policies
        raise PoliciesRefusedError(["the set of policies is too large"]) from None


def summary(policy: dict[str, str], words: dict[str, dict[str, Any]]) -> dict[str, Any]:
    """Return a policy with what it does and says."""
    known = words.get(policy["id"], {})
    message = {name: known.get(name) for name in ("what", "why", "next")}
    return {
        "id": policy["id"],
        "title": known.get("title") or policy["id"],
        "mode": policy["mode"],
        "result": known.get("result"),
        "approver": known.get("approver"),
        "message": message if message["what"] else None,
        "cedar": policy["cedar"],
    }


# What counts now


async def shown(outside: Any, person: Person) -> dict[str, Any]:
    """Return the policies of the newest bundle, and how many changes this person can decide."""
    async with outside.database.company(person.tenant_id) as connection:
        current = await bundles.read(connection, outside.keys, person.tenant_id)
        waiting = await connection.fetchval(
            """SELECT count(*) FROM policy_changes
               WHERE tenant_id = $1 AND status = 'waiting' AND made_by <> $2""",
            person.tenant_id,
            person.user_id,
        )
        forms = await _forms(connection, person.tenant_id, current) if current else {}
    if current is None:
        return {"bundle_version": None, "published_at": None, "policies": [], "waiting": waiting}
    words = await words_now(outside, current)
    return {
        "bundle_version": current.version,
        "published_at": write_time(current.published_at),
        "policies": [
            {
                **summary(one, words),
                "built_in": words[one["id"]]["built_in"],
                "form": forms.get(one["id"]),
            }
            for one in current.policies
        ],
        "waiting": waiting,
    }


async def _forms(connection: Any, tenant_id: str, current: PolicySet) -> dict[str, Any]:
    """Return the forms that made exactly these texts."""
    rows = await connection.fetch(
        """SELECT DISTINCT ON (change.policy_id) change.policy_id, change.form
           FROM policy_changes AS change
           JOIN unnest($2::text[], $3::text[]) AS policy (policy_id, cedar)
               ON policy.policy_id = change.policy_id AND policy.cedar = change.cedar
           WHERE change.tenant_id = $1 AND change.status = 'published' AND change.form IS NOT NULL
           ORDER BY change.policy_id, change.bundle_version DESC""",
        tenant_id,
        [one["id"] for one in current.policies],
        [one["cedar"] for one in current.policies],
    )
    return {row["policy_id"]: json.loads(row["form"]) for row in rows}


async def versions(
    outside: Any, person: Person, before: int | None, limit: int
) -> tuple[list[dict[str, Any]], int | None]:
    """Return the newest bundles before a number, and the number for the next ones."""
    async with outside.database.company(person.tenant_id) as connection:
        rows = await connection.fetch(
            """SELECT bundle.bundle_version, bundle.created_at, change.change_id, change.kind,
                   change.policy_id, change.title
               FROM bundles AS bundle LEFT JOIN policy_changes AS change
                   USING (tenant_id, bundle_version)
               WHERE bundle.tenant_id = $1
               AND ($2::bigint IS NULL OR bundle.bundle_version < $2)
               ORDER BY bundle.bundle_version DESC LIMIT $3""",
            person.tenant_id,
            before,
            limit + 1,
        )
        more, rows = len(rows) > limit, rows[:limit]
        found = [
            {
                "bundle_version": row["bundle_version"],
                "published_at": write_time(row["created_at"]),
                "policies": (
                    await bundles.facts(connection, person.tenant_id, row["bundle_version"])
                ).count,
                "change": {name: row[name] for name in ("change_id", "kind", "policy_id", "title")}
                if row["change_id"]
                else None,
            }
            for row in rows
        ]
    return found, found[-1]["bundle_version"] if more else None


async def silent_since(
    connection: Any, tenant_id: str, current: PolicySet
) -> dict[str, tuple[int, datetime]]:
    """Return the silent policies, each with the bundle in which it became silent."""
    still = {one["id"] for one in current.policies if one["mode"] == "silent"}
    since = dict.fromkeys(sorted(still), (current.version, current.published_at))
    before, more = current.version, True
    while still and more:
        rows = await connection.fetch(
            """SELECT bundle_version, created_at FROM bundles
               WHERE tenant_id = $1 AND bundle_version < $2
               ORDER BY bundle_version DESC LIMIT $3""",
            tenant_id,
            before,
            _WALK,
        )
        more = len(rows) == _WALK
        for row in rows:
            before = row["bundle_version"]
            still &= (await bundles.facts(connection, tenant_id, before)).silent
            if not still:
                break
            since |= dict.fromkeys(still, (before, row["created_at"]))
    return since


async def starters(outside: Any, person: Person) -> dict[str, Any]:
    """Return what somebody can start a new policy from."""
    async with outside.database.company(person.tenant_id) as connection:
        current = await bundles.read(connection, outside.keys, person.tenant_id)
        agents = await connection.fetch(
            # A policy does nothing where Pharos only reads the records.
            f"""SELECT agent FROM sessions WHERE tenant_id = $1
                GROUP BY agent HAVING NOT bool_and({ONLY_WATCHED}) ORDER BY agent LIMIT $2""",  # noqa: S608
            person.tenant_id,
            MOST_NAMES,
        )
        groups = await connection.fetch(
            """SELECT DISTINCT unnest(groups) AS name FROM users WHERE tenant_id = $1
               ORDER BY name LIMIT $2""",
            person.tenant_id,
            MOST_NAMES,
        )
    there = _by_id(current.policies) if current else {}
    return {
        "templates": policyforms.templates(),
        "built_in": [
            {name: one[name] for name in ("id", "title", "cedar")}
            for one in await outside.engine.built_in()
            if one["id"] not in there
        ],
        "agents": [row["agent"] for row in agents],
        "groups": [row["name"] for row in groups],
    }


# One change


def _view(row: Any, person: Person, stale: bool) -> dict[str, Any]:
    """Return a change as a list shows it."""
    decider = row["decided_by"]
    return {
        **{
            name: row[name]
            for name in (
                "change_id", "kind", "policy_id", "title", "mode", "restore_version", "note",
                "status", "answer", "bundle_version",
            )
        },
        "made_by": {"id": row["made_by"], "name": row["made_by_name"]},
        "made_at": write_time(row["made_at"]),
        "sent_at": row["sent_at"] and write_time(row["sent_at"]),
        "stale": stale,
        "decided_by": {"id": decider, "name": row["decided_by_name"]} if decider else None,
        "decided_at": row["decided_at"] and write_time(row["decided_at"]),
        "may_decide": row["status"] == "waiting" and row["made_by"] != person.user_id,
    }  # fmt: skip


async def listed(
    outside: Any,
    person: Person,
    status: Listed,
    after: tuple[datetime | None, str | None],
    limit: int,
) -> tuple[list[dict[str, Any]], tuple[datetime, str] | None]:
    """Return the newest changes that this person can see, and the place of the next one."""
    async with outside.database.company(person.tenant_id) as connection:
        rows = await connection.fetch(
            f"""SELECT {_SHORT} {_FROM} AND change.status = ANY ($3::text[])
                AND ($4::timestamptz IS NULL
                    OR (change.made_at, change.change_id) < ($4, $5::text))
                ORDER BY change.made_at DESC, change.change_id DESC LIMIT $6""",
            person.tenant_id,
            person.user_id,
            _STATUSES[status],
            *after,
            limit + 1,
        )
        current = None
        if any(row["status"] in _STATUSES["open"] for row in rows):
            current = await bundles.read(connection, outside.keys, person.tenant_id)
    more, rows = len(rows) > limit, rows[:limit]
    following = (rows[-1]["made_at"], rows[-1]["change_id"]) if more else None
    return [_view(row, person, _is_stale(row, current)) for row in rows], following


async def _find(connection: Any, person: Person, change_id: str) -> Any:
    row = await connection.fetchrow(_ONE, person.tenant_id, person.user_id, change_id)
    if row is None:
        raise ChangeNotThereError
    return row


async def _sets(outside: Any, connection: Any, person: Person, row: Any) -> Sets:
    """Return the policies before and after a change, as it would be now."""
    current = await bundles.read(connection, outside.keys, person.tenant_id)
    if current is None:
        raise NoPoliciesError
    old = None
    if row["kind"] == "restore":
        version = row["restore_version"]
        old = await bundles.read(connection, outside.keys, person.tenant_id, version)
    return Sets(row, current, _apply(row, current, old), _is_stale(row, current))


async def find_sets(outside: Any, person: Person, change_id: str) -> Sets:
    """Return a change with its policies, for a test."""
    async with outside.database.company(person.tenant_id) as connection:
        return await _sets(outside, connection, person, await _find(connection, person, change_id))


async def words_now(outside: Any, current: PolicySet) -> dict[str, dict[str, Any]]:
    """Return what the policies of the newest bundle say. Its reasons are not for a reader."""
    try:
        return await outside.engine.words(current.payload)
    except PoliciesRefusedError:
        raise DecisionError("pharos-decision does not take the newest bundle") from None


async def words_of(outside: Any, person: Person, sets: Sets) -> tuple[dict, dict]:
    """Return what the policies before and after a change say."""
    before = await words_now(outside, sets.current)
    # With a fixed time, the same policies give the same bytes, and the engine is asked once.
    payload = await asyncio.to_thread(
        _payload, outside, person.tenant_id, sets.current, sets.after, sets.current.published_at
    )
    return before, await outside.engine.words(payload)


def _differences(sets: Sets, before: dict, after: dict) -> dict[str, list[dict[str, Any]]]:
    old, new = _by_id(sets.current.policies), _by_id(sets.after)
    return {
        "before": [summary(old[one], before) for one in sets.changed if one in old],
        "after": [summary(new[one], after) for one in sets.changed if one in new],
    }


async def _differences_now(outside: Any, person: Person, sets: Sets) -> dict[str, Any]:
    """Return what differs. Policies that the engine does not take any more have no words."""
    before = await words_now(outside, sets.current)
    try:
        _, after = await words_of(outside, person, sets)
    except PoliciesRefusedError:
        after = {}
    return _differences(sets, before, after)


async def show(outside: Any, person: Person, change_id: str) -> dict[str, Any]:
    """Return one change with everything."""
    async with outside.database.company(person.tenant_id) as connection:
        row = await _find(connection, person, change_id)
        sets = None if row["decided_by"] else await _sets(outside, connection, person, row)
    if sets:
        differences = await _differences_now(outside, person, sets)
    else:
        differences = {name: json.loads(row[name]) for name in ("before", "after")}
    return {
        **_view(row, person, sets is not None and sets.stale),
        "cedar": row["cedar"],
        "form": json.loads(row["form"]) if row["form"] else None,
        **differences,
        "test": json.loads(row["test"]) if row["test"] else None,
    }


# Drafting


async def draft(
    outside: Any, person: Person, wanted: Wanted, change_id: str | None = None
) -> dict[str, Any]:
    """Keep a new draft, or change an own one."""
    who = (person.tenant_id, person.user_id)
    async with outside.database.company(person.tenant_id) as connection:
        if change_id:
            _own(await _find(connection, person, change_id), person, "draft")
        current = await bundles.read(connection, outside.keys, person.tenant_id)
        if current is None:
            raise NoPoliciesError
        old = None
        if wanted.kind == "restore":
            version = wanted.restore_version
            old = await bundles.read(connection, outside.keys, person.tenant_id, version)
            if old is None:
                raise PolicyNotThereError
        taken = await _taken(connection, person, change_id, current)
    change = _content(wanted, current, taken)
    sets = Sets(change, current, _apply(change, current, old), False)
    if not sets.changed:
        raise NothingChangesError
    words, after = await words_of(outside, person, sets)
    if wanted.kind == "restore":
        title = f"Go back to version {wanted.restore_version}"
    else:
        title = (words if wanted.kind == "remove" else after)[change["policy_id"]]["title"]
    values = (
        wanted.kind, change["policy_id"], title, change["mode"], change["cedar"],
        json.dumps(wanted.form.model_dump(mode="json")) if wanted.form else None,
        wanted.restore_version, wanted.note,
        _digest(wanted.kind, change["policy_id"], current.policies),
    )  # fmt: skip
    async with outside.database.company(person.tenant_id) as connection:
        if change_id:
            # The database forgets the test when the content is another one.
            if not await connection.fetchval(
                """UPDATE policy_changes SET kind = $4, policy_id = $5, title = $6, mode = $7,
                       cedar = $8, form = $9::jsonb, restore_version = $10, note = $11, base = $12,
                       test = NULL
                   WHERE tenant_id = $1 AND made_by = $2 AND change_id = $3 AND status = 'draft'
                   RETURNING change_id""",
                *who,
                change_id,
                *values,
            ):
                raise WrongStatusError
        else:
            change_id = new_id("chg")
            # Two drafts at the same time must not pass the limit together.
            await connection.execute(
                "SELECT pg_advisory_xact_lock(hashtextextended($1, 21))",
                f"draft/{'/'.join(who)}",
            )
            count = await connection.fetchval(
                """SELECT count(*) FROM policy_changes
                   WHERE tenant_id = $1 AND made_by = $2 AND status = 'draft'""",
                *who,
            )
            if count >= MOST_DRAFTS:
                raise TooManyDraftsError
            await connection.execute(
                """INSERT INTO policy_changes (tenant_id, made_by, change_id, kind, policy_id,
                       title, mode, cedar, form, restore_version, note, base)
                   VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10, $11, $12)""",
                *who,
                change_id,
                *values,
            )
    return await show(outside, person, change_id)


def _content(wanted: Wanted, current: PolicySet, taken: set[str]) -> dict[str, Any]:
    """Return the policy, the mode and the text of a change."""
    name, known = wanted.policy_id, _by_id(current.policies)
    cedar = wanted.cedar
    if wanted.form is not None:
        name = name or policyforms.policy_id(wanted.form.title, taken)
        cedar = policyforms.to_cedar(name, wanted.form)
    elif cedar is None and wanted.kind != "restore":
        if name not in known:
            raise PolicyNotThereError
        cedar = known[name]["cedar"] if wanted.kind == "set" else None
    if cedar is not None and not 1 <= len(cedar) <= _MAX_CEDAR:
        raise PoliciesRefusedError([f"{name}: the text needs 1 to {_MAX_CEDAR} characters"])
    return {"kind": wanted.kind, "policy_id": name, "mode": wanted.mode, "cedar": cedar}


async def _taken(
    connection: Any, person: Person, change_id: str | None, current: PolicySet
) -> set[str]:
    """Return the IDs that a new policy cannot get: of now, of the past and of open changes."""
    rows = await connection.fetch(
        """SELECT policy_id FROM policy_words WHERE tenant_id = $1
           UNION SELECT policy_id FROM policy_changes WHERE tenant_id = $1
               AND policy_id IS NOT NULL AND change_id IS DISTINCT FROM $3
               AND (status = 'waiting' OR (status = 'draft' AND made_by = $2))""",
        person.tenant_id,
        person.user_id,
        change_id,
    )
    return {row["policy_id"] for row in rows} | _by_id(current.policies).keys()


def _own(row: Any, person: Person, *statuses: str) -> None:
    if row["made_by"] != person.user_id:
        raise NotTheMakerError
    if row["status"] not in statuses:
        raise WrongStatusError


async def _lock(connection: Any, person: Person, change_id: str) -> None:
    """Keep the change as it is until the end of the transaction."""
    await connection.fetchval(
        "SELECT 1 FROM policy_changes WHERE tenant_id = $1 AND change_id = $2 FOR UPDATE",
        person.tenant_id,
        change_id,
    )


async def send(outside: Any, person: Person, change_id: str) -> dict[str, Any]:
    """Ask a second person."""
    async with outside.database.company(person.tenant_id) as connection:
        await _lock(connection, person, change_id)
        row = await _find(connection, person, change_id)
        _own(row, person, "draft")
        if _is_stale(row, await bundles.read(connection, outside.keys, person.tenant_id)):
            raise StaleError
        if row["test"] is None and row["kind"] != "restore":
            raise NotTestedError
        await _set_status(connection, person, change_id, "waiting")
    return await show(outside, person, change_id)


async def withdraw(outside: Any, person: Person, change_id: str) -> dict[str, Any]:
    """Take the own change back, while nobody has decided."""
    async with outside.database.company(person.tenant_id) as connection:
        await _lock(connection, person, change_id)
        _own(await _find(connection, person, change_id), person, "draft", "waiting")
        await _set_status(connection, person, change_id, "withdrawn")
    return await show(outside, person, change_id)


async def _set_status(connection: Any, person: Person, change_id: str, status: str) -> None:
    await connection.execute(
        "UPDATE policy_changes SET status = $3 WHERE tenant_id = $1 AND change_id = $2",
        person.tenant_id,
        change_id,
        status,
    )


async def keep_test(outside: Any, person: Person, sets: Sets, test: dict[str, Any]) -> None:
    """Keep the newest test with the content that it was about."""
    async with outside.database.company(person.tenant_id) as connection:
        if not await connection.fetchval(
            """UPDATE policy_changes SET test = $4::jsonb
               WHERE tenant_id = $1 AND change_id = $2 AND revision = $3
               AND status IN ('draft', 'waiting') RETURNING change_id""",
            person.tenant_id,
            sets.row["change_id"],
            sets.row["revision"],
            json.dumps(test),
        ):
            raise WrongStatusError


# Deciding


async def decide(
    outside: Any,
    person: Person,
    change_id: str,
    decision: Literal["published", "refused"],
    answer: str | None,
    seen_version: int | None,
) -> dict[str, Any]:
    """Publish or refuse the change of somebody else."""
    async with outside.database.company(person.tenant_id) as connection:
        row = await _find(connection, person, change_id)
        if row["made_by"] == person.user_id:
            raise SomebodyElseError
        if row["status"] != "waiting":
            raise WrongStatusError
        if await bundles.newest_version(connection, person.tenant_id) != seen_version:
            raise MovedError
        sets = await _sets(outside, connection, person, row)
        # Somebody can publish between the two reads. What is read here is what gets changed.
        if sets.current.version != seen_version:
            raise MovedError
    version = payload = words = None
    if decision == "published":
        if sets.stale:
            raise StaleError
        version = sets.current.version + 1
        # These exact bytes are checked, and then signed.
        payload = await asyncio.to_thread(
            _payload, outside, person.tenant_id, sets.current, sets.after
        )
        words = await outside.engine.check(payload)
        before = await words_now(outside, sets.current)
        differences = _differences(sets, before, {one["id"]: one for one in words})
    else:
        differences = await _differences_now(outside, person, sets)
    try:
        async with outside.database.company(person.tenant_id) as connection:
            if not await connection.fetchval(bundles.TRY_TURN, person.tenant_id):
                raise MovedError  # somebody publishes at this moment
            newest = await bundles.newest_version(connection, person.tenant_id)
            if newest != sets.current.version:
                raise MovedError
            # Of two people who decide at the same time, the second one finds nothing here. The
            # database refuses the bundle without this row.
            if not await connection.fetchval(
                """UPDATE policy_changes SET status = $3, decided_by = $4, answer = $5,
                       before = $6::jsonb, after = $7::jsonb, bundle_version = $8
                   WHERE tenant_id = $1 AND change_id = $2 AND status = 'waiting'
                   RETURNING change_id""",
                person.tenant_id,
                change_id,
                decision,
                person.user_id,
                answer,
                json.dumps(differences["before"], ensure_ascii=False),
                json.dumps(differences["after"], ensure_ascii=False),
                version,
            ):
                raise WrongStatusError
            if payload:
                await bundles.store(
                    connection, outside.keys, person.tenant_id, version, payload, words
                )
    except asyncpg.UniqueViolationError:  # an operator who does not take turns
        raise MovedError from None
    return await show(outside, person, change_id)


async def own_changes(
    connection: Any, tenant_id: str, user_id: str, full: bool
) -> list[dict[str, Any]]:
    """Return what this person drafted and decided, for an export. The texts of the policies
    belong to the company. Only the person sees a draft that was never sent."""
    rows = await connection.fetch(
        """SELECT change_id, kind, policy_id, title, note, status, made_by, made_at, decided_by,
               decided_at, answer
           FROM policy_changes WHERE tenant_id = $1
           AND (decided_by = $2 OR (made_by = $2 AND (sent_at IS NOT NULL OR NOT $3)))
           ORDER BY made_at, change_id""",
        tenant_id,
        user_id,
        full,
    )
    return [_as_work(row, row["made_by"] == user_id) for row in rows]


def _as_work(row: Any, made: bool) -> dict[str, Any]:
    return {
        "type": "decision",
        **{name: row[name] for name in ("change_id", "kind", "policy_id", "title")},
        "decision": "drafted" if made else row["status"],
        "reason": row["note"] if made else row["answer"],
        "decided_at": write_time(row["made_at"] if made else row["decided_at"]),
    }
