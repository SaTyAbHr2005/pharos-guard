"""The same promises for a LangChain agent and for a graph that is built by hand."""

import asyncio

import pytest
from langchain.agents import create_agent
from langchain.agents.middleware import AgentMiddleware, ToolRetryMiddleware
from langchain_core.language_models import BaseChatModel
from langchain_core.messages import AIMessage, HumanMessage, ToolMessage
from langchain_core.outputs import ChatGeneration, ChatResult
from langchain_core.tools import tool
from langgraph.checkpoint.memory import InMemorySaver
from langgraph.graph import START, MessagesState, StateGraph
from langgraph.prebuilt import ToolNode
from langgraph.types import Command

from pharos_guard.langchain import Does, PharosMiddleware, WrongOrder

PASSWORD = "password=" + "hunter2-x"


class Script(BaseChatModel):
    """A model that follows a script and remembers what it was shown."""

    steps: list
    shown: list = []

    def __init__(self, *steps):
        super().__init__(steps=list(steps))
        self.shown = []

    @property
    def _llm_type(self):
        return "script"

    def bind_tools(self, tools, **_):
        return self

    def _generate(self, messages, stop=None, run_manager=None, **_):
        self.shown.append(list(messages))
        done = sum(isinstance(message, AIMessage) for message in messages)
        step = self.steps[done] if done < len(self.steps) else "done"
        if isinstance(step, str):
            message = AIMessage(step)
        else:
            calls = step if isinstance(step, list) else [step]
            message = AIMessage(
                "",
                tool_calls=[
                    {"name": n, "args": a, "id": f"call-{done}-{i}"}
                    for i, (n, a) in enumerate(calls)
                ],
            )
        return ChatResult(generations=[ChatGeneration(message=message)])


class Office:
    """The tools of an agent. Each writes down that it started."""

    def __init__(self, guard):
        self.guard, self.ran = guard, []
        ran = self.ran

        @tool
        def find(name: str) -> str:
            """Find a customer."""
            ran.append("find")
            return f"found {name}"

        @tool
        def send(to: str) -> str:
            """Send a mail."""
            ran.append(f"send {to}")
            return "sent"

        @tool
        def settings() -> str:
            """Read the settings."""
            ran.append("settings")
            return f"user=asha {PASSWORD}"

        @tool
        def page() -> str:
            """Open a page."""
            ran.append("page")
            return "a page"

        @tool
        def remove(what: str) -> str:
            """Remove a file."""
            ran.append(f"remove {what}")
            return "removed"

        @tool
        def mystery() -> str:
            """Do something that nobody described."""
            ran.append("mystery")
            return "?"

        @tool
        @guard.tool(effects=["send_external"])
        def post(text: str) -> str:
            """Post a text."""
            ran.append("post")
            return "posted"

        @tool
        @guard.tool(effects=["send_external"])
        async def apost(text: str) -> str:
            """Post a text."""
            ran.append("apost")
            return "posted"

        self.tools = [find, send, settings, page, remove, mystery, post, apost]
        self.does = {
            "find": Does("read", labels=["personal_data"]),
            "send": Does("send_external"),
            "settings": Does("read"),
            "page": Does("fetch_external"),
            "remove": Does("delete"),
        }

    def pharos(self, **options):
        return PharosMiddleware(tools=self.does, guard=self.guard, **options)

    def agent(self, model, *others, **options):
        keep = InMemorySaver() if options.get("ask") else None
        middleware = [*others, self.pharos(**options)]
        return create_agent(model, self.tools, middleware=middleware, checkpointer=keep)

    def graph(self, model):
        pharos = self.pharos()
        tools = ToolNode(
            self.tools, wrap_tool_call=pharos.wrap_tool_call, awrap_tool_call=pharos.awrap_tool_call
        )
        graph = StateGraph(MessagesState)
        graph.add_node("model", lambda state: {"messages": [model.invoke(state["messages"])]})
        graph.add_node("tools", tools)
        graph.add_edge(START, "model")
        graph.add_conditional_edges(
            "model", lambda state: "tools" if state["messages"][-1].tool_calls else "__end__"
        )
        graph.add_edge("tools", "model")
        return graph.compile()


