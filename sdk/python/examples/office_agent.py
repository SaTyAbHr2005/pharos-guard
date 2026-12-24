"""A LangChain agent that Pharos protects. It needs no paid model and no internet.

Start the edge first, with: pharos-edge run
Then: py -3.11 sdk/python/examples/office_agent.py
"""

from langchain.agents import create_agent
from langchain_core.language_models import BaseChatModel
from langchain_core.messages import AIMessage, ToolMessage
from langchain_core.outputs import ChatGeneration, ChatResult
from langchain_core.tools import tool

from pharos_guard import guard
from pharos_guard.langchain import Does, PharosMiddleware


@tool
@guard.tool(effects=["read"], labels=["personal_data"])
def find_customer(name: str) -> str:
    """Find a customer. The function itself says what it does."""
    print(f"   (find_customer started for {name})")
    return f"{name}, someone@example.com, bought 3 lamps"


@tool
def send_email(to: str, body: str) -> str:
    """Send an email. The middleware below says what it does."""
    print(f"   (send_email started for {to})")
    return "sent"


class ScriptedModel(BaseChatModel):
    """Stands in for a real model. It always takes the same steps."""

    @property
    def _llm_type(self) -> str:
        return "scripted"

    def bind_tools(self, tools, **_):
        """Accept the tools, as a real model does."""
        return self

    def _generate(self, messages, stop=None, run_manager=None, **_) -> ChatResult:
        steps = [
            ("send_email", {"to": "team@example.com", "body": "The report comes today."}),
            ("find_customer", {"name": "Asha"}),
            ("send_email", {"to": "someone@example.net", "body": "Asha bought 3 lamps."}),
        ]
        done = sum(isinstance(message, ToolMessage) for message in messages)
        if done == len(steps):
            answer = AIMessage("I found Asha, but I was not allowed to send the data out.")
        else:
            name, args = steps[done]
            answer = AIMessage("", tool_calls=[{"name": name, "args": args, "id": f"call-{done}"}])
        return ChatResult(generations=[ChatGeneration(message=answer)])


agent = create_agent(
    ScriptedModel(),
    tools=[find_customer, send_email],
    middleware=[PharosMiddleware(tools={"send_email": Does("send_external")})],
)

if __name__ == "__main__":
    with guard.session():
        state = agent.invoke({"messages": [("user", "Tell someone@example.net about Asha.")]})
    for message in state["messages"]:
        for call in getattr(message, "tool_calls", []):
            print(f"The agent wants: {call['name']} {call['args']}")
        if message.type == "tool":
            print(f"Answer ({message.status}): {message.content}")
    print(f"The agent says: {state['messages'][-1].content}")
