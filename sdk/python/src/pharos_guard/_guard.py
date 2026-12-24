"""Protect single functions, and keep the sessions that they belong to."""

import functools
import inspect
import json
import threading
import time
from collections.abc import Callable, Iterable, Iterator
from contextlib import AbstractAsyncContextManager, AbstractContextManager
from contextvars import ContextVar, Token
from dataclasses import dataclass, field
from datetime import UTC, datetime
from pathlib import Path
from typing import Any, Literal, TypeVar

from ._edge import EFFECTS, LABELS, VERSION, Edge, EdgeError
from ._ids import LOCAL_TENANT, LOCAL_USER, id_from, new_id
from ._values import Arguments, to_json

F = TypeVar("F", bound=Callable[..., Any])

_READS = ("read", "fetch_external")
_MAX_NAME = 256
_MAX_RESULT = 1_000_000  # letters, so that the whole message stays below 1 MiB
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


# These texts are in docs/contracts.md, section 11.
NOT_RUNNING = Message(
    "Pharos stopped this action.",
    "Pharos is not running, so nobody could check it.",
    "Start it with: pharos-edge run. Or ask the person who manages Pharos.",
)
UNEXACT = Message(
    "Pharos stopped this action.",
    "A password or key had to be removed from it, and that was not possible.",
    "Take the password or key out, and try again.",
)
HELD_BACK = Message(
    "Pharos held back the answer of a tool.",
    "It could not be checked for passwords and keys. The tool has already run.",
    "Ask the agent for a smaller part of the answer.",
)


class PharosBlocked(Exception):  # noqa: N818 - the name is part of the contract
    """A function did not run. Its body never started."""

    def __init__(self, message: Message, agent_note: str = _NOTE, reason_code: str = "") -> None:
        super().__init__(str(message))
        self.message = message
        self.agent_note = agent_note
        self.reason_code = reason_code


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
    connector: str = "python_sdk"
    user: str | None = None
    copied: bool = False  # nobody knows what it has read before
    started: bool = field(default=False, compare=False)
    lock: threading.Lock = field(default_factory=threading.Lock, compare=False, repr=False)

    def to_json(self) -> dict[str, Any]:
        """Return the session as the contract describes it."""
        parent = id_from("ses", self.connector, "unknown", self.vendor_id) if self.copied else None
        return {
            "id": id_from("ses", self.connector, self.vendor_id),
            "vendor_session_id": self.vendor_id,
            "parent_session_id": parent,
            "sub_agent_id": None,
        }


# The session of the code that runs now.
current: ContextVar[Session | None] = ContextVar("pharos_session", default=None)
# The function that the LangChain part has checked just now, and that may run once.
checked: ContextVar[list | None] = ContextVar("pharos_checked", default=None)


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
        self._program = new_id("ses")  # names the session outside of every block
        self._outside: dict[bool, Session] = {}
        self._open = 0
        self._lock = threading.Lock()

    def tool(
        self, *, effects: Iterable[str], labels: Iterable[str] = (), name: str | None = None
    ) -> Callable[[F], F]:
        """Check every call of a function before its body starts."""
        does = Does(*effects, labels=labels)

        def protect(function: F) -> F:
            called = name or getattr(function, "__name__", "")
            if not callable(function) or not called or len(called) > _MAX_NAME:
                raise TypeError("guard.tool needs a function with a name")
            wrapper = _wrap(self, function, called, does)
            wrapper.__pharos__ = does
            return wrapper

        return protect

    def session(self, *, user: str | None = None, name: str | None = None) -> "Block":
        """Start a session for everything inside a with block."""
        return Block(self, Session(name or new_id("ses"), user=user))

    # The rest is for this package only.

    def session_now(self) -> Session:
        """Return the session that a call belongs to."""
        now = current.get()
        if now is not None:
            return now
        with self._lock:
            lost = self._open > 0  # perhaps this thread did not get its session
            if lost not in self._outside:
                suffix = "-lost" if lost else ""
                self._outside[lost] = Session(self._program + suffix, copied=lost)
            return self._outside[lost]

    def before(
        self, session: Session, tool: dict[str, Any], call: str, connector: str | None = None
    ) -> tuple[dict[str, Any] | None, dict[str, Any]]:
        """Ask before a tool runs. Return the cleaned input, and the verdict."""
        try:
            self.start(session, connector)
            verdict = self.ask(session, "pre_tool_call", call, tool=tool, connector=connector)
        except EdgeError:
            declared = tool["declared"]
            if (
                self.on_failure == "risk_rule"
                and declared is not None
                and set(declared["effects"]) <= set(_READS)
            ):
                self.missed(session)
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
        connector: str | None = None,
    ) -> dict[str, Any] | None:
        """Tell what a tool answered. Return the verdict, or nothing without an edge."""
        if result is not None and len(json.dumps(result)) > _MAX_RESULT:
            result = None  # the edge then expects the worst
        try:
            return self.ask(
                session, "post_tool_call", call, tool=tool, result=result, connector=connector
            )
        except EdgeError:
            self.missed(session)
            return None

    def missed(self, session: Session) -> None:
        """Mark a session, because it read something that nobody saw."""
        try:
            self._edge().mark_missed(session.to_json()["id"])
        except (OSError, EdgeError):
            session.copied = True  # the same worst case, as long as this program runs

    def start(self, session: Session, connector: str | None = None) -> None:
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
        connector: str | None = None,
    ) -> dict[str, Any]:
        """Send one message and return the verdict."""
        user = id_from("usr", session.connector, session.user) if session.user else LOCAL_USER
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
                "connector": connector or session.connector,
            },
            "tool": tool,
            "content": content,
            "result": result,
        }
        return self._edge().ask(action)

    def _edge(self) -> Edge:
        return Edge(self._folder)

    def _opened(self, change: int) -> None:
        with self._lock:
            self._open += change


