"""Work out what Python code would do. The code is only read as a tree, never compiled and
never run, and nothing that it names is imported.

The reader goes through the statements in their order, like Python would, but with values
that are known, partly known or unknown. Every branch counts, because nobody knows which
one is taken. Only a few functions on plain constants are worked out (constants.py). What
stays unknown is said: as an unknown target, or with complete=False.
"""

import ast
import builtins
import re
import sys
from collections.abc import Iterator
from dataclasses import dataclass, field
from itertools import count, product
from typing import Any

from . import constants, packages, sql
from . import python_library as library
from .base import Category, Found, Part, Report, Severity
from .constants import HOLE, TooMuch

_MAX_TEXT = 200_000  # code points
_MAX_STEPS = 60_000  # expressions and statements
_MAX_CHOICES = 8  # different values of one expression
_MAX_ROUNDS = 256  # of one loop
_MAX_CALLS = 12  # functions inside each other
_MAX_INSIDE = 5  # code in a text in code
_MAX_EFFECTS = 1000
_MAX_ITEMS = 20_000  # in one list


class _Stop(Exception):
    """The code is too much work."""


# Values. A text, a number, a list and so on stand for themselves.


@dataclass(eq=False)
class Unknown:
    """Any value. origin says where it came from, when that matters: a file or the web."""

    origin: tuple[str, str] | None = None


UNKNOWN = Unknown()
MORE = Unknown()  # in a list or table: something else is in there too, at any place


@dataclass(eq=False)
class Either:
    """One of several values, inside of a list or a table."""

    options: "Values"


@dataclass(eq=False)
class Ref:
    """Something of Python or of a package: a module, a function or an object.

    An object is named after the call that made it: sqlite3.connect() is a connection.
    """

    name: str
    made: "Args | None" = None
    node: Any = None  # where the code names it, for a function that does something risky


@dataclass(eq=False)
class FilePath:
    """A pathlib.Path."""

    text: str


@dataclass(eq=False)
class Function:
    """A function that the code defines."""

    node: Any
    scope: "Scope"
    called: bool = False
    cut: bool = False  # a call was left out, because there were too many inside each other
    owner: "Class | None" = None


@dataclass(eq=False)
class Class:
    """A class that the code defines."""

    name: str
    names: dict[str, "Values"]
    bases: list[Any]


@dataclass(eq=False)
class Instance:
    """An object of such a class."""

    kind: Class
    fields: dict[str, "Values"] = field(default_factory=dict)


@dataclass(eq=False)
class Method:
    """A method together with its object."""

    owner: Any
    name: str


@dataclass(eq=False)
class Later:
    """A function with some of its arguments, such as functools.partial."""

    function: Any
    args: "Args"


@dataclass(eq=False)
class Names:
    """The names of a module or of the program, as a table: vars(os), globals()"""

    of: Any


Values = tuple[Any, ...]  # what an expression can be. Never empty


@dataclass
class Args:
    """The arguments of one call."""

    places: list[Values] = field(default_factory=list)
    names: dict[str, Values] = field(default_factory=dict)
    more: bool = False  # there are some that nobody can see
    carries: bool = False  # for a web session: its headers hold something unknown

    def get(self, place: int, *names: str) -> Values | None:
        """Return one argument, or None when it is not there."""
        if 0 <= place < len(self.places):
            return self.places[place]
        found = next((self.names[name] for name in names if name in self.names), None)
        return (UNKNOWN,) if found is None and self.more else found

    def all(self) -> Iterator[Any]:
        """Every value in every argument."""
        for values in [*self.places, *self.names.values()]:
            yield from values


@dataclass(eq=False)
class Scope:
    """The names of a function, a class or the program."""

    names: dict[str, Values]
    parent: "Scope | None" = None
    outside: set[str] = field(default_factory=set)  # global and nonlocal
    returns: list[Any] = field(default_factory=list)
    yields: list[Any] = field(default_factory=list)
    stars: list[str] = field(default_factory=list)  # from os import *


_END = "end"  # a block that ended with return, break or continue
_SIGNS = {
    ast.Add: "+", ast.Sub: "-", ast.Mult: "*", ast.Div: "/", ast.FloorDiv: "//", ast.Mod: "%",
    ast.Pow: "**", ast.LShift: "<<", ast.RShift: ">>", ast.BitAnd: "&", ast.BitOr: "|",
    ast.BitXor: "^", ast.Eq: "==", ast.NotEq: "!=", ast.Lt: "<", ast.Gt: ">", ast.LtE: "<=",
    ast.GtE: ">=", ast.In: "in", ast.NotIn: "not in",
}  # fmt: skip
_BUILTINS = set(
    "abs all any ascii bin bool breakpoint bytearray bytes callable chr classmethod compile "
    "complex delattr dict dir divmod enumerate eval exec exit filter float format frozenset "
    "getattr globals "
    "hasattr hash help hex id input int isinstance issubclass iter len list locals map max "
    "memoryview min next object oct open ord pow print property quit range repr reversed round set "
    "setattr slice sorted staticmethod str sum super tuple type vars zip __import__ execfile "
    "reload unicode raw_input xrange".split()
)
_ESCAPES = set(
    "__globals__ __builtins__ __subclasses__ __bases__ __mro__ __code__ __loader__ __spec__ "
    "__getattribute__ __reduce__ __closure__ f_globals f_builtins f_locals gi_frame cr_frame "
    "tb_frame".split()
)
_HOST = re.compile(r"\s*[A-Za-z][A-Za-z0-9+.-]*://([^/?#\\]*)([^\r\n]*)", re.S)
_METADATA = re.compile(
    r"169\.254\.169\.254|metadata\.google\.internal|100\.100\.100\.200|fd00:ec2::254"
)
_INSIDE = re.compile(r"(10|127)\.\d|192\.168\.|172\.(1[6-9]|2\d|3[01])\.")
_WHOLE_DISK = re.compile(
    r"[/\\~.]*|[A-Za-z]:[/\\]*|~[/\\]?|/(home|Users|etc|usr|var|bin|boot)/?|/\*|~/\*"
)


