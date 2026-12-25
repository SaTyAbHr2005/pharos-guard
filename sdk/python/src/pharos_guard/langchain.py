"""Protect a LangChain agent or a LangGraph graph. See docs/contracts.md, section 15.

It only translates. The edge decides, as for every other agent.
"""

import asyncio
import copy
import hashlib
import json
import threading
import time
from collections import OrderedDict
from collections.abc import Awaitable, Callable, Mapping
from contextlib import contextmanager
from typing import Any

from langchain.agents.middleware import AgentMiddleware, hook_config
from langchain_core.messages import AIMessage, BaseMessage, HumanMessage, ToolMessage
from langgraph.config import get_config
from langgraph.errors import GraphInterrupt, ParentCommand
from langgraph.types import Command, Send, interrupt

from . import _guard
from . import guard as default_guard
from ._edge import EdgeError, RefusedError
from ._guard import (
    HELD_BACK,
    NOT_RUNNING,
    UNCHECKED,
    Does,
    Guard,
    Message,
    PharosBlocked,
    Session,
    checked,
    current,
    describe,
    outcome,
    refusal,
    short,
    told,
)
from ._ids import id_from, new_id
from ._values import TooMuchError, to_json

__all__ = ["Does", "PharosMiddleware", "WrongOrder", "WrongSession"]

_NAME = "langchain"
_MAX_KEPT = 10_000
_NOTE = "Note from Pharos: "
# What ToolNode gives to the last middleware. Any other function belongs to
# another middleware, which could still change the call.
_LAST = {
    "ToolNode._run_one.<locals>.execute",
    "ToolNode._arun_one.<locals>.execute",
    "ToolNode._arun_one.<locals>._sync_execute",
}


class WrongOrder(RuntimeError):  # noqa: N818 - the name is part of the contract
    """Another middleware could change a call after Pharos checked it."""


class WrongSession(RuntimeError):  # noqa: N818 - the name is part of the contract
    """The conversation of an agent and the session around it are not the same."""


