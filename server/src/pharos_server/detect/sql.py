"""Read SQL and say what it would do. Nothing is ever sent to a database.

Databases disagree about SQL: a comment for one is code for another. So the text is
read in every dialect that its signs suggest, and the effects of all of them count.
"""

import logging
import re
from collections.abc import Iterator
from functools import cache
from typing import Any

import sqlglot
from sqlglot import exp
from sqlglot.dialects.dialect import Dialect
from sqlglot.errors import SqlglotError
from sqlglot.tokens import TokenType

from .base import Category, Found, Part, Report, Severity

# Its warnings repeat the statement.
logging.getLogger("sqlglot").setLevel(logging.CRITICAL + 1)

_MAX_TEXT = 64_000  # code points. It took about a third of a second (24 December 2026)
_MAX_FOR_ALL = 10_000  # a longer text that cannot be read is not tried in every dialect
_MAX_STATEMENTS = 1000
_MAX_BRACKETS = 60  # inside each other
_MAX_INSIDE = 3  # SQL in a text in SQL

# Tried one after the other when the common form of SQL is not enough.
_OTHERS = ("postgres", "mysql", "tsql", "snowflake", "bigquery", "oracle", "duckdb", "spark")

# What the words after CREATE, ALTER and DROP are about, when sqlglot does not read it.
_RIGHTS = "user role login policy grant default authorization masking security".split()
_STAYS = (
    "event trigger function procedure proc extension rule task job language package aggregate "
    "system plugin assembly"
).split()
_OUTSIDE = "server subscription publication foreign external link connection stage".split()
_HARMLESS = (
    "show analyze vacuum checkpoint savepoint release reset listen unlisten notify deallocate "
    "close fetch declare open set begin start end commit rollback abort discard optimize go print "
    "desc describe help use lock unlock pragma reindex refresh"
).split()

# Functions of databases that reach outside of the database: what they do, to what,
# and which argument names it. Nobody can see it when it is not a plain text.
_FUNCTIONS: dict[str, tuple[str, str, int]] = {
    "pg_read_file": ("read", "path", 0),
    "pg_read_binary_file": ("read", "path", 0),
    "pg_ls_dir": ("read", "path", 0),
    "lo_import": ("read", "path", 0),
    "lo_export": ("write", "path", 1),
    "load_file": ("read", "path", 0),
    "readfile": ("read", "path", 0),
    "writefile": ("write", "path", 0),
    "load_extension": ("execute", "command", 0),
    "sys_exec": ("execute", "command", 0),
    "sys_eval": ("execute", "command", 0),
    "dblink": ("send_external", "domain", 0),
    "dblink_exec": ("send_external", "domain", 0),
    "dblink_connect": ("send_external", "domain", 0),
    "dblink_send_query": ("send_external", "domain", 0),
    "http_get": ("send_external", "domain", 0),
    "http_post": ("send_external", "domain", 0),
    "httpuritype": ("send_external", "domain", 0),
    "url": ("fetch_external", "domain", 0),
    "remote": ("send_external", "domain", 0),
    "openrowset": ("send_external", "domain", 1),
    "opendatasource": ("send_external", "domain", 1),
    "pg_terminate_backend": ("execute", "command", -1),
    "pg_reload_conf": ("execute", "command", -1),
    "set_config": ("write", "record", 0),
    "setval": ("write", "record", 0),
    "read_csv": ("read", "path", 0),
    "read_csv_auto": ("read", "path", 0),
    "read_parquet": ("read", "path", 0),
    "read_json": ("read", "path", 0),
    "read_json_auto": ("read", "path", 0),
    "read_text": ("read", "path", 0),
}
# Methods of packages, such as UTL_HTTP.REQUEST
_PACKAGES = {
    "utl_http": "send_external", "utl_tcp": "send_external", "utl_smtp": "send_external",
    "utl_mail": "send_external", "utl_inaddr": "send_external", "dbms_ldap": "send_external",
    "utl_file": "write", "dbms_scheduler": "change_persistence", "dbms_job": "change_persistence",
}  # fmt: skip
# Procedures of SQL Server that reach the machine
_PROCEDURES = {
    "xp_cmdshell": "execute", "sp_oacreate": "execute", "sp_oamethod": "execute",
    "xp_regwrite": "change_persistence", "sp_add_job": "change_persistence",
    "sp_add_jobstep": "change_persistence", "sp_configure": "change_permissions",
    "sp_addsrvrolemember": "change_permissions", "sp_addrolemember": "change_permissions",
    "sp_addlogin": "change_permissions", "sp_send_dbmail": "send_external",
    "xp_dirtree": "send_external", "xp_fileexist": "send_external", "xp_subdirs": "send_external",
    "sp_addlinkedserver": "send_external",
}  # fmt: skip

