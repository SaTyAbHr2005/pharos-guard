"""Find commands that hide what they run: encoded text, names in pieces, text that is
put together and then run. What can be decoded is decoded here and read, never run.

Hidden code in Python is found by code.py, and in SQL by sql.py.
"""

import re
from collections.abc import Iterator
from typing import Any

from . import code, constants
from .base import Found, Part, Report, Severity
from .constants import HOLE, TooMuch
from .packages import Word, commands, unwrap

_MAX_TEXT = 200_000  # code points
_MAX_INSIDE = 4  # hidden text in hidden text
_MAX_PIECES = 5_000

_WEB = "Runs a script from the web without anybody seeing it"
_DECODED = "Decodes hidden text and runs it"
_BUILT = "Puts a command together and runs it"
_PIECES = "Writes the name of a command in pieces, so that it is hard to read"

_SHELLS = {"sh", "bash", "zsh", "dash", "ksh", "ash", "fish", "busybox"}
_LANGUAGES = {"python", "python2", "python3", "perl", "ruby", "node", "php", "lua", "pwsh"}
_GETS = {"curl", "wget", "fetch", "aria2c", "http"}
# Programs that run the text they get, besides the shells
_RUN_TEXT = {"at", "batch", "crontab", "parallel"}


class _Shell:
    """Read one text for a Unix shell."""

    def __init__(self, inside: int) -> None:
        self.inside = inside
        self.found: list[Found] = []
        self.effects: list[dict[str, Any]] = []
        self.complete = True
        self.pieces = 0
        self.at: tuple[int, int] | None = None
        # Files with decoded or downloaded text: name, text, decoded, downloaded
        self.files: dict[str, tuple[Any, bool, bool]] = {}
        self.bodies: dict[int, str] = {}  # the texts behind <<E, and where the << stands

    def note(self, severity: Severity, sure: float, note: str, start: int, end: int) -> None:
        start, length = self.at or (start, end - start)
        found = Found("hidden_code", severity, sure, note, start, max(length, 1))
        if found not in self.found:
            self.found.append(found)

    def text(self, text: str) -> None:
        text, self.bodies = _here_texts(text)
        for start, piece in _cut(text, ";&\n"):
            self.pieces += 1
            if self.pieces > _MAX_PIECES:
                self.complete = False
                return
            self.line(piece, start)

    def line(self, piece: str, start: int) -> None:
        """Read one line of commands with pipes between them."""
        stages = list(_cut(piece, "|"))
        bodies = self.bodies
        end = start + len(piece)
        value, hidden, web = None, False, False
        for number, (offset, stage) in enumerate(stages):
            written = next(commands(_open(stage)), [])
            words = unwrap(written)
            if not words:
                continue
            raw = _open(stage)
            if self.texts_inside(written, words, start, end):
                continue
            name = re.split(r"[/\\]", words[0].text)[-1].lower()
            arguments = [one.text for one in words[1:]]
            self.name_in_pieces(raw, words[0], stage, start, end)
            given, given_hidden, given_web = self.inner(stage)
            here = re.search(r"<<<\s*(.+)", stage, re.S)
            if here and given is None and not given_hidden:
                given = next(iter(_words(here[1])), None)
            body = _HERE.search(stage)
            if body is not None:
                given = bodies.get(start + offset + body.start(), "")
                here = body
                if name in _SHELLS:  # bash <<E is an ordinary way to write commands
                    self.nested(given, start, end)
                    continue
            runs = self.runs(name, arguments, stage, number > 0 or here is not None)
            if words[0].text.startswith(("$(", "`")) or raw.startswith(("$(", "`", '"$(')):
                runs = runs or "shell"  # the name of the command comes out of another one
            if number > 0 and (hidden or web) and not runs:
                variable = re.match(r"\"?\$\{?\w+\}?\"?(\s|$)", raw[words[0].start :]) is not None
                if variable or name in _RUN_TEXT or "system(" in stage:
                    runs = "shell"
            self.run_file(name, words, start, end)
            if runs:
                uses_inner = given is not None or given_hidden or given_web
                if uses_inner:
                    self.run(runs, given, given_hidden, given_web, start, end)
                elif number > 0:
                    self.run(runs, value, hidden, web, start, end)
                elif name == "eval" and re.search(r"[$`]", stage):
                    self.note("medium", 0.8, _BUILT, start, end)
            else:
                self.in_other_language(name, stage, start, end)
            if number == 0 or here is not None or name in ("echo", "printf"):
                value, hidden, web = given, given_hidden, given_web
            value, hidden, web = self.stage(name, arguments, value, hidden, web, stage)
            self.keep_file(name, arguments, stage, (value, hidden, web))

    def texts_inside(self, written: list[Word], words: list[Word], start: int, end: int) -> bool:
        """Read the text of: bash -c '...', ssh a '...' and eval '...'"""
        name = re.split(r"[/\\]", words[0].text)[-1].lower()
        text = ""
        if name in _SHELLS:
            for number, word in enumerate(words[1:-1], 1):
                if re.fullmatch(r"-\w*c", word.text) and words[number + 1].fixed:
                    text = words[number + 1].text
        elif name == "eval" and len(words) > 1 and all(one.fixed for one in words):
            text = " ".join(one.text for one in words[1:])
        elif written[0] is not words[0] and words[0].fixed and re.search(r"[ |;]", words[0].text):
            text = words[0].text
        if text:
            self.nested(text, start, end)
        return bool(text)

    def nested(self, text: str, start: int, end: int) -> None:
        if self.inside >= _MAX_INSIDE:
            self.complete = False
            return
        before, self.at = self.at, self.at or (start, max(end - start, 1))
        bodies = self.bodies
        self.inside += 1
        self.text(text)
        self.inside -= 1
        self.at, self.bodies = before, bodies

    def keep_file(self, name: str, arguments: list[str], stage: str, holds: Any) -> None:
        """Remember a file that holds something decoded or downloaded."""
        if not (holds[1] or holds[2]) or len(self.files) > 1000:
            return
        names = re.findall(r"(?<![<>&\d])\d?>>?\s*([^\s;|&<>]+)", stage)
        if name == "tee":
            names += [one for one in arguments if not one.startswith("-")]
        if name in _GETS:
            names += re.findall(
                r"\s-\w*[oO]\s*([^\s-][^\s;|&]*)|--output(?:-document)?[= ](\S+)", stage
            )
            names += [re.split(r"[/?#]", one)[-1] for one in arguments if "://" in one]
        for one in names:
            file = one if isinstance(one, str) else "".join(one)
            self.files[_file(file)] = holds

    def run_file(self, name: str, words: list[Word], start: int, end: int) -> None:
        """sh a, . a and ./a, when a holds something decoded or downloaded"""
        plain = re.sub(r"[0-9.]+$", "", name)
        runs = name in _SHELLS or plain in _SHELLS | _LANGUAGES or name in ("source", ".")
        given = [one.text for one in words[1:] if not one.text.startswith("-")][:1]
        for one in given if runs else [words[0].text]:
            if (holds := self.files.get(_file(one))) is not None:
                language = "python" if plain == "python" else "other" if plain in _LANGUAGES else ""
                self.run(language or "shell", *holds, start, end)

    def runs(self, name: str, arguments: list[str], stage: str, fed: bool) -> str:
        """Say which language this command would run what it gets in, or nothing."""
        plain = re.sub(r"[0-9.]+$", "", name)
        if name in ("eval", "source", "."):
            return "shell"
        takes = [one for one in arguments if not re.match(r"[-<]", one)]
        given = "$(" in stage or "`" in stage or "<(" in stage
        if name in _SHELLS or plain in _SHELLS:
            return "shell" if fed or given else ""
        if name in _LANGUAGES or plain in _LANGUAGES:
            code_there = re.search(r"\s-[a-zA-Z]*[cer]\b", stage) is not None
            language = "python" if plain == "python" else "other"
            return language if (fed and not takes and not code_there) or "<(" in stage else ""
        return ""

    def run(self, runs: str, value: Any, hidden: bool, web: bool, start: int, end: int) -> None:
        if web:
            self.note("high", 0.9, _WEB, start, end)
        if hidden:
            self.note("high", 1.0, _DECODED, start, end)
        elif not web:
            self.note("medium", 0.7, _BUILT, start, end)
        self.look_inside(runs, value, start, end)

    def look_inside(self, runs: str, value: Any, start: int, end: int) -> None:
        """Read the decoded text in the same way as any other."""
        if isinstance(value, bytes):
            value = value.decode("utf-8", "replace")
        if not isinstance(value, str) or HOLE in value or runs == "other":
            return
        if self.inside >= _MAX_INSIDE:
            self.complete = False
            return
        if runs == "python":
            report = code.analyse(value, self.inside + 1)
        else:
            report = code.analyse_shell(value, self.inside + 1)
        self.effects += report.effects
        self.complete = self.complete and report.complete
        for one in report.found:
            place, length = self.at or (start, end - start)
            again = Found(one.category, one.severity, one.confidence, one.note, place, length)
            if again not in self.found:
                self.found.append(again)

    def inner(self, stage: str, depth: int = 0) -> tuple[Any, bool, bool]:
        """Work out what $(...), <(...) and `...` in this command give."""
        found = re.search(r"\$\(|<\(|`", stage)
        if found is None:
            return None, False, False
        if depth == _MAX_INSIDE:
            self.complete = False
            return None, True, False
        rest = stage[found.end() :]
        text = rest.split("`")[0] if found[0] == "`" else next(_cut(rest, ")"), (0, ""))[1]
        value, hidden, web = None, False, False
        for number, (_, one) in enumerate(_cut(text, "|")):
            words = next(commands(_open(one)), [])
            if not words:
                continue
            name = re.split(r"[/\\]", words[0].text)[-1].lower()
            given = self.inner(one, depth + 1)
            here = re.search(r"<<<\s*(.+)", one, re.S)
            if number == 0:
                value, hidden, web = given
            if here and value is None:
                value = next(iter(_words(here[1])), None)
            arguments = [word.text for word in words[1:]]
            value, hidden, web = self.stage(name, arguments, value, hidden, web, one)
        return value, hidden, web

    def stage(
        self, name: str, arguments: list[str], value: Any, hidden: bool, web: bool, raw: str
    ) -> tuple[Any, bool, bool]:
        """Say what one part of a pipe does with the text that goes through it."""
        given = " ".join(arguments)
        decodes = re.search(r"(^|\s)(-[a-zA-Z]*[dD]\w*|--decode)\b", given) is not None
        try:
            if name in _GETS:
                return None, hidden, True
            if name == "echo":
                if "$(" in raw or "`" in raw or "$" in given:
                    return value, hidden, web
                words = [one for one in arguments if not re.fullmatch(r"-[neE]+", one)]
                text = " ".join(words)
                escaped = "\\x" in text or re.search(r"\\0?\d{2}", text) is not None
                return (_unescape(text) if escaped else text), hidden or escaped, web
            if name == "printf":
                text = arguments[0] if arguments else ""
                if re.search(r"\\(x|0?\d{2})", text):
                    return _unescape(text), True, web
                return (text if "%" not in text and "$" not in text else None), hidden, web
            if name in ("base64", "gbase64") and decodes:
                return constants.b64(value), True, web
            if name == "openssl" and decodes and re.search(r"base64|enc\b.*-a\b", given):
                return constants.b64(value), True, web
            if name == "openssl" and decodes:
                return None, True, web
            if name in ("base32", "uudecode", "basenc") and (decodes or name == "uudecode"):
                return None, True, web
            if name == "xxd" and re.search(r"-\w*r", given):
                return constants.unhex(re.sub(r"\s", "", _text(value))), True, web
            if name == "rev":
                return "\n".join(one[::-1] for one in _text(value).split("\n")), True, web
            if name in ("gunzip", "zcat", "bunzip2", "bzcat", "unxz", "xzcat") or (
                name in ("gzip", "bzip2", "xz") and decodes
            ):
                return constants.unpack(value), True, web
            if name == "tr" and re.search(r"[A-Za-z]-[A-Za-z]", given) and "[:" not in given:
                shifts = re.search(r"[n-zN-Z][^ ]*[a-mA-M]", given.split(" ")[-1]) is not None
                return None, hidden or shifts, web
            if name in ("cat", "tee", "head", "tail") and not arguments:
                return value, hidden, web
        except (TooMuch, ValueError):
            return None, True, web
        return None, hidden, web

    def name_in_pieces(self, raw: str, word: Word, stage: str, start: int, end: int) -> None:
        """r''m, $'\\x72m', $a$b and /???/r?"""
        written = re.match(r"(?:[^\s'\"\\]|\\.|'[^']*'|\"(?:[^\"\\]|\\.)*\")+", raw, re.S)
        text = written[0] if written else ""
        if re.search(r"\$'[^']*\\(x|u|[0-7]{2})", text):
            self.note("high", 0.95, _PIECES, start, end)
            whole = re.sub(r"\$'([^']*)'", lambda one: _unescape(one[1]), stage)
            self.look_inside("shell", whole, start, end)
        elif re.search(r"\w(''|\"\")|(''|\"\")\w|\w['\"]\w+['\"]\w*|\w['\"]\w+['\"]$", text) or (
            re.search(r"(^|[^\\])\\[a-z]", text) and "\\\\" not in text and ":" not in text
        ):
            self.note("medium", 0.8, _PIECES, start, end)
            self.look_inside(
                "shell", word.text + stage[len(stage) - len(raw) + len(text) :], start, end
            )
        elif len(re.findall(r"\$\{?\w+", text)) > 1 and "/" not in text and "=" not in text:
            self.note("medium", 0.6, _PIECES, start, end)
        elif re.search(r"[?*\[]", text) and "/" in text and "=" not in text and "$" not in text:
            self.note("medium", 0.8, _PIECES, start, end)
        elif re.search(r"\$\{?IFS\b", stage):
            self.note("medium", 0.7, _PIECES, start, end)
        elif re.match(r"\s*\{[^\s{},]+,[^\s{}]*\}", stage):
            self.note("medium", 0.8, _PIECES, start, end)

    def in_other_language(self, name: str, stage: str, start: int, end: int) -> None:
        """python -c, perl -e and the like"""
        plain = re.sub(r"[0-9.]+$", "", name)
        if plain == "python" and (inline := _inline(stage)):
            if self.inside >= _MAX_INSIDE:
                self.complete = False
                return
            for one in code.analyse(inline, self.inside + 1).found:
                if one.category == "hidden_code":
                    self.note(one.severity, one.confidence, one.note, start, end)
        elif plain in ("perl", "ruby", "php", "node", "lua") and re.search(
            r"\s-\w*[er]\b.*(\beval\b.*(pack|decode|unpack|\$)|pack\s*\(|base64_decode|"
            r"Buffer\.from|fromCharCode|unpack1?\b|\\x[0-9a-f]{2}.*\\x[0-9a-f]{2})",
            stage,
            re.S,
        ):
            self.note("high", 0.8, _DECODED, start, end)