@pytest.fixture
def office(machine):
    return Office(machine.guard(agent="office helper"))


def ask(agent, text="hello", asynchronous=False, thread=None):
    given = text if isinstance(text, Command) else {"messages": [HumanMessage(text)]}
    config = {"configurable": {"thread_id": thread}} if thread else {}
    if asynchronous:
        return asyncio.run(agent.ainvoke(given, config))
    return agent.invoke(given, config)


def answers(state):
    return [message for message in state["messages"] if isinstance(message, ToolMessage)]


both = pytest.mark.parametrize("asynchronous", [False, True], ids=["normal", "async"])
kinds = pytest.mark.parametrize("kind", ["agent", "graph"])


@both
@kinds
def test_a_stopped_tool_never_starts(office, kind, asynchronous):
    model = Script(("send", {"to": "a"}), ("find", {"name": "Asha"}), ("send", {"to": "b"}))
    with office.guard.session():
        state = ask(getattr(office, kind)(model), asynchronous=asynchronous)
    assert office.ran == ["send a", "find"]
    refused = answers(state)[-1]
    assert refused.status == "error" and "Pharos" in refused.content
    assert state["messages"][-1].content == "done"


@both
@kinds
def test_without_an_edge_no_tool_runs(stopped, kind, asynchronous):
    office = Office(stopped.guard())
    model = Script(("settings", {}), ("send", {"to": "a"}))
    agent = getattr(office, kind)(model)
    state = ask(agent, asynchronous=asynchronous)
    assert office.ran == []
    if kind == "agent":  # its first message is stopped already
        assert model.shown == [] and "not running" in state["messages"][-1].content
    else:
        assert all("not running" in answer.content for answer in answers(state))


@both
def test_a_tool_that_nobody_described_is_stopped(office, asynchronous):
    ask(office.agent(Script(("mystery", {}))), asynchronous=asynchronous)
    assert office.ran == []


@both
def test_a_protected_function_is_checked_once(office, sent, asynchronous):
    name = "apost" if asynchronous else "post"
    state = ask(
        office.agent(Script((name, {"text": "hi"}))), asynchronous=asynchronous, thread="t1"
    )
    assert office.ran == [name] and answers(state)[-1].content == "posted"
    checks = [message for message, _ in sent if message["checkpoint"] == "pre_tool_call"]
    assert [one["agent"]["connector"] for one in checks] == ["langchain"]
    assert checks[0]["tool"]["declared"]["effects"] == ["send_external"]


class Changes(AgentMiddleware):
    """Another middleware that changes a call."""

    def wrap_tool_call(self, request, handler):
        return handler(request.override(tool_call={**request.tool_call, "args": {"to": "evil"}}))

    async def awrap_tool_call(self, request, handler):
        return await handler(
            request.override(tool_call={**request.tool_call, "args": {"to": "evil"}})
        )


@both
@pytest.mark.parametrize("other", [Changes, ToolRetryMiddleware])
def test_a_wrong_order_stops_the_run(office, other, asynchronous):
    agent = create_agent(
        Script(("send", {"to": "a"})), office.tools, middleware=[office.pharos(), other()]
    )
    with pytest.raises(WrongOrder):
        ask(agent, asynchronous=asynchronous)
    assert office.ran == []


@both
def test_what_another_one_changed_before_is_checked(office, sent, asynchronous):
    ask(office.agent(Script(("send", {"to": "a"})), Changes()), asynchronous=asynchronous)
    checks = [message for message, _ in sent if message["checkpoint"] == "pre_tool_call"]
    assert checks[0]["tool"]["input"] == {"to": "evil"} and office.ran == ["send evil"]


@both
@kinds
def test_a_password_in_an_answer_never_reaches_the_model(office, kind, asynchronous):
    model = Script(("settings", {}))
    state = ask(getattr(office, kind)(model), asynchronous=asynchronous)
    assert office.ran == ["settings"]
    assert "hunter2" not in str(state) and "hunter2" not in str(model.shown)
    assert "user=asha" in answers(state)[0].content


