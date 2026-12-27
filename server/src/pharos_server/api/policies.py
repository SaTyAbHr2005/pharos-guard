"""Look at the policies of the company, and change them with a second person. The rules are in
../policies.py and ../policytests.py."""

import asyncio
from collections.abc import AsyncIterator, Callable
from contextlib import asynccontextmanager
from typing import Annotated, Any, Literal

from fastapi import APIRouter, Depends, Path, Query, Request
from pydantic import AfterValidator, Field
from starlette.exceptions import HTTPException

from .. import policies, policytests
from ..bundles import PoliciesRefusedError
from ..contracts import MAX_MESSAGE_SIZE, Number
from ..notes import MAX_NOTE, clean_note
from ..signin import Person
from .callers import ADMIN, SECURITY, AtDashboard, Services, SignedIn
from .incidents import Form, read_form, wrong_form
from .privacy import _clean
from .sessions import list_cursor, write_cursor

router = APIRouter()

ChangeId = Annotated[str, Path(pattern=r"^chg_[0-7][0-9A-HJKMNP-TV-Z]{25}$")]


def _is_either(person: Person) -> Person:
    if not {ADMIN, SECURITY} & person.roles:
        raise HTTPException(403, "Only administrators and the security group can do this.")
    return person


def _is_admin(person: Person) -> Person:
    if ADMIN not in person.roles:
        raise HTTPException(403, "Only administrators can do this.")
    return person


async def _reader(person: SignedIn) -> Person:
    return _is_either(person)


async def _admin(person: SignedIn) -> Person:
    return _is_admin(person)


async def _reader_at_dashboard(person: AtDashboard) -> Person:
    return _is_either(person)


async def _admin_at_dashboard(person: AtDashboard) -> Person:
    return _is_admin(person)


Reader = Annotated[Person, Depends(_reader)]
Admin = Annotated[Person, Depends(_admin)]
# Everything that writes, tests or decides needs one of these (D-064).
ReaderAtDashboard = Annotated[Person, Depends(_reader_at_dashboard)]
AdminAtDashboard = Annotated[Person, Depends(_admin_at_dashboard)]


def _one_of(*allowed: int) -> Callable[[int], int]:
    """Take only these. With any number of days, the difference of two answers would say what
    happened on one day, also when fewer than 5 people did it (T-110)."""

    def check(days: int) -> int:
        if days not in allowed:
            raise ValueError(f"days is one of {allowed}")
        return days

    return check


class Testing(Form):
    """How far a test looks back."""

    days: Annotated[int, AfterValidator(_one_of(7, 14, 30))]


class Deciding(Form):
    """What the second person decides."""

    decision: Literal["published", "refused"]
    answer: Annotated[str, Field(max_length=MAX_NOTE)] | None = None
    seen_version: Number | None  # it has to be there, so that nobody forgets it


@asynccontextmanager
async def _problems() -> AsyncIterator[None]:
    """Turn what went wrong into an answer."""
    answers = {
        policies.ChangeNotThereError: (404, "There is no such change."),
        policies.PolicyNotThereError: (404, "There is no such policy or version."),
        policies.NoPoliciesError: (409, "There are no policies yet. An operator publishes them."),
        policies.NotTheMakerError: (403, "Only the person who made this change can do this."),
        policies.SomebodyElseError: (403, "Two people are needed. Somebody else has to decide."),
        policies.WrongStatusError: (409, "This change is not open any more, or it is another one."),
        policies.StaleError: (409, "A policy in this change was changed. Make the change again."),
        policies.NotTestedError: (409, "Test this change first."),
        policies.MovedError: (409, "There are newer policies. Look at the change again."),
        policies.NothingChangesError: (422, "This changes nothing."),
        policies.TooManyDraftsError: (429, "You have too many drafts. Take one back first."),
        policytests.BusyError: (429, "Another test is still running. Try again later."),
        policytests.NamesPersonError: (422, "A policy that names a person cannot be tested."),
        policytests.TooLargeError: (409, "The policies are too large for a test."),
    }
    try:
        yield
    except tuple(answers) as problem:
        raise HTTPException(*answers[type(problem)]) from None


# What counts now


@router.get("/policies")
async def show_policies(person: Reader, outside: Services) -> dict[str, Any]:
    """Show the policies of the newest bundle."""
    return await policies.shown(outside, person)