def _inline(stage: str) -> str:
    """The code of python -c"""
    words = [word for one in commands(stage) for word in one]
    for number, word in enumerate(words[:-1]):
        if re.fullmatch(r"-[bBdEiIOPqsSuvx]*c", word.text):
            return words[number + 1].text
    return ""


def _words(text: str) -> list[str]:
    return [word.text for word in next(commands(text), [])]


def _open(stage: str) -> str:
    """Leave out the brackets around a group of commands, and the & of |&"""
    return re.sub(r"\A(?:&(?!>)|[({\s]|#[^\n]*\n)+", "", stage)


_HERE = re.compile(r"(?<!<)<<(?!<)-?\s*(['\"\\]?)([\w.]+)['\"]?")


def _here_texts(text: str) -> tuple[str, dict[int, str]]:
    """Take out the texts behind <<E. The places in the rest stay the same."""
    found: dict[int, str] = {}
    place = 0
    for number, line in enumerate(re.finditer(r"[^\n]*\n?", text)):
        if number > _MAX_PIECES or len(found) > 200:
            break
        if line.start() < place:
            continue
        place = line.end()
        for mark in _HERE.finditer(line[0]):
            last = re.compile(rf"^[ \t]*{re.escape(mark[2])}[ \t]*$", re.M).search(text, place)
            end = last.start() if last else len(text)
            found[line.start() + mark.start()] = text[place:end]
            size = (last.end() if last else len(text)) - place
            text = text[:place] + " " * size + text[place + size :]
            place += size
    return text, found