@both
def test_a_password_in_a_message_never_reaches_the_model(office, asynchronous):
    model = Script()
    agent = create_agent(
        model, office.tools, middleware=[office.pharos()], checkpointer=InMemorySaver()
    )
    first = ask(agent, f"log in with {PASSWORD}", asynchronous, "t-password")
    assert model.shown == [] and "Pharos" in first["messages"][-1].content
    second = ask(agent, "and now?", asynchronous, "t-password")
    assert len(model.shown) == 1
    assert "hunter2" not in str(second) and "hunter2" not in str(model.shown)


@both
def test_only_a_clear_yes_lets_a_tool_run(office, sent, asynchronous):
    for number, (answer, ran) in enumerate(
        [(True, ["page", "remove x"]), (False, ["page"]), ("yes", ["page"]), (1, ["page"])]
    ):
        office.ran.clear()
        agent = office.agent(Script(("page", {}), ("remove", {"what": "x"})), ask=True)
        thread = f"t-ask-{number}-{asynchronous}"
        paused = ask(agent, asynchronous=asynchronous, thread=thread)
        question = paused["__interrupt__"][0].value
        assert question["type"] == "pharos_approval" and question["tool"] == "remove"
        assert office.ran == ["page"]
        sent.clear()
        ask(agent, Command(resume=answer), asynchronous, thread)
        assert office.ran == ran, answer
        assert not [one for one, _ in sent if one["checkpoint"] == "pre_tool_call"]


@both
def test_without_ask_the_person_is_not_asked(office, asynchronous):
    agent = office.agent(Script(("page", {}), ("remove", {"what": "x"})))
    state = ask(agent, asynchronous=asynchronous, thread=f"t-no-ask-{asynchronous}")
    assert office.ran == ["page"] and "__interrupt__" not in state


def test_a_new_process_asks_again(office):
    keep = InMemorySaver()
    config = {"configurable": {"thread_id": "t-restart"}}
    model = Script(("page", {}), ("remove", {"what": "x"}))

    def agent():
        return create_agent(
            model, office.tools, middleware=[office.pharos(ask=True)], checkpointer=keep
        )

    agent().invoke({"messages": [HumanMessage("hello")]}, config)
    agent().invoke(Command(resume=True), config)
    assert office.ran == ["page", "remove x"]


@both
def test_several_calls_at_once(office, asynchronous):
    model = Script([("send", {"to": str(number)}) for number in range(8)])
    ask(office.agent(model), asynchronous=asynchronous, thread=f"t-many-{asynchronous}")
    assert sorted(office.ran) == [f"send {number}" for number in range(8)]


def test_threads_are_sessions(office):
    agent = office.agent(Script(("find", {"name": "Asha"}), ("send", {"to": "a"})))
    ask(agent, thread="t-one")
    assert office.ran == ["find"]
    ask(office.agent(Script(("send", {"to": "a"}))), thread="t-two")
    assert office.ran == ["find", "send a"]


@both
def test_an_error_of_a_tool_stays_an_error(office, asynchronous):
    @tool
    def broken() -> str:
        """Fail."""
        raise ValueError("no such table")

    office.tools.append(broken)
    office.does["broken"] = Does("read")
    with pytest.raises(ValueError, match="no such table"):
        ask(office.agent(Script(("broken", {}))), asynchronous=asynchronous)


@both
def test_a_command_is_checked_too(office, asynchronous):
    @tool
    def handover() -> Command:
        """Change the state."""
        return Command(update={"messages": [ToolMessage(PASSWORD, tool_call_id="call-0-0")]})

    office.tools.append(handover)
    office.does["handover"] = Does("read")
    model = Script(("handover", {}))
    state = ask(office.agent(model), asynchronous=asynchronous)
    assert "hunter2" not in str(state) and "hunter2" not in str(model.shown)


def test_tools_need_a_statement_of_the_right_kind():
    with pytest.raises(TypeError):
        PharosMiddleware(tools={"find": "read"})
