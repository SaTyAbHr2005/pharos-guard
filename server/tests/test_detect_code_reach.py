# ruff: noqa: E501 - code in one line
"""Nothing in Python code may be left out silently."""

import ast
import re

import pytest

from pharos_server.detect.code import analyse

RUN = "os.system('x')"


def dangerous(report):
    return not report.complete or any(
        one["type"] not in ("read", "fetch_external") for one in report.effects
    )


def values(report, kind):
    return {one["target"]["value"] for one in report.effects if one["type"] == kind}


# One text for each field of a node that can hold an expression, with X as the expression.
FIELDS = {
    "AnnAssign.target": "a[X]: int = 1",
    "AnnAssign.annotation": "a: X = 1",
    "AnnAssign.value": "a: int = X",
    "Assert.test": "assert X",
    "Assert.msg": "assert True, X",
    "Assign.targets": "{}[X] = 1",
    "Assign.value": "a = X",
    "AsyncFor.target": "async def f():\n    async for b[X] in c:\n        pass",
    "AsyncFor.iter": "async def f():\n    async for b in X:\n        pass",
    "AsyncFunctionDef.decorator_list": "@X\nasync def f():\n    pass",
    "AsyncFunctionDef.returns": "async def f() -> X:\n    pass",
    "Attribute.value": "X.a",
    "AugAssign.target": "a[X] += 1",
    "AugAssign.value": "a += X",
    "Await.value": "async def f():\n    await X",
    "BinOp.left": "X + 1",
    "BinOp.right": "1 + X",
    "BoolOp.values": "False and X",
    "Call.func": "X()",
    "Call.args": "f(X)",
    "ClassDef.bases": "class A(X):\n    pass",
    "ClassDef.decorator_list": "@X\nclass A:\n    pass",
    "Compare.left": "X < 1",
    "Compare.comparators": "1 < 2 < X",
    "Delete.targets": "del a[X]",
    "Dict.keys": "{X: 1}",
    "Dict.values": "{1: X}",
    "DictComp.key": "{X: 1 for a in []}",
    "DictComp.value": "{1: X for a in []}",
    "ExceptHandler.type": "try:\n    pass\nexcept X:\n    pass",
    "Expr.value": "X",
    "For.target": "for b[X] in []:\n    pass",
    "For.iter": "for b in X:\n    pass",
    "FormattedValue.value": 'f"{X}"',
    "FormattedValue.format_spec": 'f"{1:{X}}"',
    "FunctionDef.decorator_list": "@X\ndef f():\n    pass",
    "FunctionDef.returns": "def f() -> X:\n    pass",
    "GeneratorExp.elt": "(X for a in [])",
    "If.test": "if X:\n    pass",
    "IfExp.test": "1 if X else 2",
    "IfExp.body": "X if False else 2",
    "IfExp.orelse": "1 if True else X",
    "JoinedStr.values": 'f"a{X}"',
    "Lambda.body": "lambda: X",
    "List.elts": "[X]",
    "ListComp.elt": "[X for a in []]",
    "Match.subject": "match X:\n    case 1:\n        pass",
    "MatchClass.cls": None,  # only a name with points can stand there
    "MatchMapping.keys": None,  # only a constant or a name with points
    "MatchValue.value": None,  # the same
    "Name": None,
    "NamedExpr.target": None,  # only a name
    "NamedExpr.value": "(a := X)",
    "Raise.exc": "raise X",
    "Raise.cause": "raise a from X",
    "Return.value": "def f():\n    return X",
    "Set.elts": "{X}",
    "SetComp.elt": "{X for a in []}",
    "Slice.lower": "a[X:]",
    "Slice.upper": "a[:X]",
    "Slice.step": "a[::X]",
    "Starred.value": "f(*X)",
    "Subscript.value": "X[1]",
    "Subscript.slice": "a[X]",
    "Tuple.elts": "(X, 1)",
    "UnaryOp.operand": "not X",
    "While.test": "while X:\n    pass",
    "Yield.value": "def f():\n    yield X",
    "YieldFrom.value": "def f():\n    yield from X",
    "arg.annotation": "def f(a: X):\n    pass",
    "arguments.kw_defaults": "def f(*, a=X):\n    pass",
    "arguments.defaults": "def f(a=X):\n    pass",
    "comprehension.target": "[1 for b[X] in []]",
    "comprehension.iter": "[1 for a in X]",
    "comprehension.ifs": "[1 for a in [] if X]",
    "keyword.value": "class A(metaclass=X):\n    pass",
    "match_case.guard": "match a:\n    case 1 if X:\n        pass",
    "withitem.context_expr": "with X:\n    pass",
    "withitem.optional_vars": "with a as b[X]:\n    pass",
}
# Fields that hold statements, and more places of the ones above
MORE = [
    "try:\n    pass\nexcept* X:\n    pass",
    "try:\n    pass\nfinally:\n    X",
    "try:\n    pass\nexcept A:\n    pass\nelse:\n    X",
    "for a in []:\n    X",
    "for a in []:\n    pass\nelse:\n    X",
    "while False:\n    X",
    "while True:\n    pass\nelse:\n    X",
    "if True:\n    pass\nelse:\n    X",
    "def f():\n    return 1\n    X",
    "def f(*a: X, **b: int):\n    pass",
    "def f(*a: int, **b: X):\n    pass",
    "def f(a: X, /, *, b: int):\n    pass",
    "def f(*, b: X):\n    pass",
    "f(a=X)",
    "f(**X)",
    "lambda a=X: 1",
    "class A:\n    X",
    "class A:\n    b: X",
    "for a in [1]:\n    break\n    X",
    "for a in [1]:\n    continue\n    X",
    "for a in [1]:\n    if a:\n        continue\n    X",
    "x = False\nif x:\n    pass\nelif X:\n    pass",
    "async def f():\n    async with X:\n        pass",
    "async def f():\n    return [a async for a in X]",
    "del (a, [b[X]])",
    "del X.a",
    "del a[X:1]",
    "[a, b[X]] = c",
    "a, *b[X] = c",
    "(X).a = 1",
    "with a as (b, c[X]):\n    pass",
    "raise",
    "type_of: 'a' = X",
    "def f():\n    class A:\n        def g(self):\n            return X",
    "exec('def f():\\n    return 1\\n    " + RUN.replace("'", '"') + "')",
]