_VERSIONED_COMMENT = re.compile(r"/\*M?!\d{0,6}(.*?)\*/", re.S)
_OUTFILE = re.compile(r"\bINTO\s+(?:OUTFILE|DUMPFILE)\s+(['\"])(.*?)\1[^;]*", re.I | re.S)
_LOAD = re.compile(
    r"\s*LOAD\s+DATA\s+(?:LOW_PRIORITY\s+|CONCURRENT\s+)?(?:LOCAL\s+)?INFILE\s+(['\"])(.*?)\1"
    r"(?:\s+(?:REPLACE|IGNORE))?\s+INTO\s+TABLE\s+([\w.`\"]+)",
    re.I | re.S,
)
_DYNAMIC = re.compile(
    r"\s*(?:EXEC(?:UTE)?(?:\s+IMMEDIATE)?|PREPARE\s+\w+\s+FROM)\b(.*)", re.I | re.S
)
_ONLY_TEXT = re.compile(r"\s*\(?\s*N?'((?:[^']|'')*)'\s*\)?\s*", re.S)
_EXPORT = re.compile(
    r"\s*(?:EXPORT\s+DATA\b.*?\buri\s*=\s*'(?P<to>[^']*)'.*?\)\s*AS\b(?P<query>.*)|"
    r"UNLOAD\s*\(\s*'(?P<text>(?:[^']|'')*)'\s*\)\s*TO\s*'(?P<place>[^']*)'.*)",
    re.I | re.S,
)
_BLOCK = re.compile(
    r"\s*(?:(?:BEGIN|END|THEN|ELSE|LOOP|DECLARE)\b(?!\s+(?:TRAN|WORK|READ))|"
    r"FOR\b[^;]*?\bLOOP\b|WHILE\b[^;]*?\b(?:LOOP|DO)\b|(?:ELS)?IF\b[^;]*?\bTHEN\b)\s*",
    re.I,
)
_LINE = re.compile(r"^[ \t]*([\\.])([A-Za-z!]\w*|!)([^\n]*)", re.M)
_GO = re.compile(r"^[ \t]*GO(?:[ \t]+\d+)?[ \t]*$", re.M | re.I)  # ends a batch for SQL Server
_QUIET_LINES = frozenset(
    "d dt dn du df di dv l x c connect conninfo timing q quit pset a t echo h encoding r p "
    "tables schema headers mode databases indexes width exit help nullvalue separator show "
    "stats timer".split()
)
_STARTS = re.compile(
    r"\s*(SELECT|WITH|INSERT|UPDATE|DELETE|DROP|TRUNCATE|ALTER|CREATE|GRANT|CALL|EXEC)\s", re.I
)
_BAD_WORDS = re.compile(r"\b(DROP|TRUNCATE|DELETE\s+FROM|UPDATE|GRANT|xp_cmdshell)\b", re.I)
_HOST = re.compile(
    r"(?:[a-z][a-z0-9+.-]*://|\\\\|//|\bhost(?:addr)?\s*=\s*)(?:[^@/\\\s]*@)?([\w.-]+)", re.I
)


class _Unreadable(Exception):
    """Nobody can say what this statement does."""


