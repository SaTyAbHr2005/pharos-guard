"""Read the log files of a vendor that Pharos can only watch. See docs/connectors.md, section 10.

vendor_records.py starts it. The vendor writes a file for each kind of record every few minutes
and deletes it after 30 days. A file is done only when all its events are in the queue, and one
that could not be read is tried again in each run. The same record always becomes the same event,
so a file that comes twice changes nothing.
"""

import hashlib
import json
import logging
from collections.abc import Callable, Iterator
from datetime import datetime, timedelta
from http import HTTPStatus
from typing import Annotated, Any

from pydantic import Field

from ..api.callers import write_time
from ..chat.config import Token, _Part
from ..compliance import (
    LogFiles,
    RecordsError,
    RecordsRefusedError,
    TooLargeError,
    is_id,
    rows,
)
from ..queue import QueueError
from . import vendor_history
from .vendor_history import (
    StoppedError,
    _Conversation,
    _encode,
    _moment,
    _Run,
    _text,
    _Work,
)

_log = logging.getLogger("pharos.history")
VENDOR = "chatgpt_logs"
_KEPT = timedelta(days=30)  # by the vendor
_OVERLAP = timedelta(hours=2)  # a file can appear in the list after a newer one
_MOST_FAILURES = 3  # one after the other. Then the rest waits for the next run
_TELL = timedelta(days=7)  # so long somebody can read what is missing
_OPEN_CALLS = 1000
_MISSED = {
    "lost": "files were deleted by the vendor before they were read",
    "unread": "records could not be read",
    "unchecked": "messages or uses of a tool were not looked at completely",
}
_CHAT, _WORK, _CODEX = "chatgpt", "chatgpt_work", "chatgpt_codex"  # agent.product


class Source(_Part):
    """What one company lets Pharos read. The key is in no other place."""

    key: Token
    workspace: Annotated[str, Field(pattern=r"^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$")]
    days: Annotated[int, Field(ge=1, le=30)]
    chats: bool
    apps: bool
    codex: bool


class Worker(vendor_history.Worker):
    """Reads for every company in the file."""

    vendor = VENDOR
    path = "chatgpt-logs"
    turn = "vendor-logs"

    def _work(self, tenant_id: str, source: Any, cursors: Any) -> tuple[Any, _Work]:
        run = _LogRun(self, tenant_id, source, self._records[tenant_id], cursors)
        kinds = (
            ("chats", source.chats, "CONVERSATION_MESSAGE"),
            ("apps", source.apps, "APP_LOG"),
            ("Codex", source.codex, "CODEX_LOG"),
        )
        return run, [
            (name, lambda kind=kind: run.files(kind)) for name, wanted, kind in kinds if wanted
        ]