class Block(AbstractContextManager, AbstractAsyncContextManager):
    """A with block that is one session."""

    def __init__(self, guard: Guard, session: Session) -> None:
        self._guard = guard
        self._session = session
        self._token: Token | None = None

    def __enter__(self) -> Session:
        """Start the session."""
        if self._token is not None:
            raise RuntimeError("this session is already open")
        self._token = current.set(self._session)
        self._guard._opened(1)
        return self._session

    def __exit__(self, *_: object) -> None:
        """End the session."""
        self._guard._opened(-1)
        current.reset(self._token)
        self._token = None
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


def refusal(verdict: dict[str, Any]) -> PharosBlocked:
    """Return the error for a verdict that stops a call."""
    message = Message(**verdict["message"]) if verdict.get("message") else NOT_RUNNING
    return PharosBlocked(message, verdict.get("agent_note") or _NOTE, verdict["reason_code"])


def outcome(value: Any, error: BaseException | None, start: float) -> dict[str, Any]:
    """Return what a tool answered, as the contract describes it."""
    if error is not None:
        value = f"{type(error).__name__}: {error}"
    return {
        "is_error": error is not None,
        "value": to_json(value),
        "duration_ms": int((time.monotonic() - start) * 1000),
    }


class _Call:
    """One call of a protected function."""

    def __init__(self, guard: Guard, name: str, does: Does, arguments: Arguments) -> None:
        self._guard, self._arguments = guard, arguments
        self._session, self._id = guard.session_now(), new_id("act")
        self._tool = describe(name, does, arguments.to_json())
        self._start = 0.0

    def check(self) -> None:
        cleaned, verdict = self._guard.before(self._session, self._tool, self._id)
        if verdict["decision"] == "deny":
            raise refusal(verdict)
        if cleaned is not None:
            if not self._arguments.replace(cleaned):
                raise PharosBlocked(UNEXACT, reason_code="policy")
            self._tool = {**self._tool, "input": cleaned}
        self._start = time.monotonic()

    def finish(self, value: Any, error: BaseException | None) -> None:
        unseen = error is None and isinstance(value, Iterator)
        result = None if unseen else outcome(value, error, self._start)
        self._guard.after(self._session, self._tool, self._id, result)


def _wrap(guard: Guard, function: Callable[..., Any], name: str, does: Does) -> Callable[..., Any]:
    signature = inspect.signature(function)

    def allowed_before() -> bool:
        """Say whether the LangChain part has checked exactly this call."""
        ticket = checked.get()
        if ticket and ticket[0] is wrapper:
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
            value, error = None, None
            try:
                value = await function(*call._arguments.args, **call._arguments.kwargs)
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
            value, error = None, None
            try:
                value = function(*call._arguments.args, **call._arguments.kwargs)
            except BaseException as problem:
                error = problem
                raise
            finally:
                call.finish(value, error)
            return value

    return wrapper
