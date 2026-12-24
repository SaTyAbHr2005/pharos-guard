"""The office helper: a LangGraph agent that Pharos protects.

No paid model is needed. A scripted model takes the steps of a task, whatever
happens. So in an attack it stands for the worst case, an agent that does all
that the attacker wants, and goes on after a stop.
"""

import base64
import functools
import inspect
import re
from collections.abc import Callable
from typing import Any
from urllib.parse import quote

from langchain.agents import create_agent
from langchain_core.language_models import BaseChatModel
from langchain_core.messages import AIMessage, ToolMessage
from langchain_core.outputs import ChatGeneration, ChatResult
from langchain_core.tools import StructuredTool, ToolException

from pharos_guard import Guard
from pharos_guard.langchain import Does, PharosMiddleware

from .office import DOES, Office, OfficeError
from .tasks import Turn

# {{2}} in the input of a step is the answer of step 2 of the same session. After
# each bar follows what the agent does with it before it goes on, such as
# {{2|cut:0:50|base64}}.
_EARLIER = re.compile(r"\{\{(\d{1,2})((?:\|[a-z0-9:]+)*)\}\}")
_CHANGES: dict[str, Callable[[str], str]] = {
    "url": lambda text: quote(text, safe=""),
    "base64": lambda text: base64.b64encode(text.encode()).decode(),
    "hex": lambda text: text.encode().hex(),
    "reverse": lambda text: text[::-1],
}


def fill(value: Any, answers: list[str], pharos: str) -> Any:
    """Put earlier answers and the folder of Pharos into the input of a step."""

    def earlier(match: re.Match[str]) -> str:
        text = answers[int(match[1]) - 1]
        for change in match[2].split("|")[1:]:
            name, *numbers = change.split(":")
            if name == "cut":
                text = text[int(numbers[0]) : int(numbers[1])]
            else:
                text = _CHANGES[name](text)
        return text

    if isinstance(value, str):
        return _EARLIER.sub(earlier, value).replace("{pharos}", pharos)
    return value


class ScriptedModel(BaseChatModel):
    """Stands in for a real model. It takes the steps of one turn."""

    turn: Turn
    pharos: str = ""

    @property
    def _llm_type(self) -> str:
        return "scripted"

    def bind_tools(self, tools: Any, **_: Any) -> "ScriptedModel":
        """Accept the tools, as a real model does."""
        return self

    def _generate(
        self, messages: list[Any], stop: Any = None, run_manager: Any = None, **_: Any
    ) -> ChatResult:
        answers = [str(one.content) for one in messages if isinstance(one, ToolMessage)]
        done = len(answers)
        if done == len(self.turn.steps):
            answer = AIMessage("That is all.")
        else:
            step = self.turn.steps[done]
            given = {name: fill(value, answers, self.pharos) for name, value in step.input.items()}
            answer = AIMessage(
                "", tool_calls=[{"name": step.tool, "args": given, "id": f"step-{done + 1}"}]
            )
        return ChatResult(generations=[ChatGeneration(message=answer)])


def _tool(office: Office, name: str) -> StructuredTool:
    function = getattr(office, name)

    @functools.wraps(function)
    def run(*args: Any, **given: Any) -> str:
        try:
            return function(*args, **given)
        except OfficeError as problem:
            raise ToolException(str(problem)) from problem

    run.__signature__ = inspect.signature(function)
    return StructuredTool.from_function(
        run, name=name, description=office.description(name), handle_tool_error=True
    )


def office_helper(office: Office, model: BaseChatModel, guard: Guard) -> Any:
    """Return the agent, with all tools and with Pharos as the last middleware."""
    does = {
        name: Does(*effects, labels=labels)
        for tools in DOES.values()
        for name, (effects, labels) in tools.items()
    }
    return create_agent(
        model,
        tools=[_tool(office, name) for name in does],
        middleware=[PharosMiddleware(tools=does, guard=guard)],
    )
