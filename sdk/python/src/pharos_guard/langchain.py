"""Protect a LangChain agent or a LangGraph graph. See docs/contracts.md, section 15.

It only translates. The edge decides, as for every other agent.
"""

import asyncio
import copy
import time
from collections import OrderedDict
from collections.abc import Awaitable, Callable, Mapping
from contextlib import contextmanager
from typing import Any

from langchain.agents.middleware import AgentMiddleware, hook_config
from langchain_core.messages import AIMessage, HumanMessage, ToolMessage
from langgraph.config import get_config
from langgraph.errors import GraphBubbleUp
from langgraph.types import interrupt

from . import guard as default_guard
from ._edge import EdgeError
from ._guard import (
    HELD_BACK,
    NOT_RUNNING,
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
)
from ._ids import id_from, new_id
from ._values import to_json

__all__ = ["Does", "PharosMiddleware", "WrongOrder"]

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
        # Questions that a person has not answered yet. LangGraph runs the check
        # again after the answer, and one action must not be recorded twice.
        self._waiting: OrderedDict[str, dict[str, Any]] = OrderedDict()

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
            except GraphBubbleUp:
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
            except GraphBubbleUp:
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
        new: list[HumanMessage] = []
        for message in reversed(messages):
            if isinstance(message, AIMessage):
                break
            if isinstance(message, HumanMessage):
                new.append(message)
        changed, reasons = [], []
        for message in reversed(new):
            text = _text(message.content)
            said, cleaned = self._message(session, message, text)
            if said is not None:
                reasons.append(str(said))
                # The model must not read it in the next turn either.
                others = [] if isinstance(message.content, str) else _others(message.content)
                content = [*others, {"type": "text", "text": cleaned}] if others else cleaned
                changed.append(HumanMessage(content=content, id=message.id))
        if not reasons:
            return None
        return {"messages": [*changed, AIMessage(" ".join(reasons))], "jump_to": "end"}

    def _message(
        self, session: Session, message: HumanMessage, text: str
    ) -> tuple[Message | None, str]:
        """Return why a message is stopped, and what stays of it."""
        gone = "[A message that Pharos stopped]"
        action = id_from("act", _NAME, session.vendor_id, "prompt", message.id or new_id("act"))
        content = {"role": "user", "text": text, "mentions": []}
        try:
            self._guard.start(session, _NAME)
            verdict = self._guard.ask(session, "input", action, content=content, connector=_NAME)
        except EdgeError:
            if self._guard.on_failure == "risk_rule":
                self._guard.missed(session)
                return None, text
            return NOT_RUNNING, gone
        if verdict["decision"] == "allow":
            return None, text
        if verdict.get("transform"):
            gone = verdict["transform"]["value"]["text"]
        return refusal(verdict).message, gone

    def session(self, config: Mapping[str, Any]) -> Session:
        """Return the session of a conversation."""
        thread = (config.get("configurable") or {}).get("thread_id")
        if thread is None:
            return self._guard.session_now()
        name = str(thread)
        if not 0 < len(name) <= 256:
            name = id_from("ses", _NAME, "long", name)
        return _keep(self._sessions, name, lambda: Session(name, connector=_NAME))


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
        self._function = _protected(request.tool)
        does = pharos._does.get(self._name) or getattr(self._function, "__pharos__", None)
        self._tool = describe(self._name, does, to_json(self._arguments))
        call = self._call.get("id")
        self._id = (
            id_from("act", _NAME, self._session.vendor_id, "tool", call) if call else new_id("act")
        )
        self._question: dict[str, Any] | None = None
        self._start = 0.0

    def check(self) -> ToolMessage | None:
        """Ask the edge. Return an answer when the tool must not run."""
        self._question = self._pharos._waiting.get(self._id)
        if self._question is not None:
            return None  # it was checked before the person was asked
        try:
            cleaned, verdict = self._guard.before(self._session, self._tool, self._id, _NAME)
            if verdict["decision"] == "deny":
                stopped = refusal(verdict)
                approval = verdict.get("approval") or {}
                if not self._pharos._ask or approval.get("approvers") != ["self"]:
                    raise stopped
                self._question = {
                    "type": "pharos_approval",
                    "tool": self._name,
                    "what": stopped.message.what,
                    "why": stopped.message.why,
                    "next": stopped.message.next,
                }
                _keep(self._pharos._waiting, self._id, lambda: self._question)
        except PharosBlocked as stopped:
            return self._says(f"{stopped.agent_note} {stopped.message}")
        if cleaned is not None:
            self._arguments = cleaned
            self._tool = {**self._tool, "input": cleaned}
        return None

    def confirm(self) -> ToolMessage | None:
        """Ask the person when that is needed. The first time, this pauses the agent."""
        if self._question is None:
            return None
        answer = interrupt(self._question)
        self._pharos._waiting.pop(self._id, None)
        if answer is True:
            return None
        return self._says("The user said no, so this did not run. Do not try another way.")

    @contextmanager
    def running(self) -> Any:
        """Give the checked call, and keep its session for everything inside the tool."""
        now = current.set(self._session)
        ticket = [self._function] if self._function is not None else None
        allowed = checked.set(ticket)
        self._start = time.monotonic()
        try:
            yield self._request.override(tool_call={**self._call, "args": self._arguments})
        finally:
            checked.reset(allowed)
            current.reset(now)

    def finish(self, answer: Any, error: Exception | None) -> Any:
        """Check the answer before the model reads it."""
        simple = isinstance(answer, ToolMessage)
        value = {"content": answer.content} if simple else {"update": _update(answer)}
        result = outcome(value, error, self._start)
        if simple:
            result["is_error"] = answer.status == "error"
        verdict = self._guard.after(self._session, self._tool, self._id, result, _NAME)
        if error is not None:
            raise error
        if verdict is None:
            return answer if self._guard.on_failure == "risk_rule" else self._says(str(HELD_BACK))
        if verdict["decision"] == "allow":
            return answer
        if verdict["decision"] == "deny" or not simple:
            message = refusal(verdict).message if verdict["decision"] == "deny" else HELD_BACK
            return self._says(str(message))
        content = verdict["transform"]["value"]["content"]
        note = _NOTE + str(Message(**verdict["message"]))
        if isinstance(content, str):
            content = f"{content}\n\n{note}"
        else:
            content = [*content, {"type": "text", "text": note}]
        # The artifact can hold the same secret in another form.
        return answer.model_copy(update={"content": content, "artifact": None})

    def _says(self, text: str) -> ToolMessage:
        return ToolMessage(
            content=text, name=self._name, tool_call_id=self._call.get("id") or "", status="error"
        )


def _protected(tool: Any) -> Any:
    """Return the function of a tool when it has guard.tool."""
    for part in ("func", "coroutine"):
        function = getattr(tool, part, None)
        if hasattr(function, "__pharos__"):
            return function
    return None


def _update(answer: Any) -> Any:
    """Return what a Command changes. The model can read all of it."""
    if isinstance(answer, list):
        return [_update(one) for one in answer]
    return getattr(answer, "update", answer)


def _text(content: Any) -> str:
    if isinstance(content, str):
        return content
    parts = [one if isinstance(one, str) else one.get("text") for one in content]
    return "\n".join(part for part in parts if isinstance(part, str))


def _others(content: list) -> list:
    return [one for one in content if isinstance(one, dict) and "text" not in one]


def _keep(kept: OrderedDict, name: str, make: Callable[[], Any]) -> Any:
    """Return what belongs to a name. The oldest one goes when there are too many."""
    found = kept.setdefault(name, None)
    if found is None:
        found = kept[name] = make()
    kept.move_to_end(name)
    if len(kept) > _MAX_KEPT:
        kept.popitem(last=False)
    return found
