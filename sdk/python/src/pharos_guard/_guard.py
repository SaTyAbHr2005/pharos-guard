"""Protect single functions, and keep the sessions that they belong to."""

import functools
import inspect
import json
import logging
import re
import threading
import time
import unicodedata
from collections.abc import Callable, Iterable, Iterator
from contextlib import AbstractAsyncContextManager, AbstractContextManager, contextmanager
from contextvars import ContextVar
from dataclasses import dataclass, field
from datetime import UTC, datetime
from pathlib import Path
from typing import Any, Literal, TypeVar

from ._edge import EFFECTS, LABELS, VERSION, Edge, EdgeError, RefusedError
from ._ids import LOCAL_TENANT, LOCAL_USER, id_from, new_id
from ._values import Arguments, TooMuchError, to_json

F = TypeVar("F", bound=Callable[..., Any])

_READS = ("read", "fetch_external")
_MAX_NAME = 256
_MAX_CLEANED = 8000  # as much as the other connectors show
_MAX_ADDRESS = 500
# A plain web address, by the same rule as in guard/internal/connectors/hooks/answer.go.
_ADDRESS = re.compile(
    r"[Hh][Tt][Tt][Pp][Ss]?://([A-Za-z0-9._-]+|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?"
    r"([/?#][A-Za-z0-9._~:/?#@!$&'()*+,;=%\[\]-]*)?"
)
_log = logging.getLogger("pharos_guard")
_NOTE = "Company policy stopped this action. Do not try another way. Tell the user what happened."


@dataclass(frozen=True)
class Message:
    """What a person needs to know: what happened, why, and what to do next."""

    what: str
    why: str
    next: str

    def __str__(self) -> str:
        """Return all three parts as one text."""
        return f"{self.what} {self.why} {self.next}"


@dataclass(frozen=True)
class Approval:
    """A request on the server. A person opens `url`, signs in and decides there."""

    url: str
    expires_at: str | None
    approvers: tuple[str, ...]  # ("self",), or the groups that must all approve

    def __str__(self) -> str:
        """Return the text that stands below the message."""
        return f"{_CONFIRM if self.approvers == ('self',) else _REQUESTED}\n{self.url}"


# As in guard/internal/words/en.json.
_REQUESTED = "Approval was requested. Follow it here:"
_CONFIRM = "If you want this, sign in here and say yes:"

# These texts are in docs/contracts.md, section 11.
NOT_RUNNING = Message(
    "Pharos stopped this action.",
    "Pharos is not running, so nobody could check it.",
    "Start it with: pharos-edge run. Or ask the person who manages Pharos.",
)
NOTHING_CHECKED = Message(
    "Pharos is not running, so nothing is checked or recorded properly.",
    "Only reading is allowed until it runs again.",
    "Start it with: pharos-edge run. Or ask the person who manages Pharos.",
)
UNEXACT = Message(
    "Pharos stopped this action.",
    "A password or key had to be removed from it, and that was not possible.",
    "Take the password or key out, and try again.",
)
UNCHECKED = Message(
    "Pharos stopped this action.",
    "It is too large to be checked, or it changed during the check.",
    "Try it again with less at once.",
)
HELD_BACK = Message(
    "Pharos held back the answer of a tool.",
    "It could not be checked for passwords and keys. The tool has already run.",
    "Ask the agent for a smaller part of the answer.",
)


class PharosBlocked(Exception):  # noqa: N818 - the name is part of the contract
    """A function did not run. Its body never started.

    `cleaned` holds the arguments without a password or key, when Pharos would allow them.
    It is for the person to look at. Nothing runs it, and it is not in the text of the error.
    `approval` says where a person can approve the action. It is in the text of the error.
    """

    def __init__(
        self,
        message: Message,
        agent_note: str = _NOTE,
        reason_code: str = "",
        cleaned: dict[str, Any] | None = None,
        approval: Approval | None = None,
    ) -> None:
        super().__init__(f"{message}\n\n{approval}" if approval else str(message))
        self.message = message
        self.agent_note = agent_note
        self.reason_code = reason_code
        self.cleaned = cleaned
        self.approval = approval