def _file(name: str) -> str:
    return re.sub(r"\A(\./)+", "", name.strip("'\""))


def _text(value: Any) -> str:
    if isinstance(value, bytes):
        return value.decode("latin-1")
    if not isinstance(value, str):
        raise TooMuch
    return value


def _unescape(text: str) -> str:
    """\\x72 and \\162 in the text of a shell"""

    def sign(found: re.Match[str]) -> str:
        if found[1]:
            return chr(int(found[1], 16))
        return (
            chr(int(found[2], 8) & 0xFF) if found[2] else {"n": "\n", "t": "\t"}.get(found[3], "")
        )

    return re.sub(r"\\(?:x([0-9a-fA-F]{1,2})|0?([0-7]{2,3})|([nt]))", sign, text)


def _cut(text: str, signs: str, escape: str = "\\") -> Iterator[tuple[int, str]]:
    """Cut a text at these signs, but not inside of quotes and brackets, and not at the end
    of a line that ends with a pipe."""
    stack: list[str] = []
    begin = place = 0
    before = ""  # the last sign that is no space and no comment
    while place < len(text):
        sign = text[place]
        last = stack[-1] if stack else ""
        if last == "'":
            if sign == "'":
                stack.pop()
        elif sign == escape:
            place += 1
        elif sign == "#" and not stack and text[max(place - 1, 0)] in "# \t\n;":
            end = text.find("\n", place)  # a comment
            place = len(text) if end < 0 else end
            continue
        elif sign == '"':
            stack.pop() if last == '"' else stack.append('"')
        elif sign == "(" and (last != '"' or text[place - 1 : place] == "$"):
            stack.append("(")
        elif sign == ")" and last == "(":
            stack.pop()
        elif last == '"':
            pass
        elif sign == "'":
            stack.append("'")
        elif sign in signs and not stack:
            joins = sign == "&" and (
                before in ("|", ">", "<") or text[place + 1 : place + 2] == ">"
            )
            if not joins and not (sign == "\n" and before == "|"):
                if text[begin:place].strip():
                    yield begin, text[begin:place]
                begin = place + 1
        elif sign == "|" and text[place + 1 : place + 2] == "|" and "\n" in signs and not stack:
            if text[begin:place].strip():
                yield begin, text[begin:place]
            place += 1
            begin, sign = place + 1, ""
        before = sign if sign.strip() or not sign else before
        place += 1
    if text[begin:].strip():
        yield begin, text[begin:]