@router.get("/policies/versions")
async def list_versions(
    person: Reader,
    outside: Services,
    before: Annotated[int | None, Query(ge=1, lt=2**53)] = None,
    limit: Annotated[int, Query(ge=1, le=100)] = 20,
) -> dict[str, Any]:
    """List the bundles, the newest first."""
    found, following = await policies.versions(outside, person, before, limit)
    return {"versions": found, "next_before": following}


@router.get("/policies/silent")
async def show_silent(
    person: Reader, outside: Services, days: Annotated[int, AfterValidator(_one_of(7, 30, 90))] = 30
) -> dict[str, Any]:
    """Say what the silent policies would have changed. No names of people."""
    return await policytests.silent(outside, person, days)


@router.get("/policy-templates")
async def list_templates(person: Admin, outside: Services) -> dict[str, Any]:
    """Return what a new policy can start from."""
    return await policies.starters(outside, person)


# Changes


@router.get("/policy-changes")
async def list_changes(
    person: Reader,
    outside: Services,
    status: policies.Listed = "open",
    cursor: Annotated[str | None, Query(max_length=200)] = None,
    limit: Annotated[int, Query(ge=1, le=200)] = 50,
) -> dict[str, Any]:
    """List the newest changes. A draft is only for the person who made it."""
    last_at, _, last_id = list_cursor(cursor)
    found, place = await policies.listed(outside, person, status, (last_at, last_id), limit)
    return {
        "changes": found,
        # A cursor has three parts, and two are enough here.
        "next_cursor": write_cursor(place[0].isoformat(), place[1], place[1]) if place else None,
    }


@router.get("/policy-changes/{change_id}")
async def show_change(change_id: ChangeId, person: Reader, outside: Services) -> dict[str, Any]:
    """Show one change."""
    async with _problems():
        return await policies.show(outside, person, change_id)


async def _draft(
    request: Request, person: Person, outside: Any, change_id: str | None = None
) -> dict[str, Any]:
    wanted = await read_form(policies.Wanted, request, MAX_MESSAGE_SIZE)
    if len(wanted.note) > MAX_NOTE:
        raise wrong_form()
    wanted = wanted.model_copy(update={"note": await _clean(wanted.note)})
    async with _problems():
        return await policies.draft(outside, person, wanted, change_id)


@router.post("/policy-changes", status_code=201)
async def make_change(
    request: Request, person: AdminAtDashboard, outside: Services
) -> dict[str, Any]:
    """Keep a new draft."""
    return await _draft(request, person, outside)


@router.put("/policy-changes/{change_id}")
async def change_draft(
    change_id: ChangeId, request: Request, person: AdminAtDashboard, outside: Services
) -> dict[str, Any]:
    """Change an own draft. It has to be tested again."""
    return await _draft(request, person, outside, change_id)


@router.post("/policy-changes/{change_id}/test")
async def test_change(
    change_id: ChangeId, request: Request, person: ReaderAtDashboard, outside: Services
) -> dict[str, Any]:
    """Test a change on past events."""
    asked = await read_form(Testing, request)
    async with _problems():
        try:
            return await policytests.test_change(outside, person, change_id, asked.days)
        except PoliciesRefusedError:
            raise _refused() from None


@router.post("/policy-changes/{change_id}/send")
async def send_change(
    change_id: ChangeId, person: ReaderAtDashboard, outside: Services
) -> dict[str, Any]:
    """Ask a second person."""
    async with _problems():
        return await policies.send(outside, person, change_id)


@router.post("/policy-changes/{change_id}/withdraw")
async def withdraw_change(
    change_id: ChangeId, person: ReaderAtDashboard, outside: Services
) -> dict[str, Any]:
    """Take the own change back."""
    async with _problems():
        return await policies.withdraw(outside, person, change_id)


@router.post("/policy-changes/{change_id}/decision")
async def decide_change(
    change_id: ChangeId, request: Request, person: ReaderAtDashboard, outside: Services
) -> dict[str, Any]:
    """Publish or refuse the change of somebody else."""
    asked = await read_form(Deciding, request)
    if asked.decision == "refused":
        answer = await _clean(asked.answer or "")
    else:
        answer = await asyncio.to_thread(clean_note, asked.answer)
    async with _problems():
        try:
            return await policies.decide(
                outside, person, change_id, asked.decision, answer, asked.seen_version
            )
        except PoliciesRefusedError:
            raise _refused() from None


def _refused() -> HTTPException:
    """Say it without the reasons, because they quote the policy and somebody else wrote it."""
    return HTTPException(409, "These policies cannot be used any more. Make the change again.")