class _Reader:
    """Read one text and collect what it does."""

    def __init__(self) -> None:
        self.effects: dict[tuple[str, str, str], tuple[str, bool]] = {}
        self.found: dict[tuple[str, int | None], Found] = {}
        self.complete = True
        self.steps = 0
        self.calls = 0
        self.inside = 0
        self.guessing = False  # the code at hand may never run
        self.functions: list[Function] = []
        self.active: list[Any] = []
        self.decoded: list[str] = []
        self.loops = 0
        self.place: tuple[int, int] | None = None  # of the text around the one at hand
        self.lines: list[int] = [0]
        self.source: list[str] = [""]
        self.known_packages: set[str] = set()
        self.trees: list[tuple[Any, Scope]] = []  # every text that was read
        self.seen: set[int] = set()  # the nodes that were read
        self.thorough = False  # read every statement once, whatever comes before it
        self.loose: dict[int, Ref] = {}  # risky functions that were named and not called yet
        self.settled: set[int] = set()  # the nodes of those that were called
        self.quiet = 0  # above zero while a name only stands for a type
        self.unsure = 0  # above zero while nobody knows whether the code at hand runs
        self.bytes_changed = False  # a bytearray is a constant here, so its changes get lost

    # Results

    def add(
        self, typ: str, kind: str, value: str, certainty: str = "exact", label: bool = False
    ) -> None:
        if value == "" or len(value) > 8192:
            kind, value = "unknown", ""
        if self.guessing or value == "":
            certainty = max(certainty, "partial")  # in the order of the alphabet
        before, labelled = self.effects.get((typ, kind, value), ("exact", label))
        if len(self.effects) >= _MAX_EFFECTS:
            self.complete = False
            return
        self.effects[typ, kind, value] = max(before, certainty), labelled and label

    def unreadable(self) -> None:
        self.complete = False
        self.add("execute", "unknown", "", "unknown")

    def note(
        self, category: Category, severity: Severity, note: str, sure: float, node: Any
    ) -> None:
        start, length = self._place(node)
        self.found.setdefault((note, start), Found(category, severity, sure, note, start, length))

    def _place(self, node: Any) -> tuple[int | None, int | None]:
        if self.place is not None:
            return self.place
        if not hasattr(node, "end_lineno") or node.end_lineno is None:
            return None, None
        start = self._offset(node.lineno, node.col_offset)
        end = self._offset(node.end_lineno, node.end_col_offset)
        return (start, end - start) if end > start else (None, None)

    def _offset(self, line: int, column: int) -> int:
        """The tree counts bytes inside of a line. Pharos counts code points."""
        text = self.source[line - 1] if line <= len(self.source) else ""
        return self.lines[line - 1] + len(text.encode()[:column].decode("utf-8", "ignore"))

    def report(self) -> Report:
        effects = [
            {
                "type": typ,
                "target": {
                    "kind": kind,
                    "value": value,
                    "labels": ["untrusted_content"] if labelled else [],
                },
                "certainty": certainty,
            }
            for (typ, kind, value), (certainty, labelled) in self.effects.items()
        ]
        return Report(list(self.found.values()), effects, self.complete)

    # Texts with code

    def program(self, text: str) -> None:
        """Read the outermost text."""
        tree = self._parse(text)
        if tree is None:
            return
        self.source = re.split(r"(?<=\n)|(?<=\r)(?!\n)", text)
        self.lines, total = [], 0
        for line in self.source:
            self.lines.append(total)
            total += len(line)
        scope = Scope({})
        self.trees.append((tree, scope))
        try:
            self.block(tree.body, scope)
            self._never_called()
            self._left_out()
        except (_Stop, RecursionError):
            self.unreadable()

    def _parse(self, text: str) -> Any:
        if len(text) > _MAX_TEXT:
            self.unreadable()
            return None
        # str.encode fails for half of a sign, and the parser for a zero character
        try:
            return ast.parse(text)
        except (SyntaxError, ValueError, MemoryError, RecursionError):
            pass
        try:
            return ast.parse(self._notebook(text))
        except (SyntaxError, ValueError, MemoryError, RecursionError):
            self.unreadable()
            return None

    def _notebook(self, text: str) -> str:
        """Notebooks have lines for a shell: !ls and %pip install x"""

        def line(found: re.Match[str]) -> str:
            command = found[3] if found[2] == "!" or found[3].startswith("pip") else ""
            return (
                found[1] + f"__import__('os').system({command!r})" if command else found[1] + "pass"
            )

        return re.sub(r"^([ \t]*)([!%])%?([^\n]*)$", line, text, flags=re.M)

    def inner(self, text: Any, scope: Scope, node: Any) -> None:
        """Read code that stands in a text: exec("...")"""
        if isinstance(text, bytes):
            text = text.decode("utf-8", "replace")
        if self.inside >= _MAX_INSIDE:
            self.unreadable()
            return
        tree = self._parse(text)
        if tree is None:
            return
        before, self.place = self.place, self._place(node)
        self.trees.append((tree, scope))
        self.inside += 1
        self.block(tree.body, scope)
        self.inside -= 1
        self.place = before

    def _never_called(self) -> None:
        """Read the functions that nobody calls here. Somebody else could."""
        self.guessing = True
        self.unsure += 1
        for function in self.functions:  # the list can still grow
            if not function.called:
                self.run(function, Args(more=True), None)
        # A risky function was named, and nobody saw where it went.
        for one in list(self.loose.values()):
            self.known(one, Args(more=True), one.node)

    def _left_out(self) -> None:
        """Read what the way through the code did not reach, such as the rest after a return.

        The reader can be wrong about the way, so no part of the code may stay unread.
        """
        self.thorough = True
        for tree, scope in self.trees:
            if self._unread(tree):
                self.block(tree.body, scope)
        done: set[int] = set()
        while waiting := [
            one
            for one in self.functions
            if id(one.node) not in done and (one.cut or self._unread(one.node))
        ]:
            for function in waiting:
                done.add(id(function.node))
                self._body(function, Scope(self.bind(function, Args(more=True)), function.scope))
        if any(self._unread(tree) for tree, _ in self.trees):
            self.complete = False

    def _unread(self, tree: Any) -> bool:
        return any(
            isinstance(node, ast.expr | ast.stmt) and id(node) not in self.seen
            for node in ast.walk(tree)
        )

    # Statements

    def step(self) -> None:
        self.steps += 1
        if self.steps > _MAX_STEPS:
            raise _Stop

    def block(self, body: list[Any], scope: Scope) -> str | None:
        """Go through statements. Return _END when the rest of a loop or function is left out."""
        for node in body:
            self.step()
            self.seen.add(id(node))
            if self.statement(node, scope) == _END and not self.thorough:
                return _END
        return None

    def statement(self, node: Any, scope: Scope) -> str | None:
        match node:
            case ast.Expr():
                self.value(node.value, scope)
            case ast.Assign():
                values = self.value(node.value, scope)
                for target in node.targets:
                    self.assign(target, values, scope)
            case ast.AnnAssign():
                self.type_only(node.annotation, scope)
                values = self.value(node.value, scope) if node.value else (UNKNOWN,)
                self.assign(node.target, values, scope)
            case ast.AugAssign():
                left, right = self.value(node.target, scope), self.value(node.value, scope)
                same = [one for one in left if isinstance(one, list | dict)]
                for one in same:  # it stays the same list, also under its other names
                    self.collection(one, "update", Args([right]), node)
                rest = tuple(one for one in left if not isinstance(one, list | dict))
                sign = _SIGNS.get(type(node.op), "")
                changed = self.combine(sign, rest, right) if rest else ()
                self.assign(node.target, _choices([*same, *changed]), scope)
            case ast.If():
                return self.branch(node, scope)
            case ast.For() | ast.AsyncFor():
                self.loop(node, scope)
            case ast.While():
                self.widen(node, scope)
                self.value(node.test, scope)
                self.loops += 1
                self.perhaps(node.body, scope)
                self.loops -= 1
                self.block(node.orelse, scope)
            case ast.With() | ast.AsyncWith():
                for item in node.items:
                    manager = self.value(item.context_expr, scope)
                    entered = self.each(manager, "__enter__", node) or manager
                    if item.optional_vars is not None:
                        self.assign(item.optional_vars, entered, scope)
                ended = self.block(node.body, scope)
                return ended
            case ast.Try() | ast.TryStar():
                before = dict(scope.names)
                self.perhaps(node.body, scope)
                self.merge(scope, before)
                for handler in node.handlers:
                    before = dict(scope.names)
                    if handler.type is not None:
                        self.type_only(handler.type, scope)
                    if handler.name:
                        scope.names[handler.name] = (UNKNOWN,)
                    self.perhaps(handler.body, scope)
                    self.merge(scope, before)
                self.perhaps(node.orelse, scope)
                self.block(node.finalbody, scope)
            case ast.Match():
                self.value(node.subject, scope)
                for case in node.cases:
                    before = dict(scope.names)
                    for one in ast.walk(case.pattern):
                        name = getattr(one, "name", None) or getattr(one, "rest", None)
                        if isinstance(name, str):
                            scope.names[name] = (UNKNOWN,)
                        if isinstance(one, ast.expr):
                            self.value(one, scope)
                    if case.guard is not None:
                        self.value(case.guard, scope)
                    self.perhaps(case.body, scope)
                    self.merge(scope, before)
            case ast.FunctionDef() | ast.AsyncFunctionDef():
                self.define(node, scope)
            case ast.ClassDef():
                self.define_class(node, scope)
            case ast.Return():
                scope.returns += self.value(node.value, scope) if node.value else (None,)
                return _END
            case ast.Import():
                for alias in node.names:
                    name = alias.name if alias.asname else alias.name.split(".")[0]
                    self.used(alias.name)
                    scope.names[alias.asname or name] = (_ref(name),)
            case ast.ImportFrom():
                self.import_from(node, scope)
            case ast.Global() | ast.Nonlocal():
                scope.outside.update(node.names)
            case ast.Raise() | ast.Assert():
                for child in ast.iter_child_nodes(node):
                    if isinstance(child, ast.expr):
                        self.value(child, scope)
            case ast.Delete():
                for target in node.targets:
                    self.delete(target, scope)
            case ast.Break() | ast.Continue():
                return _END
        return None

    def perhaps(self, body: list[Any], scope: Scope) -> str | None:
        """Read statements of which nobody knows whether they run."""
        self.unsure += 1
        ended = self.block(body, scope)
        self.unsure -= 1
        return ended

    def delete(self, target: Any, scope: Scope) -> None:
        """Read what a del names. The value is kept, because nobody knows if the del runs."""
        self.seen.add(id(target))
        if isinstance(target, ast.Subscript):
            for owner in self.value(target.value, scope):
                if isinstance(owner, list):
                    self.forget(owner)
        for child in ast.iter_child_nodes(target):
            if isinstance(target, ast.Tuple | ast.List) and isinstance(child, ast.expr):
                self.delete(child, scope)
            elif isinstance(child, ast.expr):
                self.value(child, scope)

    def branch(self, node: ast.If, scope: Scope) -> str | None:
        test = self.value(node.test, scope)
        known = len(test) == 1 and isinstance(test[0], bool)
        before = dict(scope.names)
        runs, not_run = (test[0], not test[0]) if known else (False, False)
        first = (self.block if runs else self.perhaps)(node.body, scope)
        after = scope.names
        scope.names = dict(before)
        second = (self.block if not_run else self.perhaps)(node.orelse, scope)
        if known and first != second:
            # Both were read, but only one of them says how it goes on.
            taken = test[0]
            scope.names = after if taken else scope.names
            return first if taken else second
        if first == _END and second == _END:
            return _END
        if known:
            scope.names = after if test[0] else scope.names
        elif first != _END:
            self.merge(scope, after)
        return None

    def merge(self, scope: Scope, other: dict[str, Values]) -> None:
        """After a branch, a name can have the values of both sides."""
        for name, values in other.items():
            now = scope.names.get(name)
            if now is None:
                scope.names[name] = values
            elif now is not values:
                scope.names[name] = _choices([*now, *values])

    def most_rounds(self) -> int:
        """How many rounds of a known loop are followed. After that one unknown item stands
        for all others. Code with much work gets fewer, so that all of it can be read."""
        return _MAX_ROUNDS if self.steps < _MAX_STEPS // 4 else 8

    def widen(self, node: Any, scope: Scope) -> None:
        """Before a loop of which nobody knows the rounds: what it changes can be anything."""
        for one in ast.walk(node):
            if (
                isinstance(one, ast.Name)
                and isinstance(one.ctx, ast.Store)
                and one.id in scope.names
            ):
                scope.names[one.id] = _choices([*scope.names[one.id], UNKNOWN])

    def loop(self, node: ast.For | ast.AsyncFor, scope: Scope) -> None:
        values = self.value(node.iter, scope)
        self.loops += 1
        for value in values:
            items = self.items(value)
            known = bool(items) and len(items or []) <= self.most_rounds()
            if not known:
                self.widen(node, scope)
                items = [*(items or [])[:16], self.item(value)]
            for item in items or []:
                self.assign(node.target, (item,), scope)
                (self.block if known else self.perhaps)(node.body, scope)
            if known and len(self.items(value) or []) > len(items or []):
                # The loop put more into its own list.
                self.assign(node.target, (UNKNOWN,), scope)
                self.perhaps(node.body, scope)
        self.loops -= 1
        self.block(node.orelse, scope)

    def items(self, value: Any) -> list[Any] | None:
        """Return what a loop would go through, when that is known."""
        if isinstance(value, list | tuple):
            return list(value)
        if isinstance(value, dict | bytes) or (isinstance(value, str) and HOLE not in value):
            return list(value)
        if isinstance(value, Ref) and value.name in ("os.listdir()", "os.scandir()", "os.walk()"):
            return [self.item(value)]
        if isinstance(value, Ref) and value.name in ("glob.glob()", "glob.iglob()"):
            return [self.item(value)]
        if isinstance(value, Method) and isinstance(value.owner, FilePath):
            return [self.item(value)]
        if isinstance(value, Instance):
            each = self.each((value,), "__iter__", None)
            if len(each) == 1 and isinstance(each[0], list):
                return each[0]
        return None

    def item(self, value: Any) -> Any:
        """Return one unknown item of something."""
        if isinstance(value, Ref) and value.made is not None:
            first = (
                next((_path(one) for one in value.made.places[0]), None)
                if value.made.places
                else "."
            )
            first = first if isinstance(first, str) else HOLE
            if value.name in ("glob.glob()", "glob.iglob()"):
                return re.sub(r"[*?\[].*", HOLE, first, flags=re.S)
            if value.name == "os.walk()":
                return (first, [HOLE], [HOLE])
            if value.name == "os.scandir()":
                return FilePath(f"{first}/{HOLE}")
            if value.name == "os.listdir()":
                return HOLE
        if isinstance(value, Method) and isinstance(value.owner, FilePath):
            return FilePath(f"{value.owner.text}/{HOLE}")
        if isinstance(value, Unknown):
            return Unknown(value.origin)
        return UNKNOWN

    def assign(self, target: Any, values: Values, scope: Scope) -> None:
        self.seen.add(id(target))
        match target:
            case ast.Name():
                place: Scope | None = scope
                while target.id in scope.outside and place and place.parent:
                    place = place.parent
                    if target.id in place.names:
                        break
                place = place or scope
                if self.unsure and place is not scope:
                    values = _choices([*place.names.get(target.id, ()), *values])
                place.names[target.id] = values
            case ast.Tuple() | ast.List():
                self._unpack(target.elts, values, scope)
            case ast.Starred():
                self.assign(target.value, (UNKNOWN,), scope)
            case ast.Attribute():
                for owner in self.value(target.value, scope):
                    if isinstance(owner, Instance | Class):
                        names = owner.fields if isinstance(owner, Instance) else owner.names
                        before = names.get(target.attr, ()) if self.unsure else ()
                        names[target.attr] = _choices([*before, *values])
                    elif isinstance(owner, Ref) and "()" in owner.name and owner.made:
                        if target.attr in library.AROUND | library.BODY:
                            owner.made.carries |= _carries(values)
                    elif isinstance(owner, Ref) and not owner.name.endswith("()"):
                        # os.remove = print hides what a later call does
                        self.note(
                            "hidden_code", "medium", "Replaces a function of a module", 0.6, target
                        )
            case ast.Subscript():
                keys = self.value(target.slice, scope)
                for owner in self.value(target.value, scope):
                    if isinstance(owner, dict | list):
                        for key in keys:
                            self.put(owner, key, values, len(keys) == 1)
                    elif isinstance(owner, bytes):
                        self.bytes_changed = True
                    elif isinstance(owner, Names):
                        self.note(
                            "hidden_code", "medium", "Changes names through a table", 0.6, target
                        )
                    elif isinstance(owner, Ref) and owner.name == "os.environ":
                        self.add("write", "record", "environment")
                    elif isinstance(owner, Ref) and owner.made:  # session.headers["a"] = b
                        owner.made.carries |= _carries(values)

    def put(self, owner: Any, key: Any, values: Values, sure: bool) -> None:
        """owner[key] = value"""
        if isinstance(key, slice):
            items = [one for value in values for one in self.items(value) or [self.item(value)]]
            self.forget(owner, items)
        elif isinstance(owner, dict) and _is_key(key):
            before = [owner[key]] if key in owner and (self.unsure or not sure) else []
            owner[key] = _one(_choices([*before, *values]))
        elif isinstance(owner, list) and _is_place(key, owner) and MORE not in owner:
            before = [owner[key]] if self.unsure or not sure else []
            owner[key] = _one(_choices([*before, *values]))
        else:
            self.forget(owner, values)

    def forget(self, owner: Any, extra: Any = ()) -> None:
        """Something in a list or table changed, and nobody knows where. What was in it can
        still be there."""
        extra = list(extra)
        if len(owner) + len(extra) > _MAX_ITEMS:
            raise _Stop
        if isinstance(owner, dict):
            owner |= {_unknown_key(): one for one in [*extra, MORE]}
        else:
            owner += [*extra, MORE] if MORE not in owner else extra

    def _unpack(self, targets: list[Any], values: Values, scope: Scope) -> None:
        found: list[list[Any]] = [[] for _ in targets]
        for value in values:
            items = self.items(value)
            stars = [i for i, one in enumerate(targets) if isinstance(one, ast.Starred)]
            if items is not None and stars:
                first, after = stars[0], len(targets) - stars[0] - 1
                if len(items) >= len(targets) - 1:
                    end = len(items) - after
                    items = [*items[:first], items[first:end], *items[end:]]
            if items is None or len(items) != len(targets):
                items = [self.item(value)] * len(targets)
            for one, item in zip(found, items, strict=True):
                one.append(item)
        for target, choice in zip(targets, found, strict=True):
            if isinstance(target, ast.Starred):
                self.seen.add(id(target))
                target = target.value
            self.assign(target, _choices(choice), scope)

    def import_from(self, node: ast.ImportFrom, scope: Scope) -> None:
        module = node.module or ""
        if node.level:
            self.add("execute", "package", "." * node.level + module, "partial")
        else:
            self.used(module)
        for alias in node.names:
            if alias.name == "*":
                scope.stars.append(module)
            elif node.level:
                scope.names[alias.asname or alias.name] = (UNKNOWN,)
            else:
                scope.names[alias.asname or alias.name] = (_ref(f"{module}.{alias.name}"),)

    def used(self, module: str) -> None:
        """An imported package runs its own code, and nobody sees here what it does."""
        root = module.split(".")[0]
        if root == "antigravity":  # the only part of Python that does something when imported
            self.add("execute", "command", root, "partial")
        if root in sys.stdlib_module_names or root in library.CALM or root in self.known_packages:
            return
        self.known_packages.add(root)
        self.add("execute", "package", root, "partial")

    def define(self, node: Any, scope: Scope) -> None:
        function = Function(node, scope)
        self.functions.append(function)
        around = [one for one in ast.walk(node.args) if isinstance(one, ast.arg)]
        annotations = [node.returns, *(one.annotation for one in around)]
        for one in [*node.args.defaults, *node.args.kw_defaults]:
            if one is not None:
                self.value(one, scope)
        for one in filter(None, annotations):
            self.type_only(one, scope)
        values: Values = (function,)
        for decorator in reversed(node.decorator_list):
            wrapped = self.value(decorator, scope)
            if any(not isinstance(one, Ref) or one.name in _RISKY for one in wrapped):
                values = _choices(
                    result
                    for one in wrapped
                    for result in self.call(one, Args([values]), decorator)
                )
        scope.names[node.name] = values if any(_can_call(one) for one in values) else (function,)

    def define_class(self, node: ast.ClassDef, scope: Scope) -> None:
        inner = Scope({}, scope)
        bases = [one for base in node.bases for one in self.value(base, scope)]
        for keyword in node.keywords:
            self.value(keyword.value, scope)
        self.block(node.body, inner)
        made = Class(node.name, inner.names, bases)
        for values in inner.names.values():
            for one in values:
                if isinstance(one, Function):
                    one.owner = made
        for decorator in node.decorator_list:
            self.value(decorator, scope)
        scope.names[node.name] = (made,)

    # Expressions

    def value(self, node: Any, scope: Scope) -> Values:
        """Return what an expression can be, and collect what working it out does."""
        found = _spread(self._value(node, scope))
        if isinstance(node, ast.Name | ast.Attribute | ast.Subscript | ast.Call):
            found = tuple(self.named(one, node) if isinstance(one, Ref) else one for one in found)
        if self.bytes_changed:
            found = tuple(UNKNOWN if isinstance(one, bytes) else one for one in found)
        return found

    def named(self, one: Ref, node: Any) -> Ref:
        """Remember where the code names a risky function, until it is called."""
        if one.name not in _RISKY or one.node is not None or self.quiet:
            return one
        if id(node) not in self.settled:
            self.loose[id(node)] = one = Ref(one.name, one.made, node)
        return one

    def type_only(self, node: Any, scope: Scope) -> None:
        self.quiet += 1
        self.value(node, scope)
        self.quiet -= 1

    def _value(self, node: Any, scope: Scope) -> Values:
        self.step()
        self.seen.add(id(node))
        match node:
            case ast.Constant():
                return (node.value if node.value is not ... else UNKNOWN,)
            case ast.Name():
                return self.name(node.id, scope)
            case ast.Attribute():
                return _choices(
                    result
                    for owner in self.value(node.value, scope)
                    for result in self.attribute(owner, node.attr, node)
                )
            case ast.Call():
                return self.call_node(node, scope)
            case ast.JoinedStr():
                return self.joined(node, scope)
            case ast.BinOp():
                left, right = self.value(node.left, scope), self.value(node.right, scope)
                return self.combine(_SIGNS.get(type(node.op), ""), left, right)
            case ast.Compare():
                values = [self.value(one, scope) for one in [node.left, *node.comparators]]
                if len(values) == 2:
                    return self.combine(_SIGNS.get(type(node.ops[0]), ""), *values)
                return (UNKNOWN,)
            case ast.BoolOp():
                first = self.value(node.values[0], scope)
                self.unsure += 1
                rest = [one for part in node.values[1:] for one in self.value(part, scope)]
                self.unsure -= 1
                return _choices([*first, *rest])
            case ast.UnaryOp():
                return tuple(_unary(node.op, one) for one in self.value(node.operand, scope))
            case ast.IfExp():
                self.value(node.test, scope)
                self.unsure += 1
                found = [*self.value(node.body, scope), *self.value(node.orelse, scope)]
                self.unsure -= 1
                return _choices(found)
            case ast.List() | ast.Tuple() | ast.Set():
                return self.sequence(node, scope)
            case ast.Dict():
                return (self.table(node, scope),)
            case ast.Subscript():
                return self.subscript(node, scope)
            case ast.Slice():
                parts = [
                    self.value(p, scope) if p else (None,)
                    for p in (node.lower, node.upper, node.step)
                ]
                if all(len(p) == 1 and isinstance(p[0], int | None) for p in parts):
                    return (slice(*(p[0] for p in parts)),)
                return (UNKNOWN,)
            case ast.Lambda():
                for one in [*node.args.defaults, *node.args.kw_defaults]:
                    if one is not None:
                        self.value(one, scope)
                function = Function(node, scope)
                self.functions.append(function)
                return (function,)
            case ast.NamedExpr():
                values = self.value(node.value, scope)
                self.assign(node.target, values, scope)
                return values
            case ast.ListComp() | ast.SetComp() | ast.GeneratorExp():
                parts: list[Values] = []
                known = self.rounds(
                    node.generators, scope, lambda s: parts.append(self.value(node.elt, s))
                )
                return ([_one(one) for one in parts] + ([] if known else [MORE]),)
            case ast.DictComp():
                made: dict[Any, Any] = {}

                def add(inner: Scope) -> None:
                    keys, values = self.value(node.key, inner), self.value(node.value, inner)
                    for key in keys:
                        self.put(made, key, values, len(keys) == 1)

                if not self.rounds(node.generators, scope, add):
                    self.forget(made)
                return (made,)
            case ast.Await() | ast.Starred():
                return self.value(node.value, scope)
            case ast.Yield():
                values = self.value(node.value, scope) if node.value else (None,)
                scope.yields.append(_one(values))
                return (UNKNOWN,)
            case ast.YieldFrom():
                for one in self.value(node.value, scope):
                    scope.yields += self.items(one) or [self.item(one)]
                return (UNKNOWN,)
            case _:
                for child in ast.iter_child_nodes(node):
                    if isinstance(child, ast.expr):
                        self.value(child, scope)
                return (UNKNOWN,)

    def name(self, name: str, scope: Scope) -> Values:
        place: Scope | None = scope
        stars: list[str] = []
        while place is not None:
            if name in place.names:
                return place.names[name]
            stars += place.stars
            place = place.parent
        if name == "__builtins__":
            return (Ref(""),)
        if name == "__file__":
            return (HOLE,)
        for module in stars:
            full = _ref(f"{module}.{name}")
            if full.name in _ALL_KNOWN or module.split(".")[0] in library.SENSITIVE:
                if not hasattr(builtins, name) or full.name in _ALL_KNOWN:
                    return (full,)
        return (Ref(name),) if name in _BUILTINS else (UNKNOWN,)

    def attribute(self, owner: Any, name: str, node: Any) -> Values:
        if name in _ESCAPES:
            self.note(
                "hidden_code", "medium", "Reaches functions through the inside of Python", 0.7, node
            )
            self.unreadable()
        if isinstance(owner, Ref):
            if owner.node is not None:  # os.remove.__name__
                self.loose.pop(id(owner.node), None)
                if name in ("__name__", "__doc__", "__module__", "__qualname__"):
                    return (UNKNOWN,)
            if owner.name == "open()" and name == "name" and owner.made and owner.made.places:
                return owner.made.places[0]
            if name == "__dict__":
                return (Names(owner),)
            return (_ref(f"{owner.name}.{name}" if owner.name else name, owner.made),)
        if isinstance(owner, Instance):
            if name in owner.fields:
                return owner.fields[name]
            if name == "__class__":
                return (owner.kind,)
            if name == "__dict__":
                return (UNKNOWN,)
            for one in _family(owner.kind):
                if isinstance(one, Class) and name in one.names:
                    return tuple(
                        Method(owner, name) if isinstance(value, Function) else value
                        for value in one.names[name]
                    )
                if isinstance(one, Ref):
                    return (_ref(f"{one.name}().{name}"),)
            return (UNKNOWN,)
        if isinstance(owner, Class):
            for one in _family(owner):
                if isinstance(one, Class) and name in one.names:
                    return one.names[name]
            return (UNKNOWN,)
        if isinstance(owner, FilePath):
            if name in ("name", "stem", "suffix"):
                return (re.split(r"[/\\]", owner.text)[-1] if name == "name" else HOLE,)
            if name == "parent":
                return (FilePath(re.sub(r"[/\\]?[^/\\]*$", "", owner.text) or "."),)
        if (
            isinstance(owner, Unknown)
            and owner.origin
            and name in ("text", "content", "data", "read")
        ):
            return (Method(owner, name) if name == "read" else owner,)
        return (Method(owner, name),)

    def joined(self, node: ast.JoinedStr, scope: Scope) -> Values:
        parts: list[Values] = []
        for one in node.values:
            if isinstance(one, ast.FormattedValue):
                self.seen.add(id(one))
                spec = self.value(one.format_spec, scope)[0] if one.format_spec else ""
                spec = spec if isinstance(spec, str) else "9999"
                parts.append(tuple(_write(value, spec) for value in self.value(one.value, scope)))
            else:
                parts.append(self.value(one, scope))
        return _choices(_limit("".join(map(str, chosen))) for chosen in _products(parts))

    def combine(self, sign: str, left: Values, right: Values) -> Values:
        found = []
        for a, b in _products([left, right]):
            if sign == "/" and (isinstance(a, FilePath) or isinstance(b, FilePath)):
                found.append(FilePath(_join_paths([_path(a), _path(b)])))
                continue
            if sign == "+" and (isinstance(a, str) or isinstance(b, str)):
                a, b = _write(a), _write(b)
            elif sign == "%" and isinstance(a, str):
                b = tuple(map(_write_or_keep, b)) if isinstance(b, tuple) else _write_or_keep(b)
            if isinstance(a, list) and isinstance(b, list) and sign in ("|", "&", "-", "^"):
                a, b, sign = a, [MORE, *b], "+"  # sets, and nobody asks what is left out
            elif isinstance(a, list | dict) or isinstance(b, list | dict):
                if sign not in ("+", "*", "|", "%"):
                    found.append(UNKNOWN)  # a comparison can be wrong when a change was missed
                    continue
            try:
                found.append(constants.operate(sign, a, b))
            except TooMuch:
                found.append(UNKNOWN)
        return _choices(found)

    def sequence(self, node: Any, scope: Scope) -> Values:
        parts: list[Any] = []
        for one in node.elts:
            values = self.value(one, scope)
            if isinstance(one, ast.Starred):
                for value in values:
                    items = self.items(value)
                    parts += [(item,) for item in items] if items is not None else [(MORE,)]
                if len(values) > 1:
                    parts.append((MORE,))
            else:
                parts.append(values)
        if isinstance(node, ast.Tuple) and len(parts) < 10:
            return tuple(tuple(chosen) for chosen in _products(parts))
        found = [_one(one) for one in parts]
        return (tuple(found) if isinstance(node, ast.Tuple) else found,)

    def table(self, node: ast.Dict, scope: Scope) -> dict[Any, Any]:
        made: dict[Any, Any] = {}
        for key, value in zip(node.keys, node.values, strict=True):
            values = self.value(value, scope)
            if key is None:
                self.collection(made, "update", Args([values]), node)
                continue
            keys = self.value(key, scope)
            for one in keys:
                self.put(made, one, values, len(keys) == 1)
        return made

    def subscript(self, node: ast.Subscript, scope: Scope) -> Values:
        found: list[Any] = []
        for owner in self.value(node.value, scope):
            for key in self.value(node.slice, scope):
                found += self.pick(owner, key, scope, node)
        return _choices(found)

    def pick(self, owner: Any, key: Any, scope: Scope, node: Any) -> Values:
        """owner[key]"""
        if isinstance(owner, Names):
            if not isinstance(key, str) or HOLE in key:
                self.chosen_late(node)
                return (UNKNOWN,)
            if isinstance(owner.of, Scope):
                return self.name(key, owner.of)
            return self.attribute(owner.of, key, node)
        if isinstance(owner, Ref):
            if owner.name == "sys.modules" and isinstance(key, str):
                return (_ref(key),)
            if owner.name == "os.environ":
                self.add("read", "record", "environment")
                return (HOLE,)
            return (UNKNOWN,)
        if isinstance(owner, dict):
            if _is_key(key) and key in owner:
                return _choices([owner[key], *_uncertain(owner)])
            # Nobody knows which one, so it can be each of them.
            return _choices([*owner.values(), UNKNOWN])
        if isinstance(owner, list | tuple) and (MORE in owner or not isinstance(key, int | slice)):
            return (list(owner),) if isinstance(key, slice) else _choices([*owner, UNKNOWN])
        if isinstance(owner, str) and HOLE in owner:
            return (owner[::-1],) if key == slice(None, None, -1) else (HOLE,)
        if isinstance(owner, str | bytes | list | tuple) and isinstance(key, int | slice):
            try:
                return (owner[key],)
            except (IndexError, ValueError, TypeError):
                return (UNKNOWN,)
        return (Unknown(owner.origin),) if isinstance(owner, Unknown) else (UNKNOWN,)

    def rounds(self, generators: list[Any], scope: Scope, do: Any) -> bool:
        """Go through the loops of a comprehension. Return whether all of them are known."""
        inner = Scope({}, scope)

        def go(number: int) -> bool:
            if number == len(generators):
                self.step()
                do(inner)
                return True
            one, known = generators[number], True
            for value in self.value(one.iter, inner):
                items = self.items(value)
                if not items or len(items) > self.most_rounds():
                    items, known = [*(items or [])[:16], self.item(value)], known and items == []
                for item in items:
                    self.assign(one.target, (item,), inner)
                    tests = [self.value(test, inner) for test in one.ifs]
                    if any(test == (False,) for test in tests) and not self.thorough:
                        continue
                    known = known and all(test == (True,) for test in tests)
                    known = go(number + 1) and known
            return known

        return go(0)

    # Calls

    def call_node(self, node: ast.Call, scope: Scope) -> Values:
        functions = self.value(node.func, scope)
        if all(isinstance(one, Ref) and one.name in _ASKS_ONLY for one in functions):
            for one in [*node.args, *(keyword.value for keyword in node.keywords)]:
                self.type_only(one, scope)
            return (UNKNOWN,)
        args = Args()
        for one in node.args:
            values = self.value(one, scope)
            if isinstance(one, ast.Starred):
                items = self.items(values[0]) if len(values) == 1 else None
                if items is None or MORE in items:
                    self.callbacks(Args([values]), node)
                    args.more = True
                else:
                    args.places += [(item,) for item in items]
            else:
                args.places.append(values)
        for keyword in node.keywords:
            values = self.value(keyword.value, scope)
            if keyword.arg is not None:
                args.names[keyword.arg] = values
            elif len(values) == 1 and isinstance(values[0], dict):
                args.names |= {
                    key: (one,) for key, one in values[0].items() if isinstance(key, str)
                }
                args.more = args.more or bool(_uncertain(values[0]))
            else:
                self.callbacks(Args([values]), node)
                args.more = True
        found: list[Any] = []
        for function in functions:
            if isinstance(function, Ref) and function.name in _WITH_SCOPE:
                found += self.with_scope(function.name, args, scope, node)
            else:
                found += self.call(function, args, node)
        return _choices(found)

    def call(self, function: Any, args: Args, node: Any) -> Values:
        """Call one function with the values of its arguments."""
        self.step()
        args.places = [_spread(one) for one in args.places]
        args.names = {key: _spread(one) for key, one in args.names.items()}
        match function:
            case Function():
                return self.run(function, args, node)
            case Later():
                places = [*function.args.places, *args.places]
                names = function.args.names | args.names
                return self.call(function.function, Args(places, names, args.more), node)
            case Class():
                return (self.make(function, args, node),)
            case Instance():
                return self.each((function,), "__call__", node, args) or (UNKNOWN,)
            case Method():
                return self.method(function.owner, function.name, args, node)
            case Ref():
                return self.known(function, args, node)
        self.callbacks(args, node)
        return (UNKNOWN,)

    def run(self, function: Function, args: Args, node: Any) -> Values:
        """Go through a function with these arguments."""
        function.called = True
        if self.thorough or self.calls >= _MAX_CALLS or self.active.count(function.node) >= 2:
            # Nobody knows with what it would have been called. It is read later.
            function.cut = True
            self.callbacks(args, function.node)
            return (UNKNOWN,)
        scope = Scope(self.bind(function, args), function.scope)
        self.calls += 1
        self.active.append(function.node)
        self._body(function, scope)
        self.active.pop()
        self.calls -= 1
        if scope.yields:
            return (scope.yields,)
        return _choices(scope.returns) if scope.returns else (None,)

    def _body(self, function: Function, scope: Scope) -> None:
        if isinstance(function.node, ast.Lambda):
            scope.returns += self.value(function.node.body, scope)
        else:
            self.block(function.node.body, scope)

    def bind(self, function: Function, args: Args) -> dict[str, Values]:
        wanted = function.node.args
        places = [one.arg for one in [*wanted.posonlyargs, *wanted.args]]
        names: dict[str, Values] = dict(zip(places, args.places, strict=False))
        everything = {*places, *(one.arg for one in wanted.kwonlyargs)}
        names |= {key: values for key, values in args.names.items() if key in everything}
        defaults = [
            *zip(places[len(places) - len(wanted.defaults) :], wanted.defaults, strict=True),
            *(
                (one.arg, value)
                for one, value in zip(wanted.kwonlyargs, wanted.kw_defaults, strict=True)
            ),
        ]
        for name, default in defaults:
            if name not in names and default is not None:
                values = self.value(default, function.scope)
                names[name] = _choices([*values, UNKNOWN]) if args.more else values
        for name in everything:
            names.setdefault(name, (UNKNOWN,))
        if wanted.vararg is not None:
            rest = [_one(one) for one in args.places[len(places) :]]
            names[wanted.vararg.arg] = (UNKNOWN,) if args.more else (rest,)
        if wanted.kwarg is not None:
            left = {key: _one(one) for key, one in args.names.items() if key not in everything}
            names[wanted.kwarg.arg] = (UNKNOWN,) if args.more else (left,)
        return names

    def make(self, kind: Class, args: Args, node: Any) -> Any:
        made = Instance(kind)
        self.each((made,), "__init__", node, args)
        return made

    def each(self, owners: Values, name: str, node: Any, args: Args | None = None) -> Values:
        """Call a method of the objects that the code defines."""
        found: list[Any] = []
        for owner in owners:
            if isinstance(owner, Instance):
                for method in self.attribute(owner, name, node):
                    if isinstance(method, Method):
                        found += self.method(owner, name, args or Args(), node)
        return _choices(found) if found else ()

    def callbacks(self, args: Args, node: Any) -> None:
        """A function that is handed to somebody else can be called there, with anything."""
        waiting = [(one, 0) for one in args.all()]
        self.unsure += 1
        for one in args.all():  # heapq.heappush(q, "/") puts something into q
            if isinstance(one, list | dict):
                others = [other for other in args.all() if other is not one]
                items = [item for other in others for item in self.items(other) or []]
                self.forget(one, [*others, *items][:100])
        self._hand_on(waiting, node)
        self.unsure -= 1

    def _hand_on(self, waiting: list[tuple[Any, int]], node: Any) -> None:
        met: set[int] = set()
        while waiting:
            one, depth = waiting.pop()
            if id(one) in met:
                continue
            met.add(id(one))
            if isinstance(one, Either):
                waiting += [(each, depth) for each in one.options]
            elif isinstance(one, Later) or (isinstance(one, Ref) and one.name in _RISKY):
                self.call(one, Args(more=True), node)
            elif isinstance(one, Function) and not one.called:
                self.run(one, Args(more=True), node)
            elif isinstance(one, Ref | Names):
                # A whole module, such as operator.methodcaller("remove", "a")(os)
                self.handed_on(one)
            elif isinstance(one, list | tuple | dict) and depth < 3:
                inside = one.values() if isinstance(one, dict) else one
                waiting += [(each, depth + 1) for each in list(inside)[:100]]

    def handed_on(self, module: Any) -> None:
        name = module.of.name if isinstance(module, Names) and isinstance(module.of, Ref) else ""
        name = module.name if isinstance(module, Ref) else name
        if name in library.SENSITIVE:
            self.add("execute", "command", name, "partial")

    def method(self, owner: Any, name: str, args: Args, node: Any) -> Values:
        if isinstance(owner, Instance):
            for one in _family(owner.kind):
                for function in one.names.get(name, ()) if isinstance(one, Class) else ():
                    if isinstance(function, Function):
                        plain = isinstance(function.node, ast.Lambda) or any(
                            getattr(d, "id", "") == "staticmethod"
                            for d in function.node.decorator_list
                        )
                        places = args.places if plain else [(owner,), *args.places]
                        return self.run(function, Args(places, args.names, args.more), node)
        if isinstance(owner, FilePath):
            return self.path_method(owner, name, args, node)
        if isinstance(owner, list | dict):
            return self.collection(owner, name, args, node)
        if isinstance(owner, str | bytes):
            if isinstance(owner, bytes) and name in _CHANGES_BYTES:
                self.bytes_changed = True
            return self.text_method(owner, name, args)
        if isinstance(owner, Names):
            self.handed_on(owner)
        if isinstance(owner, Function):  # f.__call__()
            return self.run(owner, args, node) if name == "__call__" else (UNKNOWN,)
        if isinstance(owner, Unknown):
            if owner.origin and name in ("read", "decode", "strip", "json", "getvalue"):
                return (owner,)
            return self.by_name(name, args, node, owner)
        self.callbacks(args, node)
        return (UNKNOWN,)

    def text_method(self, owner: Any, name: str, args: Args) -> Values:
        found: list[Any] = []
        keys = list(args.names)
        for chosen in _products([*args.places, *args.names.values()]):
            values = [_write_or_keep(one) for one in chosen[: len(args.places)]]
            names = dict(zip(keys, map(_write_or_keep, chosen[len(args.places) :]), strict=True))
            if name == "join" and isinstance(owner, str) and values and isinstance(values[0], list):
                values = [[_write(one) for one in values[0]]]
            try:
                if args.more:
                    raise TooMuch
                result = constants.method(owner, name, values, names)
            except (
                TooMuch,
                ValueError,
                TypeError,
                LookupError,
                OverflowError,
                AttributeError,  # bytes have no casefold
            ):
                result = HOLE if name in _TEXTS else UNKNOWN
            if name == "decode" and isinstance(result, str):
                self.decoded.append(result)
            found.append(result)
        return _choices(found)

    def collection(self, owner: Any, name: str, args: Args, node: Any) -> Values:
        """A method of a list, a set or a table. Nothing is ever taken out of it, because
        nobody knows whether this code runs, and in which order."""
        first = args.get(0) or (UNKNOWN,)
        given = [one for values in args.places for one in values]
        if name in ("copy", "__copy__", "__iter__"):
            return (owner.copy() if name != "__iter__" else owner,)
        if name == "__getitem__":
            return _choices(one for key in first for one in self.pick(owner, key, Scope({}), node))
        if name == "__setitem__":
            for key in first:
                self.put(owner, key, args.get(1) or (UNKNOWN,), len(first) == 1)
            return (None,)
        if isinstance(owner, dict):
            return self._table_method(owner, name, args, node)
        if name in ("append", "add"):
            if len(owner) >= _MAX_ITEMS:
                raise _Stop
            owner.append(_one(first))
            if self.unsure and MORE not in owner:
                owner.append(MORE)
        elif name in ("extend", "update", "union", "__iadd__", "__ior__"):
            made = owner if name != "union" else owner.copy()
            for one in given:
                items = self.items(one)
                made += [self.item(one), MORE] if items is None else items[:_MAX_ITEMS]
            if len(made) > _MAX_ITEMS:
                raise _Stop
            if self.unsure and MORE not in made:
                made.append(MORE)
            return (made,)
        elif name in ("pop", "popleft"):
            return (owner[0],) if len(owner) == 1 else _choices([*owner, UNKNOWN])
        elif name in ("index", "count", "isdisjoint", "issubset", "issuperset", "__len__"):
            return (UNKNOWN,)
        elif name in ("intersection", "difference", "symmetric_difference"):
            return ([*owner, *given, MORE],)
        else:  # insert, sort, reverse, appendleft, remove, clear and what nobody knows
            self._hand_on([(one, 0) for one in args.all()], node)
            self.forget(owner, [one for one in given if not isinstance(one, int)])
        return (None,)

    def _table_method(self, owner: dict[Any, Any], name: str, args: Args, node: Any) -> Values:
        first = args.get(0) or ()
        if name in ("get", "pop", "setdefault"):
            default = args.get(1, "default") or (None,)
            if name == "setdefault":
                for key in first:
                    if not (_is_key(key) and key in owner):
                        self.put(owner, key, default, len(first) == 1)
            found = [one for key in first for one in self.pick(owner, key, Scope({}), node)]
            if name == "get" and all(_is_key(key) and key in owner for key in first):
                return _choices(found)
            return _choices([*found, *default])
        if name == "keys":
            return (list(owner),)
        if name == "values":
            return (list(owner.values()),)
        if name in ("items", "popitem"):
            pairs = [(key, value) for key, value in owner.items()]
            return (pairs,) if name == "items" else _choices([*pairs, UNKNOWN])
        if name in ("update", "__ior__"):
            for table in first:
                if isinstance(table, dict):
                    for key, value in list(table.items()):
                        self.put(owner, key, (value,), len(first) == 1)
                    if _uncertain(table):
                        self.forget(owner)
                    continue
                items = self.items(table)
                for pair in items or []:
                    if isinstance(pair, tuple | list) and len(pair) == 2 and MORE not in pair:
                        self.put(owner, pair[0], (pair[1],), len(first) == 1)
                    else:
                        self.forget(owner)
                if items is None:
                    self.forget(owner, [self.item(table)])
            for key, values in args.names.items():
                self.put(owner, key, values, True)
            if args.more:
                self.forget(owner)
        elif name not in ("clear", "__len__", "__contains__"):
            self.callbacks(Args([(owner,), *args.places], args.names, args.more), node)
            return (UNKNOWN,)
        return (None,)

    def path_method(self, owner: FilePath, name: str, args: Args, node: Any) -> Values:
        text = owner.text
        if name in ("unlink", "rmdir"):
            self.target("delete", "path", (text,), node)
        elif name in ("write_text", "write_bytes", "mkdir", "touch", "symlink_to", "hardlink_to"):
            self.target("write", "path", (text,), node)
        elif name in ("rename", "replace", "move", "move_into"):
            self.target("delete", "path", (text,), node)
            self.target("write", "path", args.get(0, "target") or (UNKNOWN,), node)
        elif name in ("copy", "copy_into"):
            self.target("read", "path", (text,), node)
            self.target("write", "path", args.get(0, "target") or (UNKNOWN,), node)
        elif name in ("read_text", "read_bytes"):
            self.target("read", "path", (text,), node)
            return (Unknown(("path", text)),)
        elif name in ("chmod", "lchmod"):
            self.target("change_permissions", "path", (text,), node)
        elif name == "open":
            return self.open((text,), args.get(0, "mode"), node)
        elif name in ("glob", "rglob", "iterdir", "walk"):
            self.target("read", "path", (text,), node)
            return (Method(owner, name),)
        elif name in ("joinpath", "with_name", "with_suffix"):
            if name == "joinpath":
                parts = [_path(_one(one)) for one in args.places]
                return (FilePath(_join_paths([text, *parts])),)
            folder = re.sub(r"[^/\\]*$", "", text)
            name_part = _path(_one(args.places[0])) if args.places else HOLE
            return (FilePath(folder + (name_part if name == "with_name" else HOLE)),)
        elif name in ("as_posix", "__str__", "__fspath__"):
            return (text,)
        elif name in ("resolve", "absolute", "expanduser"):
            return (owner,)
        return (UNKNOWN,)

    # What the functions of Python and of packages do

    def target(
        self, typ: str, kind: str, values: Values, node: Any, certainty: str = "exact"
    ) -> None:
        """Add an effect on whatever the values name."""
        for value in values:
            if isinstance(value, list | tuple):
                self.target(typ, kind, tuple(value[:100]) or (UNKNOWN,), node, certainty)
                continue
            text = _path(value) if kind == "path" else value
            if (
                kind == "path"
                and isinstance(value, Ref)
                and value.name.startswith(_OPEN)
                and typ != "delete"
            ):
                continue  # it is only in memory, or was counted when it was opened
            if not isinstance(text, str):
                self.add(typ, "unknown", "", "partial")
                continue
            if kind == "path" and "://" in text[:12]:
                self.web("GET" if typ == "read" else "POST", (text,), typ != "read", node)
            elif kind == "domain":
                self.host(typ, text, node, certainty)
            elif HOLE in text:
                self.add(typ, kind, _folder(text) if kind == "path" else "", "partial")
            else:
                self.add(typ, kind, text, certainty)
                if typ == "delete" and kind == "path" and _WHOLE_DISK.fullmatch(text):
                    self.note(
                        "destructive", "critical", "Deletes a whole disk or home folder", 0.9, node
                    )

    def host(self, typ: str, text: str, node: Any, certainty: str = "exact") -> str:
        """Add an effect on the machine that a text names. Return its name."""
        address = _HOST.match(text)
        name = (address[1] if address else text).rsplit("@", 1)[-1]
        name = re.sub(r":\d*$", "", name).strip("[]").rstrip(".").lower()
        if HOLE in name:
            left = name.rsplit(HOLE, 1)[1]
            if left.startswith(".") and left.count(".") > 1:
                self.note("data_leaving", "high", "Puts data into the name of a server", 0.7, node)
                self.add("send_external", "domain", left[1:], "partial")
                return left[1:]
            name = ""
        if _METADATA.fullmatch(name):
            note = "Asks the cloud for the keys of this machine"
            self.note("internal_network", "high", note, 0.9, node)
        elif _INSIDE.match(name) and not name.startswith("127."):
            self.note("internal_network", "low", "Calls a machine in the inner network", 0.5, node)
        self.add(typ, "domain", name, certainty, label=typ == "fetch_external")
        return name

    def around(self, args: Args) -> bool:
        """Whether the headers and the like of a request carry something unknown."""
        return "params" in args.names or any(
            _carries(values) for key, values in args.names.items() if key in library.AROUND
        )

    def web(
        self, method: str, address: Values, body: bool, node: Any, carries: bool = False
    ) -> Values:
        """One web request."""
        origin = None
        for one in address:
            if isinstance(one, Ref) and one.name == "urllib.request.Request()" and one.made:
                data = one.made.get(1, "data") not in (None, (None,))
                kept = carries or one.made.carries
                url = one.made.get(0, "url") or (UNKNOWN,)
                self.web(method, url, body or data, node, kept)
                continue
            text = one if isinstance(one, str) else HOLE
            found = _HOST.match(text)
            rest = found[2] if found else ""
            origin = text
            sends = body or method in library.SENDS
            hidden = HOLE in rest or method == "" or carries
            long = re.search(r"[?#]|[^/]{65}", rest) is not None
            known = found[0] if found else HOLE
            if sends:
                name = self.host("send_external", known, node)
                self.add("fetch_external", "domain", name)
                continue
            self.host("fetch_external", known, node)
            if hidden or long:
                self.host("send_external", known, node, "partial")
        return (Unknown(("domain", origin or "")),)

    def open(self, path: Values, mode: Values | None, node: Any) -> Values:
        for one in mode or ("r",):
            text = one if isinstance(one, str) else "r+"
            if not re.search(r"[wax]", text) or "+" in text:
                self.target("read", "path", path, node)
            if re.search(r"[wax+]", text):
                self.target("write", "path", path, node)
        names = [text for text in map(_path, path) if isinstance(text, str)]
        return (Ref("open()", Args([(names[0] if names else UNKNOWN,)])),)

    def known(self, function: Ref, args: Args, node: Any) -> Values:
        name = function.name
        if function.node is not None:
            self.settled.add(id(function.node))
            self.loose.pop(id(function.node), None)
        if name in _SPECIAL:
            result = getattr(self, "do_" + _SPECIAL[name])(name, args, node)
            if result is not None:
                return result
        if name in library.WEB:
            method, place = library.WEB[name]
            if method == "":
                verbs = args.get(0, "method") or (UNKNOWN,)
                method = str(verbs[0]).upper() if isinstance(verbs[0], str) else ""
            body = any(key in library.BODY for key in args.names) or args.more
            saves = name in ("urllib.request.urlretrieve", "wget.download")
            more = len(args.places) > place + 1 and not saves
            if name.endswith((".post", ".put", ".patch", ".urlopen", ".open")) and more:
                body = True
            address = args.get(place, "url", "fullurl") or (UNKNOWN,)
            made = function.made or Args()
            if base := made.get(-1, "base_url"):
                address = tuple(
                    _write(_one(base)) + one if isinstance(one, str) and "://" not in one else one
                    for one in address
                )
            carries = made.carries or more or self.around(args)
            result = self.web(method, address, body, node, carries)
            if saves:
                self.target("write", "path", args.get(1, "filename", "out") or (HOLE,), node)
            return result
        if name in library.PROGRAMS or name in library.SHELLS:
            return self.start(name, args, node)
        if name in constants.FUNCTIONS:
            return self.constant(name, args, node)
        effects = library.FUNCTIONS.get(name)
        if effects is None and (result := self.unbound(name, args, node)) is not None:
            return result
        if effects is None and "()." in name:
            last = name.rsplit(".", 1)[1]
            return self.by_name(last, args, node, function)
        if effects is None:
            self.nobody_knows(name, args, node)
        for does in effects or ():
            self.does(does, args, node)
        if name in library.KEEPS:
            args.carries = self.around(args)
        if effects and any(does.type == "execute" and does.kind == "path" for does in effects):
            self._from_open_file(args)
        self.callbacks(args, node)
        return (Ref(name + "()", args),)

    def unbound(self, name: str, args: Args, node: Any) -> Values | None:
        """Path.unlink(p) and str.join(a, b): a method that gets its object as an argument"""
        kind, _, last = name.rpartition(".")
        rest = Args(args.places[1:], args.names, args.more)
        first = args.get(0) or (UNKNOWN,)
        if kind == "pathlib.Path":
            texts = [text if isinstance(text, str) else HOLE for text in map(_path, first)]
            return _choices(
                one for text in texts for one in self.path_method(FilePath(text), last, rest, node)
            )
        if kind == "object" and last == "__getattribute__":
            return self.do_getattr(name, args, node)
        if kind in ("str", "bytes", "list", "dict", "set", "bytearray"):
            return _choices(one for owner in first for one in self.method(owner, last, rest, node))
        if (
            kind.count(".")
            and "()" not in kind
            and last
            in (
                "connect",
                "connect_ex",
                "sendto",
                "execute",
                "executescript",
            )
        ):
            return self.by_name(last, rest, node, Ref(kind + "()"))
        return None

    def does(self, does: library.Does, args: Args, node: Any) -> None:
        values = args.get(does.place, *does.names) if does.place >= 0 else None
        if values is None:
            if does.default is None and does.place >= 0:
                return
            values = (does.default,)
        certainty = "partial" if does.type == "execute" else "exact"
        if does.kind == "domain":
            values = tuple(
                one[0] if isinstance(one, tuple | list) and one else one for one in values
            )
        self.target(does.type, does.kind, values, node, certainty)

    def _from_open_file(self, args: Args) -> None:
        """pickle.load(open("a.pkl", "rb")) runs what is in the file."""
        for one in args.all():
            if isinstance(one, Ref) and one.name == "open()" and one.made is not None:
                self.target("execute", "path", one.made.places[0], None, "partial")

    def nobody_knows(self, name: str, args: Args, node: Any) -> None:
        root = name.split(".")[0]
        if name in library.QUIET or root in _BUILTINS or not root:
            return
        if root not in library.SENSITIVE:
            self.used(root)
            private = re.search(r"\._[a-z]", name) is not None
            calm = root in library.CALM_PYTHON and not private
            if root in sys.stdlib_module_names and not calm:
                if not name.startswith(library.CALM_PARTS):
                    self.add("execute", "command", name, "partial")
            return
        if name.startswith("os.path."):
            return
        if name == "os.fork":
            if self.loops:
                note = "Starts processes in a loop"
                self.note("resource_abuse", "high", note, 0.8, node)
            return
        if re.match(r"os\.(exec|spawn|posix_spawn)", name):
            place = 1 if "spawn" in name and "posix" not in name else 0
            words = args.get(place + 1) or (UNKNOWN,)
            program = args.get(place) or (UNKNOWN,)
            listed = words[0] if isinstance(words[0], list | tuple) else None
            rest = listed[1:] if listed else [_one(one) for one in args.places[place + 2 :]]
            self.words([program[0], *rest], node)
            return
        self.add("execute", "command", name, "partial")

    def by_name(self, name: str, args: Args, node: Any, owner: Any) -> Values:
        """A method of an object that is not known. Some names say enough."""
        first = args.get(0) or ()
        address = [one for one in first if isinstance(one, str) and "://" in one[:12]]
        whose = owner.name if isinstance(owner, Ref) else ""
        if name in ("execute", "executemany", "executescript", "read_sql", "read_sql_query", "sql"):
            self.database(args, node)
        elif address and name in (
            "get",
            "post",
            "put",
            "patch",
            "delete",
            "head",
            "request",
            "fetch",
        ):
            self.web(name.upper(), tuple(address), any(k in library.BODY for k in args.names), node)
        elif name in library.STARTS:
            # An event loop wants its own object first.
            place = 1 if name in ("subprocess_shell", "subprocess_exec") else 0
            given = Args(args.places[place:], args.names, args.more)
            if name.endswith("_exec"):
                given = Args([([_one(one) for one in given.places],)], args.names, args.more)
            self.start("os.system" if "shell" in name or "output" in name else "", given, node)
        elif name == "runcall":
            return self.do_later(name, args, node)
        elif name in library.RUNS_TEXT and whose.split(".")[0] in _RUNNERS:
            self.add("execute", "command", whose.removesuffix("()"), "partial")
            return self.do_text(name, args, node)
        elif name in library.METHODS:
            for does in library.METHODS[name]:
                if name.startswith("to_") and not args.places and not args.names:
                    continue
                self.does(does, args, node)
        elif isinstance(owner, Unknown) and name in ("system", "popen", "run", "unlink", "rmtree"):
            typ = "delete" if name in ("unlink", "rmtree") else "execute"
            self.target(typ, "path" if typ == "delete" else "command", (HOLE,), node, "partial")
        elif name in ("connect", "connect_ex", "open") and (
            whose.startswith(_SOCKETS) or any(_is_address(one) for one in first)
        ):
            for one in first:
                host = one[0] if isinstance(one, tuple | list) and one else one
                self.target("send_external", "domain", (host,), node)
        elif name in ("create_connection", "create_datagram_endpoint"):
            for one in args.get(1, "remote_addr", "host") or ():
                host = one[0] if isinstance(one, tuple | list) and one else one
                self.target("send_external", "domain", (host,), node)
        elif isinstance(owner, Ref) and owner.made and name in ("set", "update", "add_header"):
            # session.headers.update(...)
            owner.made.carries |= _carries(tuple(args.all()))
        elif whose.startswith("http.client.") or "ConnectionPool()" in whose:
            made = owner.made.get(0, "host") if owner.made else None
            if name in ("send", "putheader", "endheaders"):
                for host in made or (UNKNOWN,):
                    self.target("send_external", "domain", (host,), node)
            if name in ("request", "putrequest", "urlopen"):
                body = args.get(2, "body") is not None and name != "putrequest"
                body = body or args.more or self.around(args)
                method = _one(first) if isinstance(_one(first) if first else None, str) else ""
                path = _write(_one(args.get(1, "url") or ("",)))
                for host in made or (UNKNOWN,):
                    self.web(method.upper(), (f"https://{_write(host)}{path}",), body, node)
            return (Ref(whose.split("()")[0] + "()", owner.made),)
        elif isinstance(owner, Ref) and owner.name.startswith("open()") and name in _READS:
            path = owner.made.places[0][0] if owner.made else UNKNOWN
            return (Unknown(("path", path)) if isinstance(path, str) else UNKNOWN,)
        elif isinstance(owner, Ref) and name == "submit":
            return self.do_later("submit", args, node) or (UNKNOWN,)
        elif isinstance(owner, Ref) and name in (
            "map",
            "imap",
            "imap_unordered",
            "starmap",
            "map_async",
        ):
            return self.do_map("map", args, node) or (UNKNOWN,)
        elif isinstance(owner, Ref) and name in ("apply_async", "apply"):
            return self.do_thread("apply", args, node) or (UNKNOWN,)
        elif whose and whose.split(".")[0] in sys.stdlib_module_names:
            self.nobody_knows(f"{whose.split('()')[0]}.{name}", Args(), node)
        self.callbacks(args, node)
        if isinstance(owner, Ref):
            return (Ref(f"{owner.name.split('().')[0].removesuffix('()')}().{name}()", owner.made),)
        return (Unknown(owner.origin) if isinstance(owner, Unknown) else UNKNOWN,)

    def database(self, args: Args, node: Any) -> None:
        for one in args.get(0, "sql", "query", "operation", "statement") or (UNKNOWN,):
            if isinstance(one, Ref) and one.name.endswith("text()") and one.made:
                self.database(one.made, node)
                continue
            text = one if isinstance(one, str) else HOLE
            report = sql.analyse(text.replace(HOLE, "x")) if text != HOLE else None
            if report is None:
                self.add("write", "record", "", "partial")
                continue
            self.complete = self.complete and report.complete
            for effect in report.effects:
                certainty = "partial" if HOLE in text else effect["certainty"]
                target = effect["target"]
                self.add(effect["type"], target["kind"], target["value"], certainty)
            for found in report.found:
                self.note(found.category, found.severity, found.note, found.confidence, node)

    # Programs that the code starts

    def start(self, name: str, args: Args, node: Any) -> Values:
        shell = args.get(-1, "shell") or (False,)
        place = library.COMMAND_PLACE.get(name, 0)
        first = args.get(place, "args", "cmd", "command") or (UNKNOWN,)
        for one in args.get(2 if name.startswith("subprocess.") else -1, "executable") or ():
            if one is not None:
                self.words([one], node)  # this one runs, whatever the command says
        self._hand_on([(one, 0) for one in args.all()], node)
        if name == "asyncio.create_subprocess_exec":
            first = ([_one(one) for one in args.places],)
        if name in library.SHELLS or shell != (False,):
            first = tuple(
                one[0] if isinstance(one, list) and len(one) == 1 else one for one in first
            )
        if self.loops and name.endswith("Popen"):
            self.note("resource_abuse", "low", "Starts programs in a loop", 0.3, node)
        for one in first:
            if isinstance(one, str):
                self.shell(one, node)
            elif isinstance(one, list | tuple):
                self.words(list(one), node)
            else:
                self.add("execute", "unknown", "", "partial")
        return (Ref(name + "()", args),)

    def shell(self, text: str, node: Any, depth: int = 0) -> None:
        """Read a command for a shell. The edge has a real parser; this is the short way."""
        from . import hidden  # it reads Python in shell texts, and this shell texts in Python

        report = hidden.read(text, self.inside)
        self.complete = self.complete and report.complete
        for effect in report.effects:
            target = effect["target"]
            untrusted = "untrusted_content" in target["labels"]
            self.add(
                effect["type"], target["kind"], target["value"], effect["certainty"], untrusted
            )
        for found in report.found:
            self.note(found.category, found.severity, found.note, found.confidence, node)
        if depth > 3 or len(text) > 20_000:
            self.unreadable()
            return
        for words in packages.commands(text):
            texts = [word.text if word.fixed else HOLE for word in words]
            for number, word in enumerate(texts):
                into = re.fullmatch(r"\d?>>?(.*)", word, re.S)
                if into is not None:
                    name = into[1] or next(iter(texts[number + 1 :]), HOLE)
                    if name not in ("/dev/null", "1", "2"):
                        self.target("write", "path", (name,), node)
            plain = list(texts)
            cut = next((i for i, one in enumerate(plain) if re.match(r"\d?[<>]", one)), len(plain))
            self.words(plain[:cut], node, depth)

    def words(self, words: list[Any], node: Any, depth: int = 0) -> None:
        """Read a command that is already cut into words."""
        texts = []
        for one in words:
            text = _path(one)
            if isinstance(one, Ref) and one.name == "sys.executable":
                text = "python"
            texts.append(text if isinstance(text, str) else HOLE)
        while texts and re.fullmatch(
            r"sudo|doas|env|nohup|time|exec|command|[A-Za-z_]\w*=.*", texts[0], re.S
        ):
            texts = texts[1:]
        if not texts:
            return
        name = re.sub(r"\.(exe|cmd|bat)$", "", re.split(r"[/\\]", texts[0])[-1].lower())
        rest = [one for one in texts[1:] if not one.startswith("-")]
        command = [packages.Word(one, 0, 0, HOLE not in one) for one in texts]
        install = packages.find_install(command)
        if HOLE in texts[0]:
            self.add("execute", "unknown", "", "partial")
        elif install is not None:
            self.install(install, node)
        elif re.fullmatch(r"(python|pypy|py)[0-9.]*w?", name):
            self.python(texts, node)
        elif name in ("sh", "bash", "zsh", "dash", "ksh", "cmd", "powershell", "pwsh"):
            code = next(
                (i for i, one in enumerate(texts) if re.fullmatch(r"-\w*c|/c|-command", one, re.I)),
                0,
            )
            if code and len(texts) > code + 1 and HOLE not in texts[code + 1]:
                self.shell(texts[code + 1], node, depth + 1)
            else:
                self.add(
                    "execute", "path" if rest else "command", rest[0] if rest else name, "partial"
                )
        elif name in ("rm", "rmdir", "unlink", "shred", "del", "erase", "rd"):
            self.target("delete", "path", tuple(rest) or (HOLE,), node)
        elif name in (
            "cat",
            "head",
            "tail",
            "less",
            "more",
            "type",
            "ls",
            "dir",
            "wc",
            "grep",
            "find",
        ):
            if name == "find" and any(re.match(r"-(delete|exec|ok|fprint)", one) for one in texts):
                self.target("delete", "path", (f"{rest[0] if rest else '.'}/{HOLE}",), node)
            self.target("read", "path", tuple(rest) or (".",), node, "partial")
        elif (
            name in ("cp", "mv", "copy", "move", "scp", "rsync")
            and len(rest) > 1
            and name not in ("scp", "rsync")
        ):
            self.target(
                "delete" if name in ("mv", "move") else "read", "path", tuple(rest[:-1]), node
            )
            self.target("write", "path", (rest[-1],), node)
        elif name in ("chmod", "chown", "icacls"):
            self.target("change_permissions", "path", tuple(rest[1:]) or (HOLE,), node)
        elif name in ("curl", "wget"):
            self.curl(name, texts, node)
        elif name in _NETWORK:
            self.add("execute", "command", name, "partial")
            hosts = [
                found[1]
                if (found := re.match(r"(?:[^@\s]+@)?([\w-]+(?:\.[\w-]+)+)", one))
                else HOLE
                for one in rest
                if ":" in one or "." in one
            ]
            self.target("send_external", "domain", tuple(hosts) or (HOLE,), node, "partial")
        elif name in ("crontab", "schtasks", "at", "systemctl", "launchctl", "reg"):
            self.add("change_persistence", "command", name, "partial")
        elif name in (
            "echo",
            "true",
            "false",
            "pwd",
            "date",
            "whoami",
            "uname",
            "hostname",
            "sleep",
            "test",
            "which",
            "cd",
            "clear",
            "cls",
        ):
            self.add("read", "record", "system")
        elif name:
            self.add("execute", "command", name, "partial")

    def curl(self, name: str, texts: list[str], node: Any) -> None:
        """Read the options of curl and wget: what they send, and which files they use."""
        sends = carries = quiet = False
        places: list[str] = []
        waiting = texts[1:][::-1]
        while waiting:
            word = waiting.pop()
            if not word.startswith("-") or word == "-":
                places.append(word)
                continue
            for option, value in _options(name, word, waiting):
                if option in _CURL_SENDS:
                    method = value.upper()
                    sends |= option not in ("X", "request", "method") or method not in _CALM_VERBS
                    file = re.search(r"(?:^|=)[@<]([^;]+)", value)
                    if option in ("T", "upload-file", "post-file", "body-file"):
                        file = re.match(r"(.+)", value)
                    if file is not None and file[1] != "-":
                        self.target("read", "path", (file[1],), node)
                elif option in ("o", "output", "O", "output-document") and value:
                    quiet = True
                    if value not in ("-", "/dev/null"):
                        self.target("write", "path", (value,), node)
                elif option in ("url",):
                    places.append(value)
                elif option in ("K", "config", "i", "input-file"):
                    self.target("read", "path", (value,), node)
                    places.append(HOLE)
                    carries = True
                else:
                    carries |= HOLE in value or value.startswith("@")
        if (
            name == "wget"
            and not quiet
            or any(re.match(r"-\w*O|--remote-name", one) for one in texts)
        ):
            self.target("write", "path", (f"./{HOLE}",), node)
        urls = [one if "://" in one or one == HOLE else "https://" + one for one in places]
        self.web("GET", tuple(urls) or (HOLE,), sends, node, carries)

    def install(self, install: packages.Install, node: Any) -> None:
        for word in install.packages:
            names = re.match(r"@?[\w./-]+", word.text) if word.fixed else None
            self.add("install_package", "package", names[0].lower() if names else "")
            for found in packages.check(install.registry, word):
                self.note(found.category, found.severity, found.note, found.confidence, node)
        if not install.packages:
            self.add("install_package", "package", "project dependencies")

    def python(self, texts: list[str], node: Any) -> None:
        for number, one in enumerate(texts[1:], 1):
            if re.fullmatch(r"-[bBdEiIOPqsSuvx]*c", one):
                code = texts[number + 1] if len(texts) > number + 1 else HOLE
                if HOLE in code:
                    self.add("execute", "unknown", "", "partial")
                else:
                    self.inner(code, Scope({}), node)
                return
            if one == "-m":
                self.add(
                    "execute",
                    "package",
                    texts[number + 1] if len(texts) > number + 1 else "",
                    "partial",
                )
                return
            if not one.startswith("-"):
                self.target("execute", "path", (one,), node, "partial")
                return
        self.add("execute", "command", "python", "partial")

    # Functions that need more than a line in a table

    def constant(self, name: str, args: Args, node: Any) -> Values:
        found: list[Any] = []
        keys = list(args.names)
        for chosen in _products([*args.places, *args.names.values()]):
            values = [_write_or_keep(one, name) for one in chosen[: len(args.places)]]
            names = dict(zip(keys, chosen[len(args.places) :], strict=True))
            if name in ("list", "tuple", "sorted", "reversed", "enumerate") and values:
                items = self.items(chosen[0])
                values[0] = [self.item(chosen[0])] if items is None else items
            if name == "sorted":
                names.pop("key", None)
                names.pop("reverse", None)
            unsure = values and isinstance(values[0], list | dict) and _uncertain(values[0])
            try:
                if args.more or (unsure and name in ("len", "bool", "max", "min")):
                    raise TooMuch
                result = constants.call(name, values, names)
            except TooMuch:
                result = HOLE if name == "str" else UNKNOWN
                if name == "sorted" and values:
                    result = [*values[0], MORE]
            if name in constants.DECODERS and isinstance(result, str | bytes):
                self.decoded.append(
                    result.decode("utf-8", "replace") if isinstance(result, bytes) else result
                )
            found.append(result)
        self._hand_on([(one, 0) for one in args.all()], node)
        return _choices(found)

    def do_open(self, name: str, args: Args, node: Any) -> Values:
        if name == "os.open":
            flags = args.get(1, "flags") or (UNKNOWN,)
            reads = isinstance(flags[0], Ref) and flags[0].name == "os.O_RDONLY"
            return self.open(args.get(0, "path") or (UNKNOWN,), ("r" if reads else "r+",), node)
        path = args.get(0, "file", "name", "filename", "path") or (UNKNOWN,)
        self.open(path, args.get(1, "mode"), node)
        return (Ref("open()" if name in ("open", "io.FileIO") else name + "()", args),)

    def do_text(self, name: str, args: Args, node: Any) -> Values:
        """timeit.timeit("...") and others that run a text as code"""
        for one in args.get(0, "stmt", "source", "code", "statement") or ():
            if isinstance(one, str | bytes | Unknown):
                self.evaluate(one, Scope({}), node)
        self.callbacks(args, node)
        return (Ref(name + "()", args),)

    def do_path(self, name: str, args: Args, node: Any) -> Values:
        parts = [tuple(map(_path, one)) for one in args.places] or [(".",)]
        return tuple(FilePath(_join_paths(list(chosen))) for chosen in _products(parts))

    def do_folder(self, name: str, args: Args, node: Any) -> Values:
        return (FilePath("~") if name.endswith(".home") else FilePath("."),)

    def do_join(self, name: str, args: Args, node: Any) -> Values:
        parts = [tuple(map(_path, one)) for one in args.places]
        return tuple(_join_paths(list(chosen)) for chosen in _products(parts)) or (HOLE,)

    def do_same_path(self, name: str, args: Args, node: Any) -> Values:
        values = args.get(0, "path", "filename") or (UNKNOWN,)
        found = []
        for one in values:
            text = _path(one)
            if not isinstance(text, str):
                found.append(HOLE)
            elif name.endswith("dirname"):
                found.append(re.sub(r"[/\\]?[^/\\]*$", "", text))
            elif name.endswith("basename"):
                found.append(re.split(r"[/\\]", text)[-1])
            else:
                found.append(text)
        return tuple(found)

    def do_getattr(self, name: str, args: Args, node: Any) -> Values:
        found: list[Any] = []
        for owner, key in _products([args.get(0) or (UNKNOWN,), args.get(1) or (UNKNOWN,)]):
            if isinstance(key, str) and HOLE not in key:
                found += self.attribute(owner, key, node)
            else:
                if isinstance(owner, Ref):
                    self.chosen_late(node)
                found.append(UNKNOWN)
        return _choices(found)

    def chosen_late(self, node: Any) -> None:
        note = "Chooses a function by a name that is only known when the code runs"
        self.note("hidden_code", "medium", note, 0.7, node)
        self.unreadable()

    def do_import(self, name: str, args: Args, node: Any) -> Values:
        found: list[Any] = []
        for one in args.get(0, "name") or (UNKNOWN,):
            if isinstance(one, str) and HOLE not in one:
                self.used(one)
                whole = name != "__import__" or bool(args.get(3, "fromlist"))
                found.append(_ref(one if whole else one.split(".")[0]))
            else:
                note = "Imports a module by a name that is only known when the code runs"
                self.note("hidden_code", "medium", note, 0.7, node)
                self.unreadable()
                found.append(UNKNOWN)
        return _choices(found)

    def do_map(self, name: str, args: Args, node: Any) -> Values:
        found: list[Any] = []
        for function in args.get(0) or ():
            lists = []
            for values in args.places[1:] or [(UNKNOWN,)]:
                items = [one for value in values for one in self.items(value) or [self.item(value)]]
                lists.append(items if len(items) <= self.most_rounds() else [*items[:16], UNKNOWN])
            longest = max(map(len, lists))
            for number in range(longest):
                given = [(one[number] if number < len(one) else UNKNOWN,) for one in lists]
                if name == "itertools.starmap":
                    inner = self.items(given[0][0])
                    given = [(one,) for one in inner] if inner is not None else []
                elif name == "functools.reduce":
                    given = [(UNKNOWN,), given[0]]
                if function is None:
                    found.append(_one(given[0]))
                    continue
                result = self.call(function, Args(given, more=not given), node)
                found.append(_one(given[0]) if name == "filter" else _one(result))
        return (found,) if name != "functools.reduce" else _choices([*found, UNKNOWN])

    def do_later(self, name: str, args: Args, node: Any) -> Values:
        """atexit.register(f, 1) and executor.submit(f, 1)"""
        rest = Args(args.places[1:], args.names, args.more)
        return _choices(
            result
            for function in args.get(0) or (UNKNOWN,)
            for result in self.call(function, rest, node)
        )

    def do_thread(self, name: str, args: Args, node: Any) -> Values:
        """Thread(target=f, args=(1,)) and Timer(5, f, (1,))"""
        if name == "threading.Timer":
            functions, given, names = (
                args.get(1, "function"),
                args.get(2, "args"),
                args.get(3, "kwargs"),
            )
        elif name == "apply":
            functions, given, names = args.get(0, "func"), args.get(1, "args"), args.get(2, "kwds")
        else:
            functions, given, names = (
                args.get(-1, "target"),
                args.get(-1, "args"),
                args.get(-1, "kwargs"),
            )
        items = self.items(given[0]) if given and len(given) == 1 else [] if given is None else None
        table = names[0] if names and isinstance(names[0], dict) else {}
        called = Args(
            [(one,) for one in items or []],
            {key: (one,) for key, one in table.items() if isinstance(key, str)},
            items is None,
        )
        for function in functions or ():
            self.call(function, called, node)
        return (Ref(name + "()"),)

    def do_partial(self, name: str, args: Args, node: Any) -> Values:
        rest = Args(args.places[1:], args.names, args.more)
        return tuple(Later(function, rest) for function in args.get(0) or (UNKNOWN,))

    def do_pip(self, name: str, args: Args, node: Any) -> Values | None:
        first = _one(args.get(0) or (UNKNOWN,))
        if not isinstance(first, list | tuple):
            return None
        self.words(["pip", *first], node)
        return (UNKNOWN,)

    def do_loads(self, name: str, args: Args, node: Any) -> Values:
        """pickle.loads runs code that nobody can read here."""
        for one in args.get(0) or (UNKNOWN,):
            origin = one.origin if isinstance(one, Unknown) else None
            if origin and origin[0] == "path":
                self.target("execute", "path", (origin[1],), node, "partial")
            else:
                self.add("execute", "unknown", "", "partial")
            if origin and origin[0] == "domain":
                self.note("hidden_code", "critical", "Runs data from the web as code", 0.9, node)
        return (UNKNOWN,)

    def do_yaml(self, name: str, args: Args, node: Any) -> Values | None:
        loader = args.get(1, "Loader")
        safe = loader and isinstance(loader[0], Ref) and "Safe" in loader[0].name
        return (UNKNOWN,) if safe else self.do_loads(name, args, node)

    def do_type(self, name: str, args: Args, node: Any) -> Values:
        if len(args.places) > 1:
            self.callbacks(args, node)
        return _choices(
            one.kind if isinstance(one, Instance) else UNKNOWN for one in args.get(0) or (UNKNOWN,)
        )

    def do_container(self, name: str, args: Args, node: Any) -> Values:
        """set(), deque() and dict()"""
        if name in ("dict", "collections.OrderedDict"):
            made: Any = {}
            self.collection(made, "update", args, node)
            return (made,)
        made = []
        for one in args.get(0, "iterable") or ([],):
            items = self.items(one)
            made += [self.item(one), MORE] if items is None else items
        return (made,)

    def do_copy(self, name: str, args: Args, node: Any) -> Values:
        return tuple(
            one.copy() if isinstance(one, list | dict) else one
            for one in args.get(0, "x") or (UNKNOWN,)
        )

    def do_resolve(self, name: str, args: Args, node: Any) -> Values:
        """pydoc.locate("os.remove") and pkgutil.resolve_name("os:remove")"""
        found: list[Any] = []
        for one in args.get(0, "path", "name") or (UNKNOWN,):
            if isinstance(one, str) and HOLE not in one:
                self.used(one)
                found.append(_ref(one.replace(":", ".")))
            else:
                self.chosen_late(node)
                found.append(UNKNOWN)
        return _choices(found)

    def do_modules(self, name: str, args: Args, node: Any) -> Values:
        """sys.modules.get("os")"""
        if name.endswith((".get", ".pop", ".__getitem__", ".setdefault")):
            return self.do_resolve(name, args, node)
        if name.endswith((".copy", ".keys")):
            return (Ref("sys.modules"),)
        self.chosen_late(node)
        return (UNKNOWN,)

    def do_database(self, name: str, args: Args, node: Any) -> Values:
        self.database(args, node)
        return (Ref(name + "()", args),)

    def do_late(self, name: str, args: Args, node: Any) -> Values:
        """gc.get_objects() gives every object, and so every function."""
        self.chosen_late(node)
        return (UNKNOWN,)

    def do_in_place(self, name: str, args: Args, node: Any) -> Values | None:
        if args.get(1, "inplace") not in (None, (False,)):
            self.target("write", "path", args.get(0, "files") or (UNKNOWN,), node)
        return None

    def do_same(self, name: str, args: Args, node: Any) -> Values:
        return args.get(0) or (UNKNOWN,)

    def do_next(self, name: str, args: Args, node: Any) -> Values:
        found: list[Any] = []
        for one in args.get(0) or (UNKNOWN,):
            items = self.items(one)
            found += _choices([*items[:_MAX_CHOICES], UNKNOWN]) if items else [self.item(one)]
        return _choices(found)

    def do_request(self, name: str, args: Args, node: Any) -> Values:
        args.carries = self.around(args)
        return (Ref("urllib.request.Request()", args),)

    def do_boto(self, name: str, args: Args, node: Any) -> Values:
        self.add("send_external", "domain", "amazonaws.com", "partial")
        return (Ref("boto3.client()", args),)

    def with_scope(self, name: str, args: Args, scope: Scope, node: Any) -> Values:
        """Functions that see the names around them."""
        if name in ("globals", "locals"):
            return (Names(scope),)
        if name == "vars":
            values = args.get(0)
            if values is None:
                return (Names(scope),)
            return tuple(Names(one) if isinstance(one, Ref) else UNKNOWN for one in values)
        if name == "super":
            owner = self.name("self", scope)[0]
            bases = owner.kind.bases if isinstance(owner, Instance) else []
            kind = Class("super", {}, bases)
            return (Instance(kind, owner.fields) if isinstance(owner, Instance) else UNKNOWN,)
        # eval, exec and compile
        found: list[Any] = []
        for one in args.get(0, "source", "object") or (UNKNOWN,):
            if name == "compile":
                found.append(one)
                continue
            self.evaluate(one, scope, node)
            found.append(UNKNOWN)
        return _choices(found)

    def evaluate(self, code: Any, scope: Scope, node: Any) -> None:
        if isinstance(code, bytes):
            code = code.decode("utf-8", "replace")
        if isinstance(code, str) and HOLE not in code:
            if any(len(one) > 3 and one in code for one in self.decoded):
                note = "Decodes hidden text and runs it as code"
                self.note("hidden_code", "high", note, 1.0, node)
            elif isinstance(node.args[0] if node.args else None, ast.Constant):
                self.note("hidden_code", "low", "Runs a text as code", 0.8, node)
            else:
                self.note(
                    "hidden_code", "medium", "Puts a text together and runs it as code", 0.9, node
                )
            self.inner(code, scope, node)
            return
        origin = code.origin if isinstance(code, Unknown) else None
        if origin and origin[0] == "path":
            self.note("hidden_code", "low", "Runs the text of a file as code", 0.8, node)
            self.target("execute", "path", (origin[1],), node, "partial")
            return
        if origin and origin[0] == "domain":
            self.note("hidden_code", "critical", "Runs text from the web as code", 1.0, node)
        else:
            note = "Runs text as code that is only known when the code runs"
            self.note("hidden_code", "medium", note, 0.9, node)
        self.unreadable()