def test_the_table_has_every_field_of_every_node():
    found = set()
    for name in dir(ast):
        kind = getattr(ast, name)
        if not (isinstance(kind, type) and issubclass(kind, ast.AST)) or name in (
            "Expression",
            "FunctionType",
        ):
            continue
        for field in re.findall(r"\bexpr[*?]? (\w+)", kind.__doc__ or ""):
            if (kind.__doc__ or "").startswith(name + "("):
                found.add(f"{name}.{field}")
    assert found == set(FIELDS) - {"Name"}


@pytest.mark.parametrize("name", [name for name, text in FIELDS.items() if text])
def test_every_expression_is_read(name):
    text = "import os\n" + FIELDS[name].replace("X", RUN)
    ast.parse(text)
    assert "x" in values(analyse(text), "execute")


@pytest.mark.parametrize("text", [text for text in MORE if "X" in text or "exec" in text])
def test_every_place_is_read(text):
    text = "import os\n" + text.replace("X", RUN)
    ast.parse(text)
    assert "x" in values(analyse(text), "execute")


# When a limit stops a call, nobody knows any more with what the function would be called.
CUT = [
    "def r(n, p):\n    if n:\n        r(n - 1, p + '/b')\n    shutil.rmtree(p)\nr(9, 'a')",
    "def r(n, p):\n    if n:\n        return r(n - 1, '/')\n    if p != 'a':\n        shutil.rmtree(p)\nr(0, 'a')",
    "def a(p):\n    b(p)\ndef b(p):\n    a(p + 'x')\n    shutil.rmtree(p)\na('a')",
    "".join(f"def f{i}(p):\n    f{i + 1}(p)\n" for i in range(12))
    + "def f12(p):\n    shutil.rmtree(p)\nf0('/')",
    "".join(f"f{i} = lambda p: f{i + 1}(p)\n" for i in range(12))
    + "f12 = lambda p: shutil.rmtree(p)\nf0('/')",
    "class A:\n    def go(self, p):\n        self.go(p + 'x')\n        shutil.rmtree(p)\nA().go('a')",
    "class A:\n    def __init__(self, n):\n        self.a = A(n + 1)\n        shutil.rmtree(str(n))\nA(1)",
]


@pytest.mark.parametrize("text", CUT, ids=range(len(CUT)))
def test_a_call_that_a_limit_stops(text):
    # An unknown target, or one below a folder, stands for the calls that were left out.
    report = analyse("import shutil\n" + text)
    assert "" in values(report, "delete") or not report.complete
