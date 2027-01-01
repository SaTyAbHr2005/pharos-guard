"""What a message about a request says, for every chat service.

The summary and the names come from outside. They are never trusted: no markup, no second
line, no signs that nobody can see.
"""

import json
import unicodedata
from dataclasses import dataclass
from typing import Any

# Without details, only these words are sent. A name that is not here could be anything.
_AGENTS = {
    "claude_code": "Claude Code",
    "codex": "OpenAI Codex",
    "mcp_gateway": "An agent behind the MCP gateway",
    "python": "An agent of the company",
    "python_sdk": "An agent of the company",
    "langchain": "A LangChain agent",
    "claude_enterprise": "Claude for Enterprise",
    "copilot_studio": "Microsoft Copilot Studio",
    "github_copilot": "GitHub Copilot",
    "grok_build": "Grok Build",
    "cursor": "Cursor",
    "openai_agents": "OpenAI Agents SDK",
}
# The worst ones first
_KINDS = {
    "send_external": "send data out of the company",
    "spend": "spend money",
    "delete": "delete something",
    "change_permissions": "change who has access",
    "change_persistence": "make something start by itself",
    "install_package": "install a package",
    "execute": "run a program",
    "write": "write or change something",
    "fetch_external": "get something from outside",
    "read": "read something",
}
MARK = " [cut]"
_MORE = " And more."
_MOST_SHOWN = 160  # characters of one target
_HIDDEN = ("Cc", "Cf", "Cs", "Co")  # control, reading direction, half and private characters
_JOINERS = "\u200c\u200d"  # Hindi and other languages need them


@dataclass(frozen=True)
class Request:
    """A request as a message shows it."""

    approval_id: str
    status: str
    who: str
    agent: str
    effects: tuple[dict[str, Any], ...]
    summary: str
    what: str
    why: str
    decisions: tuple[tuple[str, str, str], ...]  # group, name of the person, decision


def make_request(
    approval_id: str,
    status: str,
    who: Any,
    summary: Any,
    context: dict[str, Any],
    decisions: list[tuple[str, str, str]],
) -> Request:
    """Put a request together. context has agent, effects and message."""
    words = context.get("message") or {}
    return Request(
        approval_id=approval_id,
        status=status,
        who=clean(who, 100) or "Somebody",
        agent=agent_name(context.get("agent")),
        effects=tuple(one for one in context.get("effects") or () if isinstance(one, dict)),
        summary=clean(summary, 2000),
        what=clean(words.get("what"), 200),
        why=clean(words.get("why"), 200),
        decisions=tuple(decisions),
    )


def from_answer(found: dict[str, Any]) -> Request:
    """Read the JSON of GET /approvals/{id}."""
    return make_request(
        found["approval_id"],
        found["status"],
        found["person"]["name"],
        found["summary"],
        found,
        [(one["approver"], one["person"]["name"], one["decision"]) for one in found["decisions"]],
    )


def read_context(value: Any) -> dict[str, Any]:
    """Read the context as the database gives it."""
    found = json.loads(value) if isinstance(value, str) else value
    return found if isinstance(found, dict) else {}


def agent_name(agent: Any) -> str:
    """Return the name of an agent for people. A name that is not known is not shown."""
    return _AGENTS.get(str(agent), "An agent")


def clean(text: Any, most: int) -> str:
    """Return one line. A sign that nobody can see becomes one that everybody can see."""
    if not isinstance(text, str):
        return ""
    line = "".join(
        one if one in _JOINERS or unicodedata.category(one) not in _HIDDEN else "\ufffd"
        for one in " ".join(text.split())
    )
    return line if len(line) <= most else line[: most - len(MARK)] + MARK


def is_whole(request: Request) -> bool:
    """Say whether the summary names everything. The edge shortens a long one.

    See summary and shown in guard/internal/edge/approval.go.
    """
    targets = [(one.get("target") or {}).get("value") for one in request.effects]
    return not request.summary.endswith((_MORE, MARK)) and not any(
        isinstance(one, str) and len(one) > _MOST_SHOWN for one in targets
    )


def headline(request: Request) -> str:
    """Say who waits, and for what kind of action."""
    types = {one.get("type") for one in request.effects}
    kinds = [words for name, words in _KINDS.items() if name in types]
    wants = ", ".join(kinds) or "do something that Pharos does not know"
    return f"{request.who} asks for an approval. {request.agent} wants to: {wants}."


def details(request: Request) -> list[str]:
    """Return the lines that a company has to switch on."""
    lines = [f"Action: {request.summary or 'not known'}"]
    if any(one.get("certainty") != "exact" for one in request.effects) or not request.effects:
        lines.append(
            "Pharos could not read all of this action. Look at the page before you decide."
        )
    if request.what:
        lines.append(f"Reason: {request.what} {request.why}".rstrip())
    return lines


def result(request: Request) -> str:
    """Say who decided. Empty when nobody did."""
    said = {"approved": "Approved", "rejected": "Rejected"}
    lines = [
        f"{said[decision]} by {clean(name, 100) or 'somebody'} for {clean(group, 100)}."
        for group, name, decision in request.decisions[:20]
        if decision in said
    ]
    if request.status == "pending" and lines:
        lines.append("Other groups still have to decide.")
    return " ".join(lines) or ("" if request.status == "pending" else "This request is over.")