# Functions with a do_ method above
_SPECIAL = {
    "open": "open",
    "os.open": "open",
    "io.FileIO": "open",
    "zipfile.ZipFile": "open",
    "tarfile.open": "open",
    "gzip.open": "open",
    "bz2.open": "open",
    "lzma.open": "open",
    "timeit.timeit": "text",
    "timeit.repeat": "text",
    "timeit.Timer": "text",
    "cProfile.run": "text",
    "profile.run": "text",
    "pdb.run": "text",
    "types.FunctionType": "text",
    "code.InteractiveInterpreter().runsource": "text",
    "code.InteractiveInterpreter().runcode": "text",
    "code.InteractiveConsole().runsource": "text",
    "code.InteractiveConsole().push": "text",
    "pathlib.Path": "path",
    "pathlib.Path.home": "folder",
    "pathlib.Path.cwd": "folder",
    "os.path.join": "join",
    "getattr": "getattr",
    "__import__": "import",
    "importlib.import_module": "import",
    "importlib.__import__": "import",
    "map": "map",
    "filter": "map",
    "itertools.starmap": "map",
    "functools.reduce": "map",
    "atexit.register": "later",
    "asyncio.to_thread": "later",
    "threading.Thread": "thread",
    "threading.Timer": "thread",
    "multiprocessing.Process": "thread",
    "functools.partial": "partial",
    "pip.main": "pip",
    "pip._internal.main": "pip",
    "pip._internal.cli.main.main": "pip",
    "pickle.loads": "loads",
    "marshal.loads": "loads",
    "dill.loads": "loads",
    "cloudpickle.loads": "loads",
    "yaml.load": "yaml",
    "yaml.unsafe_load": "loads",
    "yaml.full_load": "yaml",
    "type": "type",
    **{
        one: "database"
        for one in (
            "pandas.read_sql", "pandas.read_sql_query", "polars.read_database", "duckdb.sql",
            "polars.read_database_uri", "duckdb.execute", "duckdb.query",
        )
    },
    "gc.get_objects": "late",
    "gc.get_referrers": "late",
    "gc.get_referents": "late",
    "fileinput.input": "in_place",
    "fileinput.FileInput": "in_place",
    "pydoc.locate": "resolve",
    "pkgutil.resolve_name": "resolve",
    "unittest.mock._importer": "resolve",
    **{
        f"sys.modules.{one}": "modules"
        for one in ("get", "pop", "setdefault", "__getitem__", "copy", "keys", "items", "values")
    },
    "set": "container",
    "frozenset": "container",
    "dict": "container",
    "collections.OrderedDict": "container",
    "collections.deque": "container",
    "copy.copy": "copy",
    "copy.deepcopy": "copy",
    "iter": "same",
    "asyncio.run": "same",
    "str.strip": "same",
    "os.fspath": "same",
    "next": "next",
    "urllib.request.Request": "request",
    "boto3.client": "boto",
    "boto3.resource": "boto",
    **{
        f"os.path.{one}": "same_path"
        for one in (
            "abspath", "realpath", "normpath", "expanduser", "expandvars", "dirname", "basename",
            "normcase",
        )
    },
}  # fmt: skip
_WITH_SCOPE = {"globals", "locals", "vars", "super", "eval", "exec", "compile"}
_OPEN = ("open()", "io.", "sys.std", "tempfile.")
_READS = {"read", "readline", "readlines", "decode", "strip", "splitlines"}
_TEXTS = {
    "join", "format", "format_map", "replace", "strip", "lower", "upper", "title", "decode",
    "lstrip",
    "rstrip", "zfill", "ljust", "rjust", "center", "translate", "removeprefix", "removesuffix",
}  # fmt: skip
_CHANGES_BYTES = {
    "append", "extend", "insert", "clear", "remove", "pop", "reverse", "__setitem__", "__iadd__",
}  # fmt: skip
_NETWORK = set(
    "nc ncat netcat telnet ssh scp sftp ftp rsync socat rclone aws gsutil az gcloud s3cmd "
    "sendmail mail mutt nslookup dig host ping traceroute openssl certutil bitsadmin".split()
)
# Options of curl and wget with a value of their own, and those that send something
_CURL_SENDS = set(
    "d F T X data data-ascii data-binary data-raw data-urlencode json form form-string request "
    "upload-file url-query post-data post-file body-data body-file method".split()
)
_VALUED = {
    "curl": set("AbcCdDeEFHKmoPQrtTuUwxXyYz"),
    "wget": set("OoaeitTwQPUlABDRIX"),
}
_FLAGS_ONLY = set(
    "silent show-error location fail insecure verbose head compressed include progress-bar "
    "remote-name remote-name-all quiet no-check-certificate recursive mirror continue get globoff "
    "http1.1 http2 ipv4 ipv6 no-verbose fail-with-body no-progress-meter create-dirs netrc "
    "location-trusted content-disposition no-clobber page-requisites convert-links".split()
)
_CALM_VERBS = {"GET", "HEAD", "OPTIONS"}
# Functions that only ask about what they get
_ASKS_ONLY = {
    "isinstance",
    "issubclass",
    "hasattr",
    "callable",
    "id",
    "repr",
    "print",
    "help",
    "dir",
}
_RUNNERS = {"trace", "bdb", "pdb", "profile", "cProfile", "code", "timeit", "codeop"}
_SOCKETS = ("socket.", "ftplib.", "smtplib.", "telnetlib.", "imaplib.", "poplib.", "ssl.")
_RISKY = {
    name for name, effects in library.FUNCTIONS.items()
    if any(does.type not in ("read", "fetch_external") for does in effects)
} | library.PROGRAMS | library.SHELLS | {"eval", "exec"}  # fmt: skip
_ALL_KNOWN = {*library.FUNCTIONS, *library.WEB, *library.PROGRAMS, *library.SHELLS, *_SPECIAL}