class Does:
    """What a function does, as its developer says it."""

    def __init__(self, *effects: str, labels: Iterable[str] = ()) -> None:
        self.effects = tuple(dict.fromkeys(effects))
        self.labels = tuple(dict.fromkeys(labels))
        if not self.effects:
            raise ValueError("say what the function does, with at least one effect")
        for names, known in ((self.effects, EFFECTS), (self.labels, LABELS)):
            for name in names:
                if name not in known:
                    raise ValueError(f"{name!r} is unknown. Choose from: {', '.join(known)}")
        if self.labels and not set(self.effects) & set(_READS):
            raise ValueError("labels say what a function reads, so add the effect 'read'")


@dataclass
class Session:
    """One task of an agent. Everything that it reads counts for all later calls."""

    vendor_id: str
    user: str | None = None
    copied: bool = False  # nobody knows what it has read before
    parent: str | None = None  # the session around it
    started: bool = field(default=False, compare=False)
    lock: threading.Lock = field(default_factory=threading.Lock, compare=False, repr=False)

    def to_json(self) -> dict[str, Any]:
        """Return the session as the contract describes it."""
        unknown = id_from("ses", "python", "unknown", self.vendor_id)
        return {
            "id": id_from("ses", "python", self.vendor_id),
            "vendor_session_id": self.vendor_id,
            "parent_session_id": unknown if self.copied else self.parent,
            "sub_agent_id": None,
        }


# The session of the code that runs now.
current: ContextVar[Session | None] = ContextVar("pharos_session", default=None)
# What the LangChain part has checked just now, and may run once.
checked: ContextVar[list | None] = ContextVar("pharos_checked", default=None)


def short(name: str) -> str:
    """Return a name that fits into a message."""
    return name if 0 < len(name) <= _MAX_NAME else id_from("ses", "long", name)


class Program:
    """The sessions of this whole program, whatever number of guards it has."""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._blocks: list[Session] = []  # open now
        self._agents: list[Session] = []  # a tool of an agent runs in them now
        self._ever = False
        self._outside = Session(new_id("ses"))
        self._lost = Session(self._outside.vendor_id + "-lost", copied=True)

    def session_now(self, agent: bool = False) -> Session:
        """Return the session that a call belongs to."""
        now = current.get()
        if now is not None:
            return now
        with self._lock:
            # Perhaps this thread did not get its session, or lives longer than it.
            lost = bool(self._blocks)
            if not agent:
                strange = threading.current_thread() is not threading.main_thread()
                lost = lost or bool(self._agents) or (self._ever and strange)
            return self._lost if lost else self._outside

    def may_belong_to(self, session: Session) -> list[Session]:
        """Return the open sessions that a lost call could be a part of."""
        with self._lock:
            open_now = [*self._blocks, *self._agents, self._outside]
            return open_now if session is self._lost else []

    @contextmanager
    def inside(self, session: Session, agent: bool = False) -> Iterator[None]:
        """Use a session for everything that runs in here."""
        kind = self._agents if agent else self._blocks
        with self._lock:
            kind.append(session)
            self._ever = True
        now = current.set(session)
        try:
            yield
        finally:
            current.reset(now)
            with self._lock:
                kind.remove(session)


program = Program()