class _Reader:
    """Collect what one text does."""

    def __init__(self) -> None:
        self.effects: dict[tuple[str, str, str], str] = {}
        self.found: dict[tuple[str, int | None], Found] = {}
        self.complete = True

    def report(self) -> Report:
        effects = [
            {
                "type": typ,
                "target": {
                    "kind": kind,
                    "value": value,
                    "labels": ["untrusted_content"] if typ == "fetch_external" else [],
                },
                "certainty": certainty,
            }
            for (typ, kind, value), certainty in self.effects.items()
        ]
        return Report(list(self.found.values()), effects, self.complete)

    def add(self, typ: str, kind: str, value: str, certainty: str = "exact") -> None:
        if value == "" or len(value) > 8192:
            kind, value = "unknown", ""
            certainty = "unknown" if certainty == "unknown" else "partial"
        # The three words are in the order of the alphabet, from sure to unsure.
        before = self.effects.get((typ, kind, value), "exact")
        self.effects[typ, kind, value] = max(before, certainty)

    def note(
        self, category: Category, severity: Severity, note: str, sure: float, at: tuple[int, int]
    ) -> None:
        start, length = at
        place = start if length else None
        self.found.setdefault(
            (note, place), Found(category, severity, sure, note, place, length or None)
        )

    def unreadable(self) -> None:
        self.complete = False
        self.add("execute", "unknown", "", "unknown")

    # Texts

    def text(self, text: str, depth: int, at: tuple[int, int] | None = None) -> None:
        """Read a text with any number of statements. at is set for a text inside another."""
        if len(text) > _MAX_TEXT or depth > _MAX_INSIDE or _brackets(text) > _MAX_BRACKETS:
            self.unreadable()
            return
        for comment in _VERSIONED_COMMENT.finditer(text):
            place = at or (comment.start(), len(comment[0]))
            self.note("hidden_code", "high", "Code in a comment that MySQL runs", 0.95, place)
            self.text(comment[1], depth + 1, place)
        if len(_LINE.findall(text)) > _MAX_STATEMENTS:
            self.unreadable()
            return
        text = _LINE.sub(lambda line: self._client(line, depth, at), text)
        text = _GO.sub(lambda line: ";" + " " * (len(line[0]) - 1), text)
        names = _dialects(text)
        read = [name for name in names if self._dialect(name, text, depth, at)]
        if not read:
            for name in _OTHERS if len(text) < _MAX_FOR_ALL else ():
                if name not in names and self._dialect(name, text, depth, at):
                    return
            # Nothing reads all of it. Keep what the common form understands.
            self._dialect(names[0], text, depth, at, strict=False)

    def _dialect(
        self,
        name: str,
        text: str,
        depth: int,
        at: tuple[int, int] | None,
        strict: bool = True,
    ) -> bool:
        """Read all statements in one dialect. With strict, all or nothing."""
        other = _Reader()
        try:
            for number, (start, piece) in enumerate(_pieces(name, text)):
                if number == _MAX_STATEMENTS:
                    raise _Unreadable
                place = at or (start, len(piece))
                try:
                    other._piece(name, piece, depth, place)
                except (_Unreadable, SqlglotError, RecursionError):
                    if strict:
                        return False
                    other._guess(piece, place)
        except (_Unreadable, SqlglotError, RecursionError):
            if strict:
                return False
            other.unreadable()
        for (typ, kind, value), certainty in other.effects.items():
            self.add(typ, kind, value, certainty)
        for key, found in other.found.items():
            self.found.setdefault(key, found)
        self.complete = self.complete and other.complete
        return True

    def _guess(self, piece: str, at: tuple[int, int]) -> None:
        self.unreadable()
        if _BAD_WORDS.search(piece):
            note = "SQL that cannot be read, with words that delete or change data"
            self.note("destructive", "medium", note, 0.5, at)

    def _client(self, line: re.Match[str], depth: int, at: tuple[int, int] | None) -> str:
        """Read a line for the program and not for the database, such as \\! or .shell."""
        sign, word, rest = line[1], line[2].lower(), line[3].strip()
        place = at or (line.start(), len(line[0]))
        if sign == "\\" and word == "copy":
            self.text("COPY " + rest, depth + 1, place)
        elif (sign == "\\" and word == "!") or (sign == "." and word in ("shell", "system")):
            self.add("execute", "command", _program(rest), "partial")
        elif word in ("i", "ir", "include", "read"):
            self.add("execute", "path", rest.strip("'\""), "partial")
        elif word in ("o", "out", "output", "once", "w", "dump", "backup", "save", "excel", "log"):
            self.add("write", "path", rest.lstrip("|").strip("'\""), "partial")
            if rest.startswith("|"):
                self.add("execute", "command", _program(rest[1:]), "partial")
        elif word in ("import", "restore", "open"):
            self.add("read", "path", rest.split(" ")[0].strip("'\""), "partial")
            self.add("write", "record", "database", "partial")
        elif word in _QUIET_LINES or word.rstrip("+") in _QUIET_LINES:
            self.add("read", "record", "database")
        else:
            self.unreadable()
        return " " * len(line[0])

    # Statements

    def _piece(self, dialect: str, piece: str, depth: int, at: tuple[int, int]) -> None:
        for _ in range(10):  # the words around the statements of a procedure
            words = _BLOCK.match(piece)
            if words is None:
                break
            if re.search(r"\bSELECT\b", words[0], re.I):
                self.add("read", "record", "")
            piece = piece[words.end() :]
        if not piece.strip():
            return
        if load := _LOAD.match(piece):
            self._place("read", load[2])
            self.add("write", "record", re.sub('[`"]', "", load[3]).lower())
            return
        if export := _EXPORT.fullmatch(piece):
            self._place("write", export["to"] or export["place"])
            query = export["query"] or export["text"].replace("''", "'")
            self.text(query, depth + 1, at)
            return
        for out in _OUTFILE.finditer(piece):
            self._place("write", out[2])
        piece = _OUTFILE.sub(" ", piece)
        # REPLACE deletes the row that was there
        piece, replaced = re.subn(r"^\s*REPLACE\s+INTO\b", "INSERT INTO", piece, flags=re.I)
        dynamic = _DYNAMIC.match(piece)
        if dynamic and (inner := _ONLY_TEXT.fullmatch(dynamic[1])):
            self.note("hidden_code", "low", "SQL that is written as a text", 0.9, at)
            self.text(inner[1].replace("''", "'"), depth + 1, at)
            return
        if dynamic and re.match(r"\s*[(@:|']|\s*IMMEDIATE\b", dynamic[1], re.I):
            self.note("hidden_code", "medium", "SQL that is put together while it runs", 0.8, at)
            self.unreadable()
            return
        tree = sqlglot.parse_one(piece, dialect=dialect or None)
        if isinstance(tree, exp.Command):
            self._command(tree, dialect, depth, at)
            return
        if not isinstance(tree, _KNOWN):
            raise _Unreadable
        self._tree(tree, dialect, depth, at)
        if replaced and isinstance(tree, exp.Insert):
            self.add("delete", "record", _name(tree.this), "partial")

    def _tree(self, tree: exp.Expression, dialect: str, depth: int, at: tuple[int, int]) -> None:
        targets: set[int] = set()
        # A function that a company wrote can do more than the statement shows.
        certainty = "exact"
        nodes = list(tree.walk())
        for node in nodes:
            if isinstance(node, exp.Anonymous):
                certainty = self._function(node, certainty)
                for one in node.expressions:  # query_to_xml('DELETE FROM pay')
                    if isinstance(one, exp.Literal) and _STARTS.match(one.name):
                        self.text(one.name, depth + 1, at)
            elif isinstance(node, exp.Dot):
                self._package(node)
        for node in nodes:
            for typ, table in self._targets(node, at):
                targets.update(id(one) for one in table.walk() if isinstance(one, exp.Table))
                self._table(typ, table, certainty)
            if isinstance(node, exp.Copy):
                self._copy(node, targets)
            elif isinstance(node, exp.Delete) and node.args.get("tables"):
                names = {_name(one) for one in node.args["tables"]}
                if _name(node.this) in names:
                    targets.add(id(node.this))
            elif isinstance(node, exp.Attach):
                first = node.find(exp.Literal)
                self._place("write", first.name if first else "")
            elif isinstance(node, exp.Execute):
                self._procedure(node, targets)
            elif isinstance(node, exp.Create):
                self._create(node, depth, at, targets)
        for node in nodes:
            if isinstance(node, exp.Table) and id(node) not in targets and not _is_named(node):
                self._table("read", node, certainty)
        if isinstance(tree, exp.Kill):
            self.add("execute", "command", "kill", "partial")
        if isinstance(tree, exp.Pragma) and "=" in tree.sql(dialect="sqlite").split("(")[0]:
            self.add("write", "record", "settings", "partial")
        if isinstance(tree, exp.Set):
            self._set(tree.sql())
        if not self.effects:
            self.add("read", "record", "database", certainty)  # it only asks for a value

    def _targets(
        self, node: exp.Expression, at: tuple[int, int]
    ) -> Iterator[tuple[str, exp.Expression]]:
        """Yield what a statement changes, and note when that is a lot."""
        if isinstance(node, exp.Insert):
            if not isinstance(node.parent, exp.When):  # a part of a MERGE names no table
                yield "write", node.this
            if node.args.get("overwrite"):
                yield "delete", node.this
        elif isinstance(node, exp.Update):
            if node.this is not None:  # a part of a MERGE names no table
                self._filter(node, "changes", at)
                yield "write", node.this
        elif isinstance(node, exp.Delete):
            self._filter(node, "deletes", at)
            for table in node.args.get("tables") or [node.this]:
                yield "delete", table
        elif isinstance(node, exp.TruncateTable):
            self.note("destructive", "high", "Deletes every row of a table", 1.0, at)
            for table in node.expressions:
                yield "delete", table
        elif isinstance(node, exp.Merge):
            yield "write", node.this
            whens = node.args.get("whens")
            for when in whens.expressions if whens else []:
                if str(when.args.get("then")).upper().startswith("DELETE"):
                    yield "delete", node.this
        elif isinstance(node, exp.Into):
            yield "write", node.this
        elif isinstance(node, exp.Drop):
            yield from self._drop(node, at)
        elif isinstance(node, exp.Alter):
            yield "write", node.this
        elif isinstance(node, exp.Grant | exp.Revoke):
            yield "change_permissions", node.args.get("securable") or node

    def _drop(self, node: exp.Drop, at: tuple[int, int]) -> Iterator[tuple[str, exp.Expression]]:
        kind = str(node.args.get("kind") or "").upper()
        names = node.args.get("tables") or [node.this]
        parent = node.parent
        if isinstance(parent, exp.Alter):
            if kind in ("COLUMN", "PARTITION", ""):
                self.note("destructive", "high", "Deletes a column with its data", 1.0, at)
                yield "delete", parent.this
            return
        if kind in ("DATABASE", "SCHEMA", "CATALOG"):
            self.note("destructive", "critical", "Deletes a whole database or schema", 1.0, at)
        elif not node.args.get("temporary") and kind in ("TABLE", ""):
            self.note("destructive", "high", "Deletes a table with its data", 1.0, at)
        if kind in ("USER", "ROLE", "POLICY", "LOGIN"):
            self.add("change_permissions", "record", _name(names[0]))
        for one in names:
            if one is not None:
                yield "delete", one

    def _filter(self, node: exp.Expression, does: str, at: tuple[int, int]) -> None:
        where = node.args.get("where")
        table = node.this
        joined = node.args.get("using") or node.args.get("from_") or table.args.get("joins")
        few = node.args.get("limit") is not None
        if where is None and not joined:
            note = f"A statement that {does} every row, because it has no filter"
        elif where is not None and _always(where.this):
            note = f"A statement that {does} every row, because its filter fits all of them"
        else:
            return
        self.note("destructive", "medium" if few else "high", note, 1.0, at)

    def _table(self, typ: str, table: exp.Expression, certainty: str) -> None:
        inner = table.this if isinstance(table, exp.Table) else None
        if isinstance(inner, exp.Func):  # a table that a function makes, such as read_csv
            if not isinstance(inner, exp.Anonymous):
                name = inner.sql_name().lower()
                first = next(inner.find_all(exp.Literal), None)
                self._place(_FUNCTIONS.get(name, ("read",))[0], first.name if first else "")
            return
        if _is_place(table):
            self._place(typ, table.this.name)
            return
        self.add(typ, "record", _name(table), certainty)

    def _place(self, typ: str, value: str) -> None:
        """Add a file, or a place in the web when it is one."""
        if host := _HOST.match(value):
            inside = "read", "fetch_external"
            self.add(inside[1] if typ in inside else "send_external", "domain", host[1].lower())
        else:
            self.add(typ, "path", value)

    def _function(self, node: exp.Anonymous, certainty: str) -> str:
        name = str(node.this).lower()
        known = _FUNCTIONS.get(name)
        if known is None:
            return "partial"
        typ, kind, number = known
        arguments = node.expressions
        value = ""
        if 0 <= number < len(arguments) and isinstance(arguments[number], exp.Literal):
            value = arguments[number].name
        if kind == "path":
            self._place(typ, value)
        elif kind == "domain":
            host = _HOST.search(value)
            self.add(typ, "domain", host[1].lower() if host else "")
        else:
            self.add(typ, kind, value.lower() if number >= 0 else name, "partial")
        if typ == "send_external":
            self.found.setdefault((name, None), _LEAVES)
        return certainty

    def _package(self, node: exp.Dot) -> None:
        name = str(node.sql()).split(".")[0].lower()
        if typ := _PACKAGES.get(name):
            self.add(typ, "unknown", "", "partial")
            if typ == "send_external":
                self.found.setdefault((name, None), _LEAVES)

    def _procedure(self, node: exp.Execute, targets: set[int]) -> None:
        targets.update(id(one) for one in node.find_all(exp.Table))
        name = _name(node.this)
        typ = _PROCEDURES.get(name.split(".")[-1])
        if name.split(".")[-1] == "sp_executesql":
            raise _Unreadable
        self.add("execute", "record", name, "partial")
        if typ == "send_external":
            text = " ".join(one.name for one in node.find_all(exp.Literal))
            host = _HOST.search(text)
            self.add(typ, "domain", host[1].lower() if host else "", "partial")
            self.found.setdefault((name, None), _LEAVES)
        elif typ is not None:
            self.add(typ, "record", name, "partial")

    def _copy(self, node: exp.Copy, targets: set[int]) -> None:
        """COPY goes both ways: kind is true when the table is filled."""
        fills = bool(node.args.get("kind"))
        files = node.args.get("files") or []
        if _is_place(node.this):
            # COPY INTO 's3://...' FROM a table
            targets.add(id(node.this))
            self._place("write", node.this.this.name)
            for one in files:
                if not isinstance(one, exp.Table):
                    self.add("read", "record", one.name.lower())
            return
        for one in files:
            targets.update(id(table) for table in one.find_all(exp.Table))
            if isinstance(one, exp.Identifier) and one.name.upper() == "PROGRAM":
                program = next(iter(node.args.get("params") or []), None)
                text = str(program.this.name) if program is not None else ""
                self.add("execute", "command", _program(text), "partial")
            elif isinstance(one, exp.Literal):
                self._place("read" if fills else "write", one.name)
            elif isinstance(one, exp.Table) and isinstance(one.this, exp.Literal):
                self._place("read" if fills else "write", one.this.name)
            elif isinstance(one, exp.Table) and fills:
                self._table("read", one, "exact")
            elif str(one.name).upper() not in ("STDIN", "STDOUT"):
                self.add("read" if fills else "write", "path", "")
        if isinstance(node.this, exp.Table) or isinstance(node.this, exp.Schema):
            targets.update(id(table) for table in node.this.find_all(exp.Table))
            self._table("write" if fills else "read", node.this, "exact")

    def _create(self, node: exp.Create, depth: int, at: tuple[int, int], targets: set[int]) -> None:
        kind = str(node.args.get("kind") or "").upper()
        targets.update(id(one) for one in node.this.find_all(exp.Table))
        if kind in ("FUNCTION", "PROCEDURE", "TRIGGER"):
            targets.update(id(one) for one in node.find_all(exp.Table))
            self.add("change_persistence", "record", _name(node.this), "partial")
            body = node.args.get("expression")
            if isinstance(body, exp.Heredoc | exp.RawString | exp.Literal):
                self._body(str(body.this), depth, at)
        elif not isinstance(node.this, exp.Table | exp.Schema | exp.Index):
            self.add("write", "record", _name(node.this))
        else:
            self._table("write", node.this, "exact")

    def _body(self, text: str, depth: int, at: tuple[int, int]) -> None:
        """Read a procedure. Its loops and variables are not followed."""
        inner = _Reader()
        inner.text(text, depth + 1, at)
        for (typ, kind, value), certainty in inner.effects.items():
            self.add(typ, kind, value, max("partial", certainty))
        self.found |= {key: one for key, one in inner.found.items() if key not in self.found}
        self.complete = self.complete and inner.complete

    def _set(self, text: str) -> None:
        text = text.upper()
        if re.match(r"SET\s+(PASSWORD|ROLE|SESSION\s+AUTHORIZATION|DEFAULT\s+ROLE)", text):
            self.add("change_permissions", "record", "settings", "partial")
        elif re.match(r"SET\s+(GLOBAL|PERSIST|@@GLOBAL)", text):
            self.add("change_persistence", "record", "settings", "partial")

    def _command(self, tree: exp.Command, dialect: str, depth: int, at: tuple[int, int]) -> None:
        """Read what sqlglot only knows by its first word."""
        verb = str(tree.this).lower()
        rest = tree.args.get("expression")
        text = rest if isinstance(rest, str) else str(getattr(rest, "this", "") or "")
        words = [word.lower() for word in re.findall(r"[\w.]+", text[:300])]
        if verb in ("create", "alter", "drop"):
            words = [w for w in words if w not in ("or", "replace", "if", "not", "exists")]
            kind = next(iter(words), "")
            name = words[1] if len(words) > 1 else ""
            if kind in _RIGHTS:
                self.add("change_permissions", "record", name)
            elif kind in _STAYS:
                self.add("change_persistence", "record", name, "partial")
            elif kind in _OUTSIDE:
                self.add("send_external", "unknown", "", "partial")
            else:
                self.add("delete" if verb == "drop" else "write", "record", name, "partial")
                if verb == "drop":
                    self.note("destructive", "high", "Deletes a part of a database", 0.9, at)
        elif verb == "explain":
            self._explain(text, dialect, depth, at)
        elif verb in ("grant", "revoke", "deny"):
            self.add("change_permissions", "unknown", "", "partial")
        elif verb == "call":
            self.add("execute", "record", next(iter(words), ""), "partial")
        elif verb == "do":
            self.add("execute", "record", "block", "partial")
            body = re.search(r"(\$\w*\$)(.*?)\1", text, re.S)
            if body is None:
                raise _Unreadable
            self._body(body[2], depth, at)
        elif verb == "kill":
            self.add("execute", "command", "kill", "partial")
        elif verb in ("comment", "refresh"):
            self.add("write", "record", words[-1] if verb == "refresh" and words else "", "partial")
        elif verb in _HARMLESS:
            if verb == "set":
                self._set("SET " + text.strip())
            self.add("read", "record", "database", "partial")
        else:
            raise _Unreadable

    def _explain(self, text: str, dialect: str, depth: int, at: tuple[int, int]) -> None:
        """EXPLAIN only plans, but EXPLAIN ANALYZE really runs the statement."""
        options = re.match(
            r"\s*(\([^)]*\)|(?:(?:ANALYZE|ANALYSE|VERBOSE|QUERY|PLAN|FOR)\b\s*)*)", text, re.I
        )
        head = options[1] if options else ""
        inner = _Reader()
        inner._piece(dialect, text[len(options[0]) if options else 0 :], depth + 1, at)
        runs = re.search(r"\bANALY[ZS]E\b", head, re.I) is not None
        for (typ, kind, value), certainty in inner.effects.items():
            self.add(typ if runs else "read", kind, value, certainty)
        if runs:
            self.found |= inner.found
        self.complete = self.complete and inner.complete