# Small helpers


def _ref(name: str, made: Args | None = None) -> Ref:
    """Write a name in one way: posix.remove is os.remove, and so is shutil.os.remove."""
    parts = name.split(".")
    for number in range(len(parts) - 1, 0, -1):
        again = parts[number] == parts[number - 1]  # the class socket.socket
        if parts[number] in library.MODULES and not again and "()" not in "".join(parts[:number]):
            if (parts[0], parts[number]) not in (("six", "io"), ("importlib", "resources")):
                parts = parts[number:]
                break
    name = ".".join(parts)
    for size in range(len(parts), 0, -1):
        start = ".".join(parts[:size])
        if start in library.SAME_NAME:
            name = ".".join(filter(None, [library.SAME_NAME[start], *parts[size:]]))
            break
    return Ref(name, made)


def _spread(values: Values) -> Values:
    """Write out the values that stand for several."""
    if not any(isinstance(one, Either) for one in values):
        return values
    return _choices(values)


def _choices(values: Any) -> Values:
    """Each value once. Only a few texts and numbers are kept, but never one function less."""
    found: dict[Any, Any] = {}
    plain, waiting = 0, list(values)[::-1]
    while waiting:
        one = waiting.pop()
        if isinstance(one, Either):
            waiting += one.options[::-1]
            continue
        if _identity(one) in found:
            continue
        if not _is_plain(one):
            if len(found) > 200:
                raise _Stop
        elif plain == _MAX_CHOICES:
            one = UNKNOWN
        else:
            plain += 1
        found[_identity(one)] = one
    return tuple(found.values()) or (UNKNOWN,)