class PharosMiddleware(AgentMiddleware):
    """Check the messages of the person, every tool call and every answer of a tool."""

    def __init__(
        self,
        *,
        tools: Mapping[str, Does] | None = None,
        ask: bool = False,
        guard: Guard = default_guard,
    ) -> None:
        super().__init__()
        self._does = dict(tools or {})
        for name, does in self._does.items():
            if not isinstance(does, Does):
                raise TypeError(f"say what {name!r} does with Does(...)")
        self._ask = ask
        self._guard = guard
        self._sessions: OrderedDict[str, Session] = OrderedDict()
        self._allowed: OrderedDict[str, None] = OrderedDict()  # hashes of checked messages
        self._lock = threading.Lock()

    # Tool calls

    def wrap_tool_call(self, request: Any, handler: Callable[[Any], Any]) -> Any:
        """Check one call, run it when that is allowed, and check its answer."""
        call = _ToolCall(self, request, handler)
        refused = call.check()
        if refused is None:
            refused = call.confirm()
        if refused is not None:
            return refused
        answer, error = None, None
        with call.running() as allowed:
            try:
                answer = handler(allowed)
            except GraphInterrupt:
                raise  # the tool waits for a person, so it is not done
            except Exception as problem:
                error = problem
        return call.finish(answer, error)

    async def awrap_tool_call(self, request: Any, handler: Callable[[Any], Awaitable[Any]]) -> Any:
        """Do the same for an async agent."""
        call = _ToolCall(self, request, handler)
        refused = await asyncio.to_thread(call.check)
        if refused is None:
            refused = call.confirm()
        if refused is not None:
            return refused
        answer, error = None, None
        with call.running() as allowed:
            try:
                answer = await handler(allowed)
            except GraphInterrupt:
                raise
            except Exception as problem:
                error = problem
        return await asyncio.to_thread(call.finish, answer, error)

    # Messages of the person

    @hook_config(can_jump_to=["end"])
    def before_agent(self, state: Any, runtime: Any) -> dict[str, Any] | None:
        """Check what the person wrote before the model reads it."""
        return self._messages(state, self.session(get_config()))

    @hook_config(can_jump_to=["end"])
    async def abefore_agent(self, state: Any, runtime: Any) -> dict[str, Any] | None:
        """Do the same for an async agent."""
        return await asyncio.to_thread(self._messages, state, self.session(get_config()))

    def _messages(self, state: Any, session: Session) -> dict[str, Any] | None:
        messages = state["messages"] if isinstance(state, dict) else state.messages
        last = max((n for n, one in enumerate(messages) if isinstance(one, AIMessage)), default=-1)
        changed, reasons = [], []
        for number, message in enumerate(messages):
            if not isinstance(message, HumanMessage):
                continue
            text = _text(message.content)
            known = hashlib.sha256(text.encode("utf-8", "replace")).hexdigest()
            # A program can bring the whole conversation itself, with messages that nobody checked.
            if number < last and known in self._allowed:
                continue
            said, cleaned = self._message(session, message, text, known)
            if said is None:
                continue
            if number > last or cleaned is None:
                reasons.append(str(said))
            # The model must not read it in the next turn either.
            others = [] if isinstance(message.content, str) else _others(message.content)
            stays = cleaned or "[A message that Pharos stopped]"
            content = [*others, {"type": "text", "text": stays}] if others else stays
            changed.append(HumanMessage(content=content, id=message.id))
        if reasons:
            return {"messages": [*changed, AIMessage(" ".join(reasons))], "jump_to": "end"}
        return {"messages": changed} if changed else None

    def _message(
        self, session: Session, message: HumanMessage, text: str, known: str
    ) -> tuple[Message | None, str | None]:
        """Return why a message is stopped, and its cleaned text if there is one."""
        action = id_from("act", _NAME, session.vendor_id, "prompt", message.id or new_id("act"))
        content = {"role": "user", "text": text, "mentions": []}
        try:
            self._guard.start(session, _NAME)
            verdict = self._guard.ask(session, "input", action, content=content, connector=_NAME)
        except RefusedError:
            return UNCHECKED, None
        except EdgeError:
            if self._guard.on_failure == "risk_rule" and not self._guard.stopped():
                self._guard.missed(session)
                self._guard.unchecked()
                return None, text
            return NOT_RUNNING, None
        if verdict["decision"] == "allow":
            with self._lock:
                self._allowed[known] = None
                if len(self._allowed) > _MAX_KEPT:
                    self._allowed.popitem(last=False)
            return None, text
        change = verdict.get("transform")
        return refusal(verdict).message, change["value"]["text"] if change else None

    def session(self, config: Mapping[str, Any]) -> Session:
        """Return the session of a conversation."""
        thread = (config.get("configurable") or {}).get("thread_id")
        if thread is None:
            return _guard.program.session_now(agent=True)
        name = short(str(thread))
        now = current.get()
        if now is not None:
            if now.vendor_id != name:
                raise WrongSession(
                    "This agent has a thread_id, but it runs inside another session. Use "
                    "guard.session(name=thread_id), or leave one of them out. No tool was run."
                )
            return now
        with self._lock:
            session = self._sessions.setdefault(name, Session(name))
            self._sessions.move_to_end(name)
            if len(self._sessions) > _MAX_KEPT:
                self._sessions.popitem(last=False)
            return session


