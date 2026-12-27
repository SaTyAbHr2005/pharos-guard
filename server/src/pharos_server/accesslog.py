"""The access log: who looked at the data of whom. See docs/contracts.md section 14.

Every answer with data of another person writes a line, in the same transaction and before the
answer is sent.
"""

from collections.abc import Collection, Iterable
from typing import Any

from .signin import Person

# One thing that the line is about, each in a column of its own
IDS = (
    "session_id",
    "incident_id",
    "evidence_id",
    "stop_id",
    "approval_id",
    "report_id",
    "file_id",
    "erasure_id",
    "change_id",
)
COLUMNS = ("tenant_id", "user_id", "action", "owner_id", "people", "reason", *IDS)
_INSERT = f"""INSERT INTO access_log ({", ".join(COLUMNS)})
    VALUES ({", ".join(f"${number}" for number in range(1, len(COLUMNS) + 1))})"""  # noqa: S608

# What each action means for the person whose data it was: what somebody looked at, and as whom.
# An action that is not here shows nobody's data.
LOOKS = {
    "list_sessions": ("list", "security"),
    "open_session": ("session", "security"),
    "list_files": ("list", "security"),
    "list_reports": ("list", "security"),
    "close_report": ("report", "security"),
    "list_approvals": ("list", "approver"),
    "open_approval": ("approval", "approver"),
    "decide_approval": ("approval", "approver"),
    "list_incidents": ("list", "security"),
    "open_incident": ("incident", "security"),
    "change_incident": ("incident", "security"),
    "list_stops": ("list", "security"),
    "make_stop": ("stop", "security"),
    "lift_stop": ("stop", "security"),
    "open_evidence": ("evidence", "security"),
    "show_access_log": ("access_log", "privacy"),
    "find_people": ("list", "privacy"),
    "export_person": ("export", "privacy"),
    "list_erasures": ("list", "privacy"),
    "ask_erasure": ("erasure", "privacy"),
    "decide_erasure": ("erasure", "privacy"),
}
ACTIONS = frozenset(LOOKS) | {
    "register_file",
    "remove_file",
    "connect_chat",
    "disconnect_chat",
    "export_own",
    "withdraw_erasure",
    "test_policy",
    "silent_results",
}


async def write_down(
    connection: Any,
    person: Person,
    action: str,
    *,
    owner_id: str | None = None,
    people: Iterable[str | None] = (),
    reason: str | None = None,
    **ids: str | None,
) -> None:
    """Write who did what. owner_id is whose thing it is, and people are all others in it."""
    if unknown := ids.keys() - set(IDS):
        raise TypeError(f"the access log has no column {sorted(unknown)}")
    others = {*people} - {None, person.user_id, owner_id}
    await connection.execute(
        _INSERT,
        person.tenant_id,
        person.user_id,
        action,
        owner_id,
        sorted(others),
        reason,
        *(ids.get(name) for name in IDS),
    )


async def write_list(
    connection: Any, person: Person, action: str, shown: Collection[str | None]
) -> None:
    """Write whose data a list shows. A list with only the own data writes nothing.

    None in shown is something that belongs to nobody, such as a stop for the whole company.
    """
    if not shown or {*shown} != {person.user_id}:
        await write_down(connection, person, action, people=shown)