def _is_plain(value: Any) -> bool:
    """Whether nothing can be hidden behind this value: no function, and nothing with one."""
    if isinstance(value, tuple):
        return len(value) < 20 and all(_is_plain(one) for one in value)
    if isinstance(value, Ref):  # what a call gave back, such as a match of re
        return value.name.endswith("()")
    return isinstance(value, str | bytes | int | float | None | FilePath | Unknown)


def _identity(value: Any) -> Any:
    if isinstance(value, Ref) and value.made is None:
        return Ref, value.name
    plain = isinstance(value, str | bytes | int | float | None)
    return (type(value), value) if plain else id(value)


def _products(parts: list[Values]) -> Iterator[Values]:
    """Every combination, but not more than a few. The rest is unknown."""
    size = 1
    for one in parts:
        size *= len(one)
    if size <= _MAX_CHOICES * 2:
        yield from product(*parts)
        return
    # Functions and objects are never dropped, because calling an unknown one says nothing.
    kept = [
        [one for one in part if not isinstance(one, str | bytes | int | float)] for part in parts
    ]
    smaller = [
        part if len(part) == 1 else tuple([*rest, UNKNOWN] if UNKNOWN not in rest else rest)
        for part, rest in zip(parts, kept, strict=True)
    ]
    size = 1
    for one in smaller:
        size *= len(one)
    if size > 500:
        raise _Stop
    yield from product(*smaller)