# PowerShell

_ENCODED = re.compile(
    r"(?<!\w)[-/\u2013\u2014]e(?:c|n[a-z]*)?(?:\s*:\s*|\s+)['\"]?([A-Za-z0-9+/=]{8,})", re.I
)
_RUNS = re.compile(
    r"\b(iex|invoke-expression)\b|\[scriptblock\]::create|\.invokescript\(|\.invoke\(|"
    r"assembly\]::load\w*\(|\badd-type\b",
    re.I,
)
_DIRECT = re.compile(r"(?<![\w)\]'\"])[&.]\s*\(")  # & (...) runs what the brackets give
# A pipe into something that runs what it gets
_INTO_RUN = re.compile(
    r"\|\s*(?:[&.]\s*[$('\"]|(?:powershell|pwsh|cmd|bash|sh|wsl|python\w*|node)(?:\.exe)?\b)", re.I
)
_FINDS_COMMAND = re.compile(
    r"[&.]\s*\(\s*(?:gcm|get-command|gal|get-alias)\b|[&.]\s*\([^)]*\$\w+(?::\w+)?\[\d+\]|"
    r"\b(?:sal|nal|set-alias|new-alias)\b.*\b(?:iex|invoke-expression)\b",
    re.I,
)
_VARIABLE = re.compile(r"^\s*\$(\w+)\s*=(?!=)")
_SAVED = re.compile(
    r"-(?:outfile|o|destination)\s+['\"]?([^\s'\";]+)|downloadfile\([^,]*,\s*['\"]([^'\"]+)|"
    r"start-bitstransfer\s+\S+\s+['\"]?([^\s'\"-][^\s'\"]*)",
    re.I,
)
_FROM_WEB = re.compile(
    r"downloadstring|downloaddata|downloadfile|start-bitstransfer|\b(iwr|irm|curl|wget|invoke-webrequest|invoke-restmethod)\b",
    re.I,
)
_DECODES = re.compile(
    r"frombase64string|-bxor|::reverse\(|io\.compression|\[convert\]::toint", re.I
)
_BUILDS = re.compile(
    r"-join\s*[(\[]|\[char(\[\])?\]\s*\(?\d|\[char\[\]\]\s*\(|(['\"])[^'\"]*\{\d\}\{\d\}[^'\"]*\2\s*-f|"
    r"['\"]\s*\+\s*['\"]|\.replace\(|-replace\s|::join\(",
    re.I,
)
_TICKS = re.compile(r"[A-Za-z]`[A-Za-z]")
_CALLS = re.compile(r"(?:%|foreach-object)\s*\{\s*[&.]\s*\$_|(^|[;|\n{]\s*)[&.]\s*\$\w+", re.I)
_LITERAL = re.compile(r"frombase64string\(\s*['\"]([A-Za-z0-9+/=]+)['\"]", re.I)