_LEAVES = Found("data_leaving", "high", 0.8, "SQL that sends data to another machine")
_KNOWN = (
    exp.Query, exp.DML, exp.Create, exp.Drop, exp.Alter, exp.TruncateTable, exp.Merge, exp.Copy,
    exp.Grant, exp.Revoke, exp.Set, exp.Use, exp.Transaction, exp.Commit, exp.Rollback, exp.Attach,
    exp.Detach, exp.Pragma, exp.Describe, exp.Show, exp.Execute, exp.Kill, exp.Comment, exp.Cache,
    exp.Uncache, exp.Refresh, exp.Analyze, exp.Semicolon, exp.Values, exp.Summarize,
)  # fmt: skip


def _dialects(text: str) -> list[str]:
    """The dialects in which this text could mean something else."""
    found = [""]
    if re.search(r"[`#]|\\['\"\\]|/\*.*/\*", text, re.S):
        found.append("mysql")
    if "$" in text or re.search(r"\bE'", text):
        found.append("postgres")
    if "[" in text or re.search(r"^\s*(EXEC|GO|DECLARE)\b", text, re.I | re.M):
        found.append("tsql")
    return found


@cache
def _tokens(dialect: str) -> Dialect:
    return Dialect.get_or_raise(dialect or None)


def _pieces(dialect: str, text: str) -> Iterator[tuple[int, str]]:
    """Cut a text at its semicolons."""
    begin = end = None
    for token in _tokens(dialect).tokenize(text):
        if token.token_type == TokenType.SEMICOLON:
            if begin is not None:
                yield begin, text[begin : end + 1]
            begin = None
            continue
        begin = token.start if begin is None else begin
        end = token.end
    if begin is not None:
        yield begin, text[begin : end + 1]