class _LogRun(_Run):
    """One time through the new files of a company."""

    def __init__(self, *about: Any) -> None:
        super().__init__(*about)
        self._files: LogFiles = self._records
        self._waiting = 0  # files that have to be read again
        self._gaps: list[str] = []
        self._missed: dict[str, int] = {}

    def notes(self) -> list[str]:
        """Return what is missing, although the vendor answered."""
        found = list(dict.fromkeys(self._gaps))  # each kind can have the same one
        for name, text in _MISSED.items():
            if self._missed.get(name):
                found.append(f"{self._missed[name]} {text}")
        if self._waiting:
            found.append(f"{self._waiting} files could not be read yet, and are tried again")
        return found

    async def files(self, kind: str) -> None:
        """Read the files of one kind that are new, the oldest first.

        The state has: after, the end of the newest file that came up. done, the files before it
        that can still be in the list. missing, those that could not be read. missed, what will
        never come, for a week. oldest, where the first run began.
        """
        state = self._state(kind)
        done: dict[str, str] = state.setdefault("done", {})
        missing: dict[str, dict[str, Any]] = state.setdefault("missing", {})
        # How far back counts only for the first run. After a long stop, older ones are new too.
        state.setdefault("oldest", self._oldest.isoformat())
        if self._now - (_moment(state.get("missed", {}).get("at")) or self._now) > _TELL:
            del state["missed"]
        try:
            await self._again(kind, missing, done)
            await self._new_files(kind, state, missing, done)
        finally:
            self._waiting += len(missing)
            for name in _MISSED:
                count = state.get("missed", {}).get(name, 0)
                self._missed[name] = self._missed.get(name, 0) + count

    async def _again(self, kind: str, missing: dict[str, Any], done: dict[str, str]) -> None:
        failures = 0
        for name, about in list(missing.items()):
            if failures == _MOST_FAILURES:  # the new ones must not wait for these
                return
            if await self._file(kind, about):
                done[name] = about["end_time"]
            else:
                failures += 1
            del missing[name]
            if name not in done:
                missing[name] = about  # at the end, so that another one is first next time
            await self._save()

    async def _new_files(
        self, kind: str, state: dict[str, Any], missing: dict[str, Any], done: dict[str, str]
    ) -> None:
        after = _moment(state.get("after"))
        self._look_for_gap(state, after)
        kept_from = self._now - _KEPT
        place = max(after - _OVERLAP, kept_from) if after else max(self._oldest, kept_from)
        failures = 0
        while True:
            page = await self._files.listed(kind, place.isoformat())
            for about in rows(page, "data"):
                name, end = about.get("id"), _moment(about.get("end_time"))
                if not is_id(name) or end is None or about.get("event_type") != kind:
                    raise RecordsError("The vendor answered something else.")
                if name in done or name in missing:
                    continue
                kept = {one: about.get(one) for one in ("id", "file_size", "file_sha256")}
                kept["end_time"] = end.isoformat()
                if await self._file(kind, kept):
                    done[name] = kept["end_time"]
                    failures = 0
                else:
                    missing[name] = kept
                    failures += 1
                after = max(after or end, end)
                # The vendor counts in millionths of a second. Less would be another place.
                state["after"] = after.isoformat()
                oldest = after - _OVERLAP - timedelta(minutes=1)
                for old in [one for one, at in done.items() if datetime.fromisoformat(at) < oldest]:
                    del done[old]
                await self._save()
                if failures == _MOST_FAILURES:
                    raise RecordsError("Several files in a row could not be read.")
            if page.get("has_more") is not True:
                break
            last = _moment(page.get("last_end_time"))
            if last is None or last <= place:
                raise RecordsError("The vendor does not say where the next page is.")
            # Two files can end at the same moment, one on each side of the page.
            nearly = last - timedelta(seconds=1)
            place = nearly if nearly > place else last
        # So that the next run can tell how long nobody looked, also when there was no file.
        state["looked"] = write_time(self._now)
        await self._save()

    def _look_for_gap(self, state: dict[str, Any], after: datetime | None) -> None:
        """Say when Pharos did not look for longer than the vendor keeps its files."""
        looked = _moment(state.get("looked")) or after
        if looked and self._now - looked > _KEPT:
            state["gap"] = {
                "from": write_time(looked),
                "to": write_time(self._now - _KEPT),
                "told": write_time(self._now),
            }
        gap = state.get("gap")
        if gap and self._now - (_moment(gap["told"]) or self._oldest) > _TELL:
            del state["gap"]
        elif gap:
            text = f"Records from {gap['from'][:10]} to {gap['to'][:10]} are lost"
            self._gaps.append(f"{text}, because the vendor keeps them for 30 days")

    async def _file(self, kind: str, about: dict[str, Any]) -> bool:
        """Read one file, and say whether it is done. A problem of the queue ends the run."""
        if self._worker._stop.is_set():
            raise StoppedError
        before, missed = self._new, {"lost": 0, "unread": 0, "unchecked": 0}
        try:
            await self._tell(kind, await self._files.download(about), missed)
        except TooLargeError:
            missed["unread"] += 1
        except (StoppedError, QueueError):
            raise
        except Exception as problem:  # noqa: BLE001 - one file must not hold up all others
            status = problem.status if isinstance(problem, RecordsRefusedError) else None
            if status not in (HTTPStatus.NOT_FOUND, HTTPStatus.GONE):
                # Its text could be private.
                _log.warning("%s: a file waits: %s", self._tenant_id, type(problem).__name__)
                self._new = before
                return False
            missed["lost"] += 1
        if any(missed.values()):
            kept = self._state(kind).setdefault("missed", {})
            kept |= {name: kept.get(name, 0) + count for name, count in missed.items()}
            kept["at"] = self._now.isoformat()
        return True

    async def _tell(self, kind: str, data: bytes, missed: dict[str, int]) -> None:
        """Send everything in a file on, one conversation after the other."""
        groups: dict[tuple[str, str, str], list[_Record]] = {}
        for record in self._read(kind, data):
            if record is None:
                missed["unread"] += 1
            else:
                name = (record.account, record.session, record.surface)
                groups.setdefault(name, []).append(record)
        oldest = max(
            _moment(self._state(kind)["oldest"]) or self._oldest,
            self._now - timedelta(days=self.kept),
        )
        for (account, session, surface), found in groups.items():
            if self._worker._stop.is_set():
                raise StoppedError
            found.sort(key=lambda one: one.at)
            email = next((one.email for one in found if one.email), "")
            known = await self._person(account, email, found[-1].at)
            if known is None:
                continue
            person, erased = known
            told = _LogConversation(self, {"id": session, "surface": surface}, person, None)
            calls = _OpenCalls()
            for one in found:
                in_time = oldest <= one.at <= self._now + timedelta(days=1)
                if in_time and not (erased and one.at <= erased):
                    await told.add(calls.join(one))
            await told.finish()
            missed["unread"] += told.refused
            missed["unchecked"] += told.unchecked

    def _read(self, kind: str, data: bytes) -> "Iterator[_Record | None]":
        """Return the records that are about what somebody or an agent did, and None for each
        one that cannot be read."""
        read: Callable[[dict[str, Any], _Record], dict[str, Any] | None] = _READERS[kind]
        for line in data.split(b"\n"):
            if not line.strip():
                continue
            try:
                value = json.loads(line)
                if value["principal"]["id"] != self._source.workspace or value["type"] != kind:
                    raise ValueError  # noqa: TRY301
                record = _Record(value)
                message = read(value, record)
                _encode(message)  # one that is too deep cannot be sent
            except (ValueError, KeyError, TypeError, AttributeError, RecursionError):
                yield None
                continue
            if message is not None:
                record.message = message
                yield record