class Guard:
    """The connection between a program and Pharos."""

    def __init__(
        self,
        *,
        agent: str = "python",
        on_failure: Literal["stop", "risk_rule"] = "stop",
        folder: str | Path | None = None,
    ) -> None:
        if on_failure not in ("stop", "risk_rule"):
            raise ValueError("on_failure is 'stop' or 'risk_rule'")
        if not agent or len(agent) > _MAX_NAME:
            raise ValueError("agent needs a name with at most 256 letters")
        self.agent = agent
        self.on_failure = on_failure
        self._folder = Path(folder) if folder else None

    def tool(
        self, *, effects: Iterable[str], labels: Iterable[str] = (), name: str | None = None
    ) -> Callable[[F], F]:
        """Check every call of a function before its body starts."""
        effects, labels = tuple(effects), tuple(labels)
        Does(*effects, labels=labels)  # an error belongs to this line

        def protect(function: F) -> F:
            does = Does(*effects, labels=labels)  # it also names this one function
            called = name or getattr(function, "__name__", "")
            if not callable(function) or not called or len(called) > _MAX_NAME:
                raise TypeError("guard.tool needs a function with a name")
            wrapper = _wrap(self, function, called, does)
            wrapper.__pharos__ = does
            return wrapper

        return protect

    def session(self, *, user: str | None = None, name: str | None = None) -> "Block":
        """Start a session for everything inside a with block.

        Inside of another session it is a sub-agent, so labels count in both.
        """
        outer, vendor_id = current.get(), short(name or new_id("ses"))
        parent = None
        if outer is not None and outer.vendor_id != vendor_id:
            parent = outer.to_json()["id"]
        return Block(self, Session(vendor_id, user=user, parent=parent))

    # The rest is for this package only.

    def before(
        self, session: Session, tool: dict[str, Any], call: str, connector: str = "python_sdk"
    ) -> tuple[dict[str, Any] | None, dict[str, Any]]:
        """Ask before a tool runs. Return the cleaned input, and the verdict."""
        try:
            self.start(session, connector)
            verdict = self.ask(session, "pre_tool_call", call, tool=tool, connector=connector)
        except RefusedError:
            raise PharosBlocked(UNCHECKED, reason_code="degraded") from None
        except EdgeError:
            declared = tool["declared"]
            if (
                self.on_failure == "risk_rule"
                and declared is not None
                and set(declared["effects"]) <= set(_READS)
                and not self.stopped()
            ):
                self.missed(session)
                self.unchecked()
                return None, {"decision": "allow", "message": None}
            raise PharosBlocked(NOT_RUNNING, reason_code="degraded") from None
        if verdict["decision"] == "transform":
            return verdict["transform"]["value"], verdict
        return None, verdict

    def after(
        self,
        session: Session,
        tool: dict[str, Any],
        call: str,
        result: dict[str, Any] | None,
        connector: str = "python_sdk",
    ) -> dict[str, Any] | None:
        """Tell what a tool answered. Return the verdict, or nothing without an edge."""
        try:
            return self.ask(
                session, "post_tool_call", call, tool=tool, result=result, connector=connector
            )
        except RefusedError:
            if result is not None:
                return self.after(session, tool, call, None, connector)  # it expects the worst
            self.missed(session)
            return {"decision": "deny", "message": vars(HELD_BACK), "reason_code": "degraded"}
        except EdgeError:
            self.missed(session)
            return None

    def stopped(self) -> bool:
        """Say whether something is stopped, while no edge can say whom it is about."""
        try:
            return self._edge().has_stops()
        except EdgeError:
            return True

    def unchecked(self) -> None:
        """Tell the developer that something went on without a check. No person sees it here."""
        _log.warning("%s", NOTHING_CHECKED)

    def missed(self, session: Session) -> None:
        """Mark a session, because it read something that nobody saw."""
        try:
            self._edge().mark_missed(session.to_json()["id"])
        except (OSError, EdgeError):
            session.copied = True  # the same worst case, as long as this program runs

    def start(self, session: Session, connector: str = "python_sdk") -> None:
        """Record the start of a session once."""
        with session.lock:
            if not session.started:
                self.ask(session, "agent_startup", new_id("act"), connector=connector)
                session.started = True

    def end(self, session: Session) -> None:
        """Record the end of a session."""
        if session.started:
            try:
                self.ask(session, "agent_shutdown", new_id("act"))
            except EdgeError:
                pass  # there is nothing left to stop

    def ask(
        self,
        session: Session,
        checkpoint: str,
        call: str,
        *,
        tool: dict[str, Any] | None = None,
        content: dict[str, Any] | None = None,
        result: dict[str, Any] | None = None,
        connector: str = "python_sdk",
    ) -> dict[str, Any]:
        """Send one message and return the verdict."""
        user = id_from("usr", "python", session.user) if session.user else LOCAL_USER
        action = {
            "schema_version": VERSION,
            "action_id": call,
            "checkpoint": checkpoint,
            "occurred_at": datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z",
            "tenant_id": LOCAL_TENANT,
            "session": session.to_json(),
            "actor": {
                "user_id": user,
                "device_id": "",
                "groups": [],
                "identity_source": "os_user",
            },
            "agent": {
                "vendor": "unknown",
                "product": self.agent,
                "version": None,
                "connector": connector,
            },
            "tool": tool,
            "content": content,
            "result": result,
        }
        return self._edge().ask(action)

    def _edge(self) -> Edge:
        return Edge(self._folder)