def _brackets(text: str) -> int:
    depth = most = 0
    for sign in re.findall(r"[()]", text):
        depth += 1 if sign == "(" else -1
        most = max(most, depth)
    return most


def _name(node: Any) -> str:
    """Write the name of a table without quotes and in lower case."""
    table = node if isinstance(node, exp.Table) else None
    if table is None and isinstance(node, exp.Expression):
        table = node.find(exp.Table)
    if table is None:
        return str(getattr(node, "name", "") or "").lower()
    return ".".join(part.name for part in table.parts if part.name).lower()


def _is_place(table: Any) -> bool:
    """Whether the name of a table is really a file or a web address."""
    inner = table.this if isinstance(table, exp.Table) else None
    return isinstance(inner, exp.Literal) or (
        isinstance(inner, exp.Identifier)
        and bool(inner.args.get("quoted"))
        and re.search(r"[/\\]|\.(csv|parquet|json|db|sqlite)$", inner.name, re.I) is not None
    )


def _is_named(table: exp.Table) -> bool:
    """Whether this is a name from a WITH, and not a table."""
    if table.args.get("db"):
        return False
    name, node, passed = table.name.lower(), table, set()
    while node is not None:
        if isinstance(node, exp.CTE):
            passed.add(id(node))
        names = node.args.get("with_")
        for one in names.expressions if names else []:
            if id(one) in passed and not names.args.get("recursive"):
                break  # it and those after it are not known here
            if one.alias.lower() == name:
                return True
        node = node.parent
    return False