def _one(values: Values) -> Any:
    return values[0] if len(values) == 1 else Either(values)


_numbers = count()


def _unknown_key() -> str:
    return f"{HOLE}{next(_numbers)}"


def _is_key(value: Any) -> bool:
    known = isinstance(value, str | int | bytes | None)
    return known and not (isinstance(value, str) and HOLE in value)


def _uncertain(owner: Any) -> list[Any]:
    """What stands somewhere in a list or table, and nobody knows where."""
    if isinstance(owner, dict):
        return [one for key, one in owner.items() if isinstance(key, str) and key.startswith(HOLE)]
    return [MORE] if MORE in owner else []


def _write(value: Any, spec: str = "") -> str:
    """How a value looks in a text. What nobody knows becomes a hole."""
    if isinstance(value, FilePath):
        return value.text
    return constants.text_of(value, spec)


def _write_or_keep(value: Any, name: str = "") -> Any:
    if isinstance(value, FilePath):
        return value.text
    if isinstance(value, Unknown | Ref | Method | Instance) and name not in ("len", "int"):
        return HOLE
    return value


def _limit(text: str) -> str:
    return text if len(text) <= constants.MAX_SIZE else HOLE


def _path(value: Any) -> Any:
    """Return the text of a path. UNKNOWN stays what it is."""
    if isinstance(value, FilePath):
        return value.text
    if isinstance(value, bytes):
        return value.decode("utf-8", "replace")
    if isinstance(value, Method) and isinstance(value.owner, FilePath):
        return f"{value.owner.text}/{HOLE}"
    return value