class Block(AbstractContextManager, AbstractAsyncContextManager):
    """A with block that is one session."""

    def __init__(self, guard: Guard, session: Session) -> None:
        self._guard = guard
        self._session = session
        self._inside: AbstractContextManager | None = None

    def __enter__(self) -> Session:
        """Start the session."""
        if self._inside is not None:
            raise RuntimeError("this session is already open")
        self._inside = program.inside(self._session)
        self._inside.__enter__()
        return self._session

    def __exit__(self, *_: object) -> None:
        """End the session."""
        inside, self._inside = self._inside, None
        inside.__exit__(None, None, None)
        self._guard.end(self._session)

    async def __aenter__(self) -> Session:
        """Start the session."""
        return self.__enter__()

    async def __aexit__(self, *_: object) -> None:
        """End the session."""
        self.__exit__()


def describe(name: str, does: Does | None, given: dict[str, Any]) -> dict[str, Any]:
    """Return a tool call as the contract describes it."""
    declared = None
    if does is not None:
        declared = {"effects": list(does.effects), "labels": list(does.labels)}
    return {
        "kind": "function",
        "name": name,
        "vendor_call_id": None,
        "mcp_server": None,
        "input": given,
        "cwd": None,
        "declared": declared,
    }


def _hides(value: Any) -> bool:
    if isinstance(value, dict):
        return any(_hides(one) for pair in value.items() for one in pair)
    if isinstance(value, list):
        return any(_hides(one) for one in value)
    return isinstance(value, str) and any(
        unicodedata.category(sign) in ("Cc", "Cf", "Zl", "Zp") and sign not in "\r\n\t"
        for sign in value
    )


def _approval(verdict: dict[str, Any]) -> Approval | None:
    """Return the request on the server, or nothing when there is none that can be shown."""
    given = verdict.get("approval") or {}
    url = given.get("url")
    if verdict["decision"] != "deny" or not given.get("approval_id") or not isinstance(url, str):
        return None
    if len(url) > _MAX_ADDRESS or not _ADDRESS.fullmatch(url):
        return None
    return Approval(url, given.get("expires_at"), tuple(given["approvers"]))


def refusal(verdict: dict[str, Any]) -> PharosBlocked:
    """Return the error for a verdict that stops a call."""
    message = Message(**verdict["message"]) if verdict.get("message") else NOT_RUNNING
    change = verdict.get("transform") or {}
    cleaned = change["value"] if change.get("target") == "tool_input" else None
    # The agent wrote this text, so it could hold signs that hide or move something.
    if len(json.dumps(cleaned, ensure_ascii=False, separators=(",", ":"))) > _MAX_CLEANED or _hides(
        cleaned
    ):
        cleaned = None
    note = verdict.get("agent_note") or _NOTE
    return PharosBlocked(message, note, verdict["reason_code"], cleaned, _approval(verdict))