class _LogConversation(_Conversation):
    """The detectors look at each text, so less goes at once."""

    most = 100

    def _place(self, moment: int, value: dict[str, Any]) -> int:
        # The records of one moment can come in any order, and in several files.
        return int(hashlib.sha256(str(value.get("event_id")).encode()).hexdigest(), 16) % 1000


class _Record:
    """One line of a file: who, when, where, and then the message for pharos-decision."""

    def __init__(self, value: dict[str, Any]) -> None:
        self.id = _text(value["event_id"])
        at = _moment(value["timestamp"])
        if not self.id or at is None:
            raise ValueError
        self.at: datetime = at
        actor = value.get("actor") or {}
        if actor.get("type") == "AGENT":  # it works for somebody
            actor = (actor.get("agent_runtime") or {}).get("delegator") or {}
        person = actor.get("type") == "ACCOUNT_USER"
        self.account = _text(actor.get("user_id")) if person else ""
        self.email = _text(actor.get("user_email")) if self.account else ""
        self.session, self.surface = "", _CHAT
        self.message: dict[str, Any] = {}
        self.app = ""  # of a request or an answer without an ID that joins them
        self.answers = False

    def belongs_to(self, session: Any, surface: str) -> None:
        """Say where this was. What is in no conversation is joined by person and day."""
        self.surface = surface
        self.session = _text(session)
        if not self.session:
            who = hashlib.sha256(self.account.encode()).hexdigest()[:12]
            self.session = f"no conversation, {self.at:%Y-%m-%d}, {who}"

    def says(self, role: str, content: list[dict[str, Any]], **more: Any) -> dict[str, Any]:
        """Return the message."""
        made = {"id": self.id, "role": role, "created_at": write_time(self.at)}
        return made | {"content": content} | more


class _OpenCalls:
    """Joins the request to an app with its answer. The vendor gives them no common ID, so an
    answer belongs to the oldest open request to the same app in this conversation."""

    def __init__(self) -> None:
        self._open: dict[str, list[str]] = {}

    def join(self, record: _Record) -> dict[str, Any]:
        """Return the message, with the ID of the request when it is an answer."""
        if record.app:
            waiting = self._open.setdefault(record.app, [])
            if record.answers and waiting:
                record.message["content"][0]["tool_use_id"] = waiting.pop(0)
            elif not record.answers and len(waiting) < _OPEN_CALLS:
                waiting.append(record.id)
        return record.message


def _of(server: str) -> dict[str, str]:
    """Say whose tool it is. The vendor gives a name, and a name proves nothing (D-079)."""
    return {"type": "third_party", "toolset_name": server}


def _input(value: Any) -> dict[str, Any]:
    """Return the input of a tool. Some are a text with JSON."""
    if isinstance(value, str):
        try:
            value = json.loads(value)
        except (ValueError, RecursionError):
            pass
    if value is None:
        return {}
    return value if isinstance(value, dict) else {"value": value}