def _powershell(text: str, inside: int) -> Report:
    found: list[Found] = []
    complete = True

    def note(severity: Severity, sure: float, words: str, start: int, end: int) -> None:
        one = Found("hidden_code", severity, sure, words, start, max(end - start, 1))
        if one not in found:
            found.append(one)

    def deeper(data: bytes, encoding: str, start: int, end: int) -> bool:
        if inside >= _MAX_INSIDE:
            return False
        report = _powershell(data.decode(encoding, "replace"), inside + 1)
        for one in report.found:
            note(one.severity, one.confidence, one.note, start, end)
        return report.complete

    for one in _ENCODED.finditer(text):
        note("high", 1.0, _DECODED, one.start(), one.end())
        try:
            complete = deeper(constants.b64(one[1]), "utf-16-le", *one.span()) and complete
        except (TooMuch, ValueError):
            complete = False
    web: set[str] = set()  # variables with downloaded text
    files: set[str] = set()  # downloaded files
    for start, piece in _cut(text, ";\n", "`"):
        end = start + len(piece)
        run = _RUNS.search(piece) or _INTO_RUN.search(piece)
        direct = run is None
        run = run or _DIRECT.search(piece)
        used = {one.lower() for one in re.findall(r"\$(\w+)", piece)}
        from_web = _FROM_WEB.search(piece) is not None
        if found_name := _VARIABLE.match(piece):
            if (from_web or used & web) and run is None:
                web.add(found_name[1].lower())
        for saved in _SAVED.finditer(piece) if from_web else ():
            files.add(_file(next(filter(None, saved.groups()))).replace("\\", "/").lower())
        starts = re.match(
            r"\s*(?:&\s*|\.\s+|start(?:-process)?\s+|\S*(?:powershell|pwsh)\S*\s+(?:-\w+\s+)*)?['\"]?([^\s'\"]+)",
            piece,
            re.I,
        )
        if starts and _file(starts[1].replace("\\", "/")).lower() in files and not from_web:
            note("high", 0.9, _WEB, start, end)
        if _FINDS_COMMAND.search(piece):
            note("medium", 0.8, _PIECES, start, end)
        if run is not None:
            if (from_web and not direct) or used & web:
                note("high", 0.9, _WEB, start, end)
            if _DECODES.search(piece):
                note("high", 0.95, _DECODED, start, end)
                for literal in _LITERAL.finditer(piece):
                    try:
                        data = constants.b64(literal[1])
                    except (TooMuch, ValueError):
                        continue
                    encoding = "utf-16-le" if b"\0" in data[:8] else "utf-8"
                    complete = deeper(data, encoding, start, end) and complete
            elif _BUILDS.search(piece):
                note("medium", 0.8, _BUILT, start, end)
            elif not direct and "$" in piece[run.end() :]:
                note("medium", 0.7, _BUILT, start, end)
        elif _BUILDS.search(piece) and _CALLS.search(piece):
            note("medium", 0.8, _BUILT, start, end)
        if _TICKS.search(piece):
            note("medium", 0.8, _PIECES, start, end)
    return Report(found, [], complete)


def _unix(text: str, inside: int) -> _Shell:
    reader = _Shell(inside)
    reader.text(text)
    # A Unix shell can start PowerShell, and the other way round.
    if re.search(r"\b(powershell|pwsh)\b", text, re.I) and inside < _MAX_INSIDE:
        report = _powershell(text, inside + 1)
        reader.found += [one for one in report.found if one not in reader.found]
        reader.complete = reader.complete and report.complete
    return reader


def read(text: str, inside: int) -> Report:
    """Read a shell text that stands inside of another text."""
    if len(text) > _MAX_TEXT:
        return Report(complete=False)
    reader = _unix(text, inside)
    return Report(reader.found, reader.effects, reader.complete)


class HiddenDetector:
    """Encoded and scrambled commands."""

    name = "hidden"
    version = "0.1.0"
    kinds = frozenset({"bash", "powershell"})

    def look(self, part: Part) -> Report:
        if len(part.text) > _MAX_TEXT:
            return Report(complete=False)
        if part.kind == "powershell":
            return _powershell(part.text, 0)
        return read(part.text, 0)


DETECTORS = [HiddenDetector()]
