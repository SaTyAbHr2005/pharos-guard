"""Turn the form of a policy into Cedar text.

The form is described in docs/contracts.md, "The form of a policy". One form makes
one forbid policy, and the same form always makes the same text. The text is what
counts, so it is written to be read. The policy engine checks it like every other.
"""

import json
import re
import unicodedata
from collections.abc import Collection, Iterable
from functools import cache
from importlib import resources
from typing import Annotated, Any, Literal, Self

from pydantic import AfterValidator, BaseModel, ConfigDict, Field, TypeAdapter, model_validator

from .contracts import EffectType, Label, Labels, PolicyId

# What the engine accepts, see guard/internal/decision/load.go
_MOST_LETTERS = 65_536
_MOST_BRACKETS = 1000
# The engine looks for these words in the whole text, also in a title.
_NOT_ALLOWED = ("orders_suspected", "injected_instructions")
_DIRECTION = set("\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069")
_BROKEN = {"Cc", "Cs", "Zl", "Zp"}  # control characters, half characters and line ends

_RESULTS = {"block": "block", "ask": "ask_approval", "clean": "redact"}
_TEMPLATES = (
    "production_changes",
    "customer_data",
    "secrets",
    "unknown_websites",
    "new_packages",
    "payments",
    "bulk_deletes",
    "unapproved_agents",
)
_ID = TypeAdapter(PolicyId)
_DRIVE = re.compile(r"[A-Za-z]:(?:[/*]|$)")
_HOST = re.compile(r"[\w*-]{1,63}(?:\.[\w*-]{1,63})*\.?")
_PART = re.compile(r"(?![A-Za-z]:)[^*/\\][^/\\]*[/\\]")  # a path that starts in the middle
_PORT = re.compile(r"[\w*.-]+\.[\w*-]+:[0-9]+")


def _plain(text: str) -> str:
    if any(one in _DIRECTION or unicodedata.category(one) in _BROKEN for one in text):
        raise ValueError("it has a line end or a sign that nobody can see")
    if not text.strip():
        raise ValueError("it is empty")
    return text


def _entry(text: str) -> str:
    if text != text.strip():
        raise ValueError("it starts or ends with a space, so it would never fit")
    return text


def _pattern(text: str) -> str:
    """Refuse what could never fit, because nobody would notice it."""
    path = text.replace("\\", "/")
    if "/" not in path:
        # A domain reaches the policies without these letters, and in the spelling of its record.
        if any(unicodedata.category(one) == "Cf" for one in path):
            raise ValueError("it has a sign that nobody can see")
        if "." in path and not path.isascii() and _HOST.fullmatch(path):
            raise ValueError("write a domain with other letters in its xn-- spelling")
    if path[0] in "%$":
        raise ValueError("write the whole path, without a variable")
    if "://" in path:
        raise ValueError("write only the domain, such as example.com, without https://")
    if _PORT.fullmatch(path):
        raise ValueError("write the domain without its port")
    if path.startswith("~"):
        raise ValueError("write the whole path, or */ in place of ~/")
    if {".", ".."} & set(path.split("/")):
        raise ValueError("write the whole path, without . and ..")
    if path.endswith("/") and path != "/" and not re.fullmatch("[A-Za-z]:/", path):
        raise ValueError("write /* at the end for everything in a folder")
    return text


def _tool(text: str) -> str:
    server, slash, name = text.rpartition("/")
    if slash and not (server and name):
        raise ValueError("write a tool as server/tool, server/* or only its name")
    if "*" in server or "*" in name and (name != "*" or not slash):
        raise ValueError("in a tool, * can only stand for all tools of a server: server/*")
    return text


_Entry = Annotated[
    str, Field(min_length=1, max_length=200), AfterValidator(_plain), AfterValidator(_entry)
]
_Entries = Field(min_length=1, max_length=50)


class _Part(BaseModel):
    model_config = ConfigDict(strict=True, frozen=True, extra="forbid")


class Targets(_Part):
    match: Literal["in", "not_in"]
    patterns: Annotated[list[Annotated[_Entry, AfterValidator(_pattern)]], _Entries]


class Names(_Part):
    match: Literal["in", "not_in"]
    names: Annotated[list[_Entry], _Entries]


class Tools(_Part):
    match: Literal["in", "not_in"]
    names: Annotated[list[Annotated[_Entry, AfterValidator(_tool)]], _Entries]