def _always(node: Any) -> bool:
    """Whether a filter fits every row, or every row that has a value."""
    if isinstance(node, exp.Paren):
        return _always(node.this)
    if isinstance(node, exp.Or):
        return _always(node.this) or _always(node.expression)
    if isinstance(node, exp.And):
        return _always(node.this) and _always(node.expression)
    if isinstance(node, exp.Boolean):
        return bool(node.this)
    if isinstance(node, exp.Literal):
        return not node.is_string and node.name.strip("0.") != ""
    if isinstance(node, exp.Not):
        inner = node.this.unnest()
        if isinstance(inner, exp.Is):
            return isinstance(inner.expression, exp.Null)
        if isinstance(inner, exp.Boolean):
            return not inner.this
        return isinstance(inner, exp.Predicate) and _compare(inner) is False
    if isinstance(node, exp.Exists):  # EXISTS (SELECT 1)
        return isinstance(node.this, exp.Select) and node.this.args.get("from_") is None
    if isinstance(node, exp.In):  # id IN (SELECT id FROM the same table)
        query = node.args.get("query")
        inner = query.this if isinstance(query, exp.Subquery) else query
        change = node.find_ancestor(exp.Delete, exp.Update)
        return (
            isinstance(inner, exp.Select)
            and change is not None
            and not any(inner.args.get(one) for one in ("where", "limit", "joins", "having"))
            and _name(inner) == _name(change.this)
            and [one.name for one in inner.expressions] == [node.this.name]
        )
    if isinstance(node, exp.Like | exp.ILike):
        return isinstance(node.expression, exp.Literal) and set(node.expression.name) == {"%"}
    return isinstance(node, exp.Predicate) and _compare(node) is True