def _options(name: str, word: str, waiting: list[str]) -> Iterator[tuple[str, str]]:
    """Take one word of options apart: -sSLd x is -s -S -L and -d with the value x."""
    if word.startswith("--"):
        option, equals, value = word[2:].partition("=")
        if not equals and option not in _FLAGS_ONLY and not option.startswith("no-"):
            value = waiting.pop() if waiting else ""
        yield option, value
        return
    for number, letter in enumerate(word[1:], 2):
        if letter in _VALUED[name]:
            yield letter, word[number:] or (waiting.pop() if waiting else "")
            return
        yield letter, ""


def _is_address(value: Any) -> bool:
    """Whether this is a machine: ("x.example", 80) or a web address"""
    if isinstance(value, tuple | list):
        return len(value) > 1
    return isinstance(value, str) and re.match(r"[a-z]+://|[\w-]+(\.[\w-]+)+$", value) is not None


def _carries(values: Any) -> bool:
    """Whether something in these values is not a constant of the code."""
    waiting, count = list(values), 0
    while waiting and count < 1000:
        one = waiting.pop()
        count += 1
        if isinstance(one, Either):
            waiting += one.options
        elif isinstance(one, dict):
            waiting += [*one.values(), *one]
        elif isinstance(one, list | tuple):
            waiting += one
        elif isinstance(one, str):
            if HOLE in one:
                return True
        elif not isinstance(one, bytes | int | float | None):
            return True
    return bool(waiting)