class Form(_Part):
    """The fields of a policy that needs no Cedar."""

    about: Literal["actions", "messages", "answers"]
    effects: Annotated[list[EffectType], Field(max_length=10)]
    labels: Labels
    targets: Targets | None
    tools: Tools | None
    agents: Names | None
    groups: Names | None
    more_than: Annotated[int, Field(ge=1, le=1000)] | None
    result: Literal["block", "ask", "clean"]
    approver: _Entry | None
    title: Annotated[str, Field(max_length=100), AfterValidator(_plain)]
    what: Annotated[str, Field(max_length=160), AfterValidator(_plain)]
    why: Annotated[str, Field(max_length=170), AfterValidator(_plain)]
    next: Annotated[str, Field(max_length=168), AfterValidator(_plain)]

    @model_validator(mode="after")
    def _fits_together(self) -> Self:
        if self.about == "actions":
            if not self.effects or len(set(self.effects)) != len(self.effects):
                raise ValueError("a policy about actions needs 1 to 10 different effects")
            if self.result == "clean":
                raise ValueError("only a message or an answer can be cleaned")
            # A path is always whole in an event. Only the name of a package can look like this.
            if self.targets and "install_package" not in self.effects:
                if any(_PART.match(one) for one in self.targets.patterns):
                    raise ValueError(
                        "write the whole path, or */ before it for a folder in any place. "
                        "A tool goes into tools, and a website has no path"
                    )
        elif self.effects or self.targets or self.more_than is not None:
            raise ValueError("effects, targets and more_than are only for actions")
        if self.about == "messages" and self.tools:
            raise ValueError("a message has no tool")
        if (self.result == "ask") != (self.approver is not None):
            raise ValueError("an approver is needed for ask, and only there")
        if self.result == "clean" and self.labels != ["secret"]:
            # Nothing else is ever taken out, so the person would wait for a cleaned version.
            raise ValueError("only passwords and keys can be cleaned out")
        text = to_cedar("x" * 128, self)
        if any(word in text for word in _NOT_ALLOWED):
            raise ValueError(f"a form cannot use the words {' and '.join(_NOT_ALLOWED)}")
        if len(text) > _MOST_LETTERS or sum(map(text.count, "([{")) > _MOST_BRACKETS:
            raise ValueError("the policy gets too long, use fewer or shorter entries")
        return self


def policy_id(title: str, taken: Collection[str]) -> str:
    """Return a free ID for a new policy, such as company.no_payments."""
    letters = unicodedata.normalize("NFKD", title).encode("ascii", "ignore").decode().lower()
    name = re.sub("[^a-z0-9]+", "_", letters).strip("_") or "policy"
    for word in _NOT_ALLOWED:  # the engine would refuse them in the ID as well
        name = name.replace(word, word.replace("_", ""))
    number, end = 1, ""
    while (found := "company." + name[: 120 - len(end)].rstrip("_") + end) in taken:
        number += 1
        end = f"_{number}"
    return found


def to_cedar(policy_id: str, form: Form) -> str:
    """Write the policy. Every value of the form goes through _text."""
    notes = {"id": _ID.validate_python(policy_id), "title": form.title}
    notes["on_deny"] = _RESULTS[form.result]
    if form.approver is not None:
        notes["approver"] = form.approver
    notes |= {"what": form.what, "why": form.why, "next": form.next}
    lines = [f"@{name}({_text(value)})" for name, value in notes.items()]

    kinds = {"messages": ["submit_prompt"], "answers": ["receive_result"]}
    actions = [f"Pharos::Action::{_text(one)}" for one in kinds.get(form.about, form.effects)]
    where = f"== {actions[0]}" if len(actions) == 1 else f"in {_list(actions)}"
    lines.append(f"forbid (principal, action {where}, resource)")

    # All conditions must fit. "in" becomes when, and "not_in" becomes unless.
    if form.labels:
        # A message or an answer is judged by what was found in itself. For an action,
        # everything counts that the session has touched before.
        labels = "context.labels" if form.about == "actions" else "resource.labels"
        lines.append(_when(f"{labels}.containsAny({_texts(form.labels)})"))
    if form.targets:
        lines.append(_targets(form.targets, form.effects))
    if form.tools:
        lines.append(_when(_tools(form.tools.names), form.tools.match))
    if form.agents:
        names = f"{_texts(form.agents.names)}.contains(context.agent_product)"
        lines.append(_when(names, form.agents.match))
    if form.groups:
        groups = _list(f"Pharos::Group::{_text(one)}" for one in dict.fromkeys(form.groups.names))
        lines.append(_when(f"principal in {groups}", form.groups.match))
    if form.more_than is not None:
        # Each effect is compared with its own number, not with the sum.
        many = [f"context.recent.{one} > {form.more_than}" for one in form.effects]
        if len(many) > 1:
            many = [f"action == {a} && {b}" for a, b in zip(actions, many, strict=True)]
        lines.append(_when(_any(many)))
    return "\n".join(lines) + ";\n"