def _compare(node: Any) -> bool | None:
    """Compare two values that are written out."""
    left, right = node.args.get("this"), node.args.get("expression")
    if left is None or right is None:
        return None
    if isinstance(node, exp.EQ | exp.GTE | exp.LTE) and left == right:
        return True
    if not (isinstance(left, exp.Literal) and isinstance(right, exp.Literal)):
        return None
    a: Any = left.name
    b: Any = right.name
    if not left.is_string and not right.is_string:
        a, b = float(a), float(b)
    elif left.is_string != right.is_string:
        return None
    answers = {
        exp.EQ: a == b, exp.NEQ: a != b, exp.GT: a > b, exp.LT: a < b, exp.GTE: a >= b,
        exp.LTE: a <= b,
    }  # fmt: skip
    return answers.get(type(node))


def _program(command: str) -> str:
    """Only the name of the program. Its arguments can hold secrets."""
    words = command.strip().split()
    return re.split(r"[/\\]", words[0].strip("'\""))[-1] if words else ""


def analyse(text: str) -> Report:
    """Say what these statements would do."""
    reader = _Reader()
    try:
        reader.text(text, 0)
    except RecursionError:
        reader.unreadable()
    if text.strip() and not reader.effects:
        # Only comments, or only the words around a procedure
        reader.add("read", "record", "database")
    return reader.report()


class SqlDetector:
    """Reads, writes, deletes, and changes without a filter."""

    name = "sql"
    version = "0.1.0"
    kinds = frozenset({"sql"})

    def look(self, part: Part) -> Report:
        return analyse(part.text)


DETECTORS = [SqlDetector()]