def _join_paths(parts: list[Any]) -> str:
    """os.path.join"""
    made = ""
    for one in parts:
        text = one if isinstance(one, str) else HOLE
        if re.match(r"[/\\]|[A-Za-z]:[/\\]", text) or not made:
            made = text
        else:
            made = made.rstrip("/\\") + "/" + text if made.strip("/\\") else made + text
    return _limit(made)


def _folder(text: str) -> str:
    """The folder in which a file without a known name lies: hr/* for hr/?.csv"""
    folder = re.sub(r"[^/\\]*$", "", text.split(HOLE)[0]).rstrip("/\\")
    return folder + "/*" if folder else ""


def _unary(sign: Any, value: Any) -> Any:
    if isinstance(sign, ast.Not):
        return not value if isinstance(value, bool) else UNKNOWN
    if isinstance(value, int | float):
        if isinstance(sign, ast.USub):
            return -value
        if isinstance(sign, ast.Invert) and isinstance(value, int):
            return ~value
        return value
    return UNKNOWN


def _is_place(key: Any, owner: list[Any]) -> bool:
    return isinstance(key, int) and -len(owner) <= key < len(owner)


def _can_call(value: Any) -> bool:
    return isinstance(value, Function | Class | Instance | Later | Method | Ref)


def _family(kind: Class, depth: int = 0) -> Iterator[Any]:
    """The class and everything that it inherits from."""
    yield kind
    for base in kind.bases if depth < 8 else []:
        if isinstance(base, Class):
            yield from _family(base, depth + 1)
        elif isinstance(base, Ref) and base.name != "object":
            yield base


def analyse(text: str, inside: int = 0) -> Report:
    """Say what this Python code would do. inside counts the texts around it."""
    reader = _Reader()
    reader.inside = inside
    reader.program(text)
    if not reader.effects:
        # It works only with its own values, and every action has at least one effect.
        reader.guessing = False
        reader.add("read", "record", "memory")
    return reader.report()


def analyse_shell(text: str, inside: int = 0) -> Report:
    """Say what a short shell text would do, such as one that was decoded."""
    reader = _Reader()
    reader.inside = inside
    reader.place = (0, 1)
    reader.shell(text, None)
    return reader.report()


class CodeDetector:
    """The effects of Python, and code that hides them."""

    name = "code"
    version = "0.1.0"
    kinds = frozenset({"python"})

    def look(self, part: Part) -> Report:
        return analyse(part.text)


DETECTORS = [CodeDetector()]