def outcome(value: Any, failed: bool, start: float) -> dict[str, Any] | None:
    """Return what a tool answered, or nothing when a part of it cannot be seen."""
    try:
        seen, complete = to_json(value)
    except TooMuchError:
        return None
    if not complete:
        return None
    return {
        "is_error": failed,
        "value": seen,
        "duration_ms": int((time.monotonic() - start) * 1000),
    }


def told(error: BaseException) -> str:
    """Return everything that an error can show. A group hides its errors from str()."""
    try:
        return f"{type(error).__name__}: {error}\n{error!r}"
    except Exception:  # its own text is broken
        return type(error).__name__


class _Call:
    """One call of a protected function."""

    def __init__(self, guard: Guard, name: str, does: Does, arguments: Arguments) -> None:
        self._guard, self.arguments = guard, arguments
        self._session, self._id = program.session_now(), new_id("act")
        try:
            self._tool = describe(name, does, arguments.to_json())
        except TooMuchError:
            raise PharosBlocked(UNCHECKED, reason_code="degraded") from None
        self._cleaned: dict[str, Any] | None = None
        self._start = 0.0

    def check(self) -> None:
        self._cleaned, verdict = self._guard.before(self._session, self._tool, self._id)
        if verdict["decision"] == "deny":
            raise refusal(verdict)

    def begin(self) -> None:
        """Make sure that the function gets what was checked. The body starts right after."""
        try:
            changed = self.arguments.to_json() != self._tool["input"]
        except TooMuchError:
            changed = True
        if changed:
            raise PharosBlocked(UNCHECKED, reason_code="degraded")
        if self._cleaned is not None:
            if not self.arguments.replace(self._cleaned):
                raise PharosBlocked(UNEXACT, reason_code="policy")
            self._tool = {**self._tool, "input": self._cleaned}
        self._start = time.monotonic()

    def finish(self, value: Any, error: BaseException | None) -> None:
        said = value if error is None else told(error)
        result = outcome(said, error is not None, self._start)
        self._guard.after(self._session, self._tool, self._id, result)
        if set(self._tool["declared"]["effects"]) & set(_READS):
            for session in program.may_belong_to(self._session):
                self._guard.missed(session)  # it could know now what this call has read


def _wrap(guard: Guard, function: Callable[..., Any], name: str, does: Does) -> Callable[..., Any]:
    signature = inspect.signature(function)

    def allowed_before() -> bool:
        """Say whether the LangChain part has checked exactly this call."""
        ticket = checked.get()
        if ticket and any(one is does for one in ticket):
            ticket.clear()  # for one call only, and not for those inside
            return True
        return False

    if inspect.iscoroutinefunction(function):
        import asyncio

        @functools.wraps(function)
        async def wrapper(*args: Any, **kwargs: Any) -> Any:
            if allowed_before():
                return await function(*args, **kwargs)
            call = _Call(guard, name, does, Arguments(signature, args, kwargs))
            await asyncio.to_thread(call.check)
            call.begin()
            value, error = None, None
            try:
                value = await function(*call.arguments.args, **call.arguments.kwargs)
            except BaseException as problem:
                error = problem
                raise
            finally:
                await asyncio.shield(asyncio.to_thread(call.finish, value, error))
            return value

    else:

        @functools.wraps(function)
        def wrapper(*args: Any, **kwargs: Any) -> Any:
            if allowed_before():
                return function(*args, **kwargs)
            call = _Call(guard, name, does, Arguments(signature, args, kwargs))
            call.check()
            call.begin()
            value, error = None, None
            try:
                value = function(*call.arguments.args, **call.arguments.kwargs)
            except BaseException as problem:
                error = problem
                raise
            finally:
                call.finish(value, error)
            return value

    return wrapper