def _call(name: Any, server: str, call_id: str, given: Any) -> dict[str, Any]:
    about = {"type": "tool_use", "id": call_id, "name": _text(name) or "unknown"}
    return about | {"input": _input(given), "tool_info": _of(server)}


def _answer(
    name: Any, server: str, call_id: str, text: str, is_error: bool | None
) -> dict[str, Any]:
    about = {"type": "tool_result", "tool_use_id": call_id, "name": _text(name) or "unknown"}
    return about | {"content": text, "is_error": is_error, "tool_info": _of(server)}


def _chat(value: dict[str, Any], record: _Record) -> dict[str, Any] | None:
    """Read a message of a person, or the tools that the model used for its answer."""
    conversation, message = value["conversation"], value["message"]
    surface = _WORK if conversation.get("mode") == "work" else _CHAT
    record.belongs_to(conversation["id"], surface)
    # The same message comes again when something about it changes, with the same time.
    record.at = _moment(message.get("created_at")) or record.at
    name = _text(message["id"])
    if not name:
        raise ValueError
    author = message["author"]
    if author["type"] == "assistant":
        record.id = name
        used = [one for one in author.get("tools_used") or () if isinstance(one, str)]
        calls = [_call(one, _CHAT, f"{name}/{place}", None) for place, one in enumerate(used)]
        return record.says("assistant", calls) if calls else None
    # Nobody knows the kinds that will come later, so they are looked at like a person's text.
    content = message.get("content") or {}
    blocks: list[dict[str, Any]] = []
    match content.get("type"):
        case "text" | "user_instructions":
            if content.get("value"):
                blocks.append({"type": "text", "text": str(content["value"])})
        case "quotation":
            quote = {"file_name": _text(content.get("file_name")) or "unknown"}
            blocks.append({"type": "attachment", "text": content.get("quote") or ""} | quote)
        case None:
            pass
        case _:
            blocks.append(content)
    files = [
        {"filename": _text(file.get("name"))}
        for file in message.get("files") or ()
        if file.get("name")
    ]
    if not blocks and not files:
        return None
    # A changed text is something new. The same text again is the same event.
    whole = json.dumps([blocks, files], sort_keys=True).encode()
    record.id = f"{name}/{hashlib.sha256(whole).hexdigest()[:16]}"
    return record.says("user", blocks, files=files)


def _app(value: dict[str, Any], record: _Record) -> dict[str, Any]:
    """Read what was sent to an app, or what came back."""
    name = _text(value.get("app_name")) or _text(value.get("app_id")) or "unknown"
    record.belongs_to(value.get("conversation_id"), _CHAT)
    record.app = _text(value.get("app_id")) or name
    if value["log_type"] == "request":
        call = _call(name, name, record.id, value.get("input"))
        return record.says("assistant", [call])
    if value["log_type"] != "response":
        raise ValueError
    record.answers = True
    text = json.dumps(value.get("output") or [], ensure_ascii=False)
    return record.says("user", [_answer(name, name, record.id, text, None)])


def _codex(value: dict[str, Any], record: _Record) -> dict[str, Any] | None:
    """Read what Codex did. Most kinds are about its settings and not about an action."""
    kind, about = value["event_type"], value.get("event_details") or {}
    record.belongs_to(about.get("session_id"), _CODEX)
    call_id = _text(about.get("tool_call_id")) or _text(about.get("call_id")) or record.id
    tool, server = about.get("tool_name") or about.get("name"), "codex"
    if kind == "PROMPT_SENT":
        text = about.get("prompt_text")
        return record.says("user", [{"type": "text", "text": str(text)}]) if text else None
    if kind in ("TOOL_CALL_COMPLETED", "TOOL_CALL_FAILED"):
        call = _call(tool, server, call_id, about.get("tool_input"))
        failed = kind == "TOOL_CALL_FAILED"
        return record.says("assistant", [call, _answer(tool, server, call_id, "", failed)])
    if kind == "APP_MCP_CALL":
        return record.says("assistant", [_call(tool, server, call_id, about.get("arguments"))])
    if kind == "APP_MCP_RESULT":
        text = about.get("result_preview") or about.get("error_message") or ""
        failed = True if about.get("error_code") else None
        return record.says("user", [_answer(tool, server, call_id, str(text), failed)])
    return None


_READERS = {"CONVERSATION_MESSAGE": _chat, "APP_LOG": _app, "CODEX_LOG": _codex}