class _ToolCall:
    """One tool call of an agent."""

    def __init__(self, pharos: PharosMiddleware, request: Any, handler: Any) -> None:
        if (
            getattr(handler, "__module__", "") != "langgraph.prebuilt.tool_node"
            or getattr(handler, "__qualname__", "") not in _LAST
        ):
            raise WrongOrder(
                "PharosMiddleware must be the last middleware in the list. No tool was run. If it "
                "is the last one, this version of LangGraph is not supported yet."
            )
        self._pharos, self._guard = pharos, pharos._guard
        self._request, self._call = request, request.tool_call
        self._session = pharos.session(getattr(request.runtime, "config", None) or {})
        self._name = self._call["name"]
        self._arguments = copy.deepcopy(self._call["args"])
        functions = [getattr(request.tool, part, None) for part in ("func", "coroutine")]
        self._ticket = [f.__pharos__ for f in functions if hasattr(f, "__pharos__")]
        does = list(self._ticket)
        if self._name in pharos._does:
            does.append(pharos._does[self._name])
        try:
            self._tool = describe(self._name, _together(does), to_json(self._arguments)[0])
        except TooMuchError:
            self._tool = None
        call = self._call.get("id")
        self._id = (
            id_from("act", _NAME, self._session.vendor_id, "tool", call) if call else new_id("act")
        )
        exact = json.dumps([self._session.to_json()["id"], self._id, self._tool], sort_keys=True)
        self._yes = hashlib.sha256(exact.encode()).hexdigest()  # for this action only
        self._question: dict[str, Any] | None = None
        self._start = 0.0

    def check(self) -> ToolMessage | None:
        """Ask the edge. Return an answer when the tool must not run."""
        try:
            if self._tool is None:
                raise PharosBlocked(UNCHECKED)
            cleaned, verdict = self._guard.before(self._session, self._tool, self._id, _NAME)
            if verdict["decision"] == "deny":
                stopped = refusal(verdict)
                approval = verdict.get("approval") or {}
                # A request on the server is answered there, never by this program.
                here = approval.get("approvers") == ["self"] and not approval.get("approval_id")
                if not self._pharos._ask or not here:
                    raise stopped
                self._question = {
                    "type": "pharos_approval",
                    "tool": self._name,
                    "input": self._tool["input"],
                    "what": stopped.message.what,
                    "why": stopped.message.why,
                    "next": stopped.message.next,
                    "yes": self._yes,
                }
                if stopped.cleaned is not None:
                    self._question["cleaned"] = stopped.cleaned
        except PharosBlocked as stopped:
            answer = self._says(f"{stopped.agent_note} {stopped}")
            if stopped.cleaned is not None:
                # A model never gets the artifact. The program can show it to the person.
                answer.artifact = {"cleaned": stopped.cleaned}
            return answer
        if cleaned is not None:
            self._arguments = cleaned
            self._tool = {**self._tool, "input": cleaned}
        return None

    def confirm(self) -> ToolMessage | None:
        """Ask the person when that is needed. The first time, this pauses the agent.

        LangGraph then runs everything again, so an answer never skips the check.
        """
        if self._question is None:
            return None
        answer = interrupt(self._question)
        if answer == self._yes:
            return None
        return self._says("The user said no, so this did not run. Do not try another way.")

    @contextmanager
    def running(self) -> Any:
        """Give the checked call, and keep its session for everything inside the tool."""
        with _guard.program.inside(self._session, agent=True):
            allowed = checked.set(self._ticket)
            self._start = time.monotonic()
            try:
                yield self._request.override(tool_call={**self._call, "args": self._arguments})
            finally:
                checked.reset(allowed)

    def finish(self, answer: Any, error: Exception | None) -> Any:
        """Check the answer before the model reads it. ToolNode can show it an error as well."""
        simple = isinstance(answer, ToolMessage)
        if simple:
            value = {"content": answer.content}
        elif error is not None and not isinstance(error, ParentCommand):
            value = {"content": told(error)}
        else:
            value = {"command": _visible(answer if error is None else error.args[0])}
        failed = answer.status == "error" if simple else error is not None
        result = outcome(value, failed, self._start)
        verdict = self._guard.after(self._session, self._tool, self._id, result, _NAME)
        if verdict is None:
            unchecked = self._guard.on_failure != "risk_rule"
            verdict = {"decision": "deny" if unchecked else "allow", "message": vars(HELD_BACK)}
        if verdict["decision"] == "allow":
            if error is not None:
                raise error
            return answer
        if verdict["decision"] == "deny":
            return self._says(str(Message(**verdict["message"])))
        cleaned = verdict["transform"]["value"].get("content")
        if cleaned is None:
            return self._says(str(HELD_BACK))  # a command that is changed could do anything
        note = _NOTE + str(Message(**verdict["message"]))
        if isinstance(cleaned, str):
            cleaned = f"{cleaned}\n\n{note}"
        else:
            cleaned = [*cleaned, {"type": "text", "text": note}]
        if not simple:
            return self._says(cleaned)
        # The artifact can hold the same secret in another form.
        return answer.model_copy(update={"content": cleaned, "artifact": None})

    def _says(self, text: str) -> ToolMessage:
        return ToolMessage(
            content=text, name=self._name, tool_call_id=self._call.get("id") or "", status="error"
        )


def _together(does: list[Does]) -> Does | None:
    """Return everything that was said about a tool, in both places."""
    if not does:
        return None
    effects = [effect for one in does for effect in one.effects]
    return Does(*effects, labels=[label for one in does for label in one.labels])


def _visible(value: Any) -> Any:
    """Return what the model can read of an answer that changes the state."""
    if isinstance(value, dict):
        return {name: _visible(inner) for name, inner in value.items()}
    if isinstance(value, list | tuple):
        return [_visible(inner) for inner in value]
    if isinstance(value, Command):
        return {"update": _visible(value.update), "goto": _visible(value.goto)}
    if isinstance(value, Send):
        return _visible(value.arg)
    if isinstance(value, BaseMessage):
        fields = type(value).model_fields
        return {name: getattr(value, name) for name in fields if name != "artifact"}
    return value


def _text(content: Any) -> str:
    if isinstance(content, str):
        return content
    parts = [one if isinstance(one, str) else one.get("text") for one in content]
    return "\n".join(part for part in parts if isinstance(part, str))


def _others(content: list) -> list:
    return [one for one in content if isinstance(one, dict) and "text" not in one]