@cache
def templates() -> list[dict[str, Any]]:
    """Return the starter templates. One with blanks is no valid form until they are filled."""
    folder = resources.files(__package__) / "templates"
    return [json.loads((folder / f"{name}.json").read_text("utf-8")) for name in _TEMPLATES]


def _targets(targets: Targets, effects: list[EffectType]) -> str:
    places, names = [], []
    for pattern in dict.fromkeys(targets.patterns):
        # A pattern without a slash is a name such as *.example.com, and not a path.
        group = places if re.search(r"[/\\]|^\*+$", pattern) else names
        mails = targets.match == "in" and "send_external" in effects
        group += [f"resource.value like {_text(one)}" for one in _spellings(pattern, mails)]
    if targets.match == "in":
        return _when(_any(places + names))
    # A target that nobody could see is never on the list. Its value is then empty or
    # only a word such as "web search". The name of a tool does not say where it sends
    # to, and the maker of the tool chose it. A tool can be left out with "tools".
    seen = '!["tool", "unknown"].contains(resource.kind) && resource.value != ""'
    if names:
        # Otherwise //evil.test/share/a.example.com would be a part of *.example.com.
        places.append(f'!(resource.value like "//*") && {_group(names)}')
    return _when(f"{seen} &&\n{_group(places)}", "not_in")


def _spellings(pattern: str, mails: bool) -> list[str]:
    """Return every way in which the engine can see what was typed.

    See "One spelling for paths and domains" in docs/contracts.md.
    """
    text = pattern.replace("\\", "/")
    small = text.lower()
    if _DRIVE.match(text):
        return [small[0].upper() + small[1:]]
    if text.startswith("//"):
        return [small]
    # Linux, packages and tools keep capital letters. Everything else is in small ones.
    found = [text, small]
    if "@" in text and "/" not in text:
        name, _, domain = text.rpartition("@")
        found.append(f"{name}@{domain.lower()}")
    elif _HOST.fullmatch(text):
        found = [one.rstrip(".") for one in found]
        # A mail to somebody there goes there as well. But a website on a list of exceptions
        # must not open the way to everybody who has a mailbox there, such as at gmail.com.
        if mails and not text.startswith("*"):
            found.append("*@" + found[1])
    return list(dict.fromkeys(found))


def _tools(names: Iterable[str]) -> str:
    alone, servers, pairs = [], [], []
    for name in dict.fromkeys(names):
        server, slash, tool = name.rpartition("/")
        if not slash:
            alone.append(name)
        elif tool == "*":
            servers.append(server)
        else:
            pairs.append(
                f"context.mcp_server == {_text(server)} && context.tool_name == {_text(tool)}"
            )
    found = []
    if alone:
        found.append(f"!(context has mcp_server) && {_texts(alone)}.contains(context.tool_name)")
    if servers:
        found.append(f"context has mcp_server && {_texts(servers)}.contains(context.mcp_server)")
    if pairs:
        found.append(f"context has mcp_server && {_group(pairs)}")
    return _any(found)


def _when(condition: str, match: str = "in") -> str:
    inside = condition.replace("\n", "\n  ")
    return f"{'when' if match == 'in' else 'unless'} {{\n  {inside}\n}}"


def _any(conditions: list[str]) -> str:
    return " ||\n".join(conditions)


def _group(conditions: list[str]) -> str:
    if len(conditions) == 1:
        return conditions[0]
    inside = _any(conditions).replace("\n", "\n  ")
    return f"(\n  {inside}\n)"


def _list(items: Iterable[str]) -> str:
    items = list(items)
    line = f"[{', '.join(items)}]"
    return line if len(line) <= 80 else "[\n  " + ",\n  ".join(items) + "\n]"


def _texts(values: Iterable[str | Label]) -> str:
    return _list(_text(one) for one in dict.fromkeys(values))


def _text(value: str) -> str:
    """Write a value as a Cedar text. Signs that nobody can see are written as numbers.

    It is right for a pattern after like as well. A * stands for any letters there, and
    a backslash is written as two, so it can never turn the * after it into a plain one.
    """
    return '"' + "".join(map(_sign, value)) + '"'


def _sign(one: str) -> str:
    if one in '"\\':
        return "\\" + one
    return one if one.isprintable() else f"\\u{{{ord(one):x}}}"
