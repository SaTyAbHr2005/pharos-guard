"""Find keys, tokens and passwords.

This is the same check as guard/internal/leaks on the edge, function by function, so
that a text gets the same answer in both places. Both test suites read
guard/internal/leaks/testdata/cases.json. The formats come from formats.json, which a
Go test writes. Change the Go side first.
"""

import json
import re
from collections.abc import Callable
from importlib.resources import files
from typing import NamedTuple

from .base import Found, Part, Report

MAX_NAME = 128  # the end of a longer name decides
MAX_HARMLESS = 256  # a longer value is never a placeholder
MAX_REFUSED = 20  # so often a part of the text is read again
MAX_FOUND = 1000

_LETTERS = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
_ALNUM = frozenset(_LETTERS + "0123456789")
_WORD = _LETTERS + "0123456789_-."
_QUOTES = "\"'`"
_RANKS = {"low": 0, "medium": 1, "high": 2, "critical": 3}


class Kind(NamedTuple):
    """What a secret is, without its value."""

    note: str
    severity: str
    confidence: float


class Span(NamedTuple):
    """A secret between two positions."""

    start: int
    end: int
    kind: Kind


class Format(NamedTuple):
    """A secret that starts with fixed text."""

    prefix: str
    inside: re.Pattern[str]
    least: int
    dots: int
    kind: Kind


def _formats() -> list[Format]:
    rows = json.loads(files(__package__).joinpath("formats.json").read_text("utf-8"))
    return [
        Format(
            row["prefix"],
            re.compile(f"[{re.escape(row['inside'])}]*"),
            row["least"],
            row["dots"],
            Kind(row["note"], row["severity"], row["confidence"]),
        )
        for row in rows
    ]


FORMATS = _formats()

_PRIVATE_KEY = Kind("Private key", "critical", 1)
_GOOGLE_ACCOUNT = Kind("Google service account key", "critical", 1)
_TELEGRAM = Kind("Telegram bot token", "high", 0.9)
_ADDRESS_LOGIN = Kind("Password in an address", "high", 0.9)
_LOGIN_OPTION = Kind("Password in a command", "high", 0.9)
_PASSWORD_OPTION = Kind("Password in a command", "high", 0.8)
_SPOKEN = Kind("Password in a sentence", "high", 0.7)
_SIGNATURE = Kind("Signature in an address", "high", 0.9)
_COOKIE = Kind("Session cookie", "high", 0.8)
_PASSWORD = Kind("Password", "high", 0.8)

# The parts of a name that make its value a secret, without - _ . and spaces.
_KEYWORDS = (
    ("password", _PASSWORD),
    ("passwd", _PASSWORD),
    ("passphrase", _PASSWORD),
    ("pwd", _PASSWORD),
    ("token", Kind("Access token", "high", 0.8)),
    ("secret", Kind("Secret value", "high", 0.8)),
    ("apikey", Kind("API key", "high", 0.8)),
    ("accesskey", Kind("Access key", "high", 0.8)),
    ("privatekey", Kind("Private key", "critical", 0.8)),
    ("encryptionkey", Kind("Encryption key", "critical", 0.8)),
    ("signingkey", Kind("Signing key", "critical", 0.8)),
    ("accountkey", Kind("Azure storage key", "critical", 0.9)),
    ("secretaccesskey", Kind("AWS secret access key", "critical", 0.9)),
    ("authorization", Kind("Sign-in header", "high", 0.9)),
)


def _re(pattern: str, flags: int = 0) -> re.Pattern[str]:
    return re.compile(pattern, re.ASCII | flags)


# What can follow a keyword when the value only describes the secret.
_ABOUT = _re(
    r"s?(?:name|type|id|count|limit|len|size|file|path|dir|ur[il]|endpoint|policy|ttl|expir"
    r"|lifetime|field|label|prompt|enabled|required|usage|budget|version|manager|provider|ref"
    r"|regex|pattern|placeholder|store|reset|status|valid|strength|min|max|format|error|help"
    r"|description|stdin|per|used|left|less|class|rotat|chang|updat|creat|last|keyref|iz|ary)"
)
_PAGE_TOKEN = _re(r"(?:page|continuation|next)token\Z")
_MARKS = _re(r"\[SECRET(?: \d+)?\]")
_SCHEME = _re(r"[ \t]*[fbru$@]?\\*[\"'`]?[ \t]*(?:bearer|basic|token)[ \t]+", re.I)
_REFERENCE = _re(
    r"(?:(?:\$\{[^{}]*\}?|\$\([^)]*\)?|\$\{?\{\{[^}]*(?:\}\})?|\{\{[^}]*(?:\}\})?|\{[\w.]*\}"
    r"|\$env:\w+|\$[A-Za-z_]\w*|\$[0-9@*#?]|%\w+%|%[sdvq])[-_:./@]*)+\Z"
)
_SETTINGS = _re(
    r"(?:process\.env\b|os\.environ\b|os\.getenv\b|import\.meta\.env\b|env\.[A-Za-z_]|ENV\["
    r"|System\.getenv\b|getenv\()"
)
_TEMPLATE = _re(r"<[A-Za-z][\w .:|/-]*>?\Z")
_YOURS = _re(r"your(?:[-_ ][-_ a-z]*|password|token|secret|key)\Z", re.I)
_GENERIC = _re(
    r"(?:list|dict|set|tuple|optional|union|option|vec|array|map|promise|result)[\[<]", re.I
)
_STRUCTURE = _re(r"(?:[\[({][\w.,$:\[\]()]*[\])}]*\Z|\(+[A-Za-z_][\w$]*\.[A-Za-z_])")
_CALL = _re(
    r"[&*!]?[A-Za-z_$][\w$]*(?:(?:(?:\.|->|::)[A-Za-z_$][\w$]*)+\(|\((?:\)|[\"'A-Za-z_]|\Z))"
)
_INDEX = _re(r"[&*]?[A-Za-z_$][\w$.]*\[(?:[\"':]\w|\d+\]|\w+\]\Z|[^\]]*\]\Z)")
_MEMBER = _re(r"[&*!]?[A-Za-z_$][\w$]*(?:(?:\.|->|::|\?\.)[A-Za-z_$][\w$]*)+\Z")
_OWNER = _re(
    r"[&*!]?(?:self|this|config|cfg|settings|args|opts|options|props|req|request|env|user"
    r"|params|data|ctx)\W"
)
_EXAMPLE = _re(r"(?:A[KS]IA[A-Z0-9]{9}EXAMPLE|[A-Za-z0-9/+]{30}EXAMPLEKEY)\Z")
_MINIFIED = _re(r"(?:void 0|![01]|function|typeof|[A-Za-z_$]{1,2}(?:\Z|[})?;]|\|\||&&|=\w+\())")
_JOINED = _re(r"[+%] ?[A-Za-z_$][\w$.]*[(),+]")
_LOCATION = _re(r"(?:[/~.]|[A-Za-z]:[\\/])")
_TECHNICAL = _re(
    r"(?:\d+-?[a-z]{2,}|(?:base|sha-?|md|utf-?|oauth|aes-?|hs|rs|es|v)\d+(?:-?[a-z]+)?)\Z", re.I
)
_PORTS = _re(r"(?:[\d.]+:)?\d+:\d+(?:/\w+)?\Z")
_CURL_LOGIN = _re(r"(?:-[sSkfLviIgGnN#jlaqRO0-9]*[uU]|--user=?|--proxy-user=?)")
_NETRC = _re(r"\b(?:machine\s+\S+|default)\s+login\s+\S+\s+password\s+")
_PAIR = _re(r"(?:name|key)[\"'\\]*\s*[:=]\s*[\"'\\]*([\w.-]+)[\"'\\]*\s*,?\s*[\"'\\]*\Z", re.I)
_COOKIE_DETAIL = _re(r"(?:path|domain|expires|max-age|samesite|priority|version|comment)\Z", re.I)
_COOKIE_NAME = _re(r"sess|sid|auth|jwt|csrf|xsrf|login|remember", re.I)

_TYPES = frozenset(
    "string str text varchar char byte bytes number int integer float bool boolean any object"
    " unknown never void secretstr interface".split()
)
_NOTHING = frozenset(
    "null none nil undefined true false yes no optional required redacted placeholder replace_me"
    " replace-me replaceme todo tbd n/a hidden masked".split()
)
# Without quotes these are code or a sentence, such as "token: the one from step 2".
_SENTENCE = frozenset(
    "the a an your my must should is are was see for to in not this that and or if with it be of"
    " on can will new await async function func lambda flag option argument parameter auth"
    " authentication authorization credentials header".split()
)


def _has_letter(text: str) -> bool:
    """Say whether a letter, a digit or anything outside ASCII is in the text."""
    return any(c in _ALNUM or c > "\x7f" for c in text)


# Names


def _plain(name: str) -> str:
    if "[SECRET" in name:
        name = _MARKS.sub("", name)
    return re.sub(r"[-_. ]", "", name[-MAX_NAME:].lower())


def _secret_name(name: str) -> Kind | None:
    """Say what a value with this name is, or None when it is no secret."""
    name = name.strip()
    short = _plain(name)
    end, what = 0, _PASSWORD
    for word, kind in _KEYWORDS:
        at = short.rfind(word)
        if at >= 0 and at + len(word) >= end:
            end, what = at + len(word), kind
    if end == 0:
        # DBPASS is a setting. PASS alone is mostly a test result.
        upper = name == name.upper() and len(name) > 4 and name.endswith("PASS")
        if name.lower().endswith(("_pass", "-pass")) or upper and not name.endswith("BYPASS"):
            return _PASSWORD
        return None
    if _ABOUT.match(short[end:].lstrip("0123456789")) or _PAGE_TOKEN.search(short[:end]):
        return None
    return what


def _word_before(text: str, end: int) -> tuple[str, int]:
    size = 256
    while True:  # mostly once: only a long gap needs a wider look
        cut = max(0, end - size)
        part = text[cut:end].rstrip(" \t\"'`\\]?*")
        if part or cut == 0:
            break
        size *= 8
    end = cut + len(part)
    tail = text[max(0, end - MAX_NAME) : end]
    name = tail[len(tail.rstrip(_WORD + "$")) :]
    start = end - len(name)
    if name == "SECRET" and start > 0 and text[start - 1] == "[":
        return "", start  # an earlier replacement, not a name
    if name.lower() == "key" and start > 1 and text[start - 1] == " ":  # API key: x
        before = text[max(0, start - 1 - MAX_NAME) : start - 1]
        first = start - 1 - (len(before) - len(before.rstrip("".join(_ALNUM))))
        return text[first:end], first
    return name, start


def _type_name(word: str) -> bool:
    return word.strip("*&?[]").lower() in _TYPES


def _name_before(text: str, end: int) -> str:
    name, start = _word_before(text, end)
    if not name or not _type_name(name):
        return name
    # password: str = "x" and password string = "x" have a type in between.
    if start > 0 and text[start - 1] == "[":
        _, start = _word_before(text, start - 1)
    while start > 0 and text[start - 1] in " \t":
        start -= 1
    if start > 0 and text[start - 1] == ":":
        start -= 1
    return _word_before(text, start)[0]


# Values


class Value(NamedTuple):
    """Where the value after a name or an option is, without its quotes."""

    start: int
    end: int
    quoted: bool = False
    sign_in: bool = False  # a word such as Bearer came first


def _value_at(text: str, i: int) -> Value:
    if text.startswith("**", i):  # Markdown: **Password:** x
        i += 2
    if scheme := _SCHEME.match(text, i, i + 64):
        return _bare(text, scheme.end())._replace(sign_in=True)
    while i < len(text) and text[i] in " \t":
        i += 1
    opening = i
    if text[i : i + 1] and text[i] in "bBfFrRuU@$" and text[i + 1 : i + 2] in tuple(_QUOTES):
        opening += 1  # b"x" and $'x'
    slashes = opening
    while opening < len(text) and opening - slashes < 16 and text[opening] == "\\":
        opening += 1
    if opening == len(text) or text[opening] not in _QUOTES:
        return _bare(text, i)
    return _quoted(text, opening, opening - slashes)


def _quoted(text: str, opening: int, slashes: int) -> Value:
    """Read to the matching quote or the end of the line."""
    mark = text[opening]
    start = opening + 1
    if text.startswith(mark * 2, start):
        start += 2  # triple quotes
    # The quote is looked for first. Looking for the end of the line from every quote would
    # read a text without line ends again and again.
    seen = start
    while (at := text.find(mark, seen)) >= 0 and (line := text.find("\n", seen, at)) < 0:
        seen = at + 1
        run = 0
        while at - run > start and text[at - run - 1] == "\\":
            run += 1
        if run < slashes or run % (2 * slashes + 2) == slashes:
            end = at - min(run, slashes)
            # In a shell, 'a'b and 'a'"b" are one value.
            after = text[at + 1 : at + 2]
            if (
                slashes == 0
                and opening + 1 == start
                and after
                and (after in _ALNUM or after in _QUOTES)
            ):
                rest = _bare(text, at + 1)
                if rest.end > at + 1:
                    end = rest.end - (text[rest.end - 1] == mark)
            return Value(start, end, True)
    if at < 0:
        line = text.find("\n", seen)
    return Value(start, len(text) if line < 0 else line, True)


_ORDINARY = re.compile(r"[^\x00-\x20\x7f\"'`\\,;&<]*")


def _bare(text: str, start: int) -> Value:
    """Read a value without quotes. When its end is not clear it reads on."""
    size = len(text)
    while start < size and text[start] in " \t":
        start += 1
    i = start
    while True:
        i = _ORDINARY.match(text, i).end()  # type: ignore[union-attr] - it can be empty
        if i == size or text[i] <= " " or text[i] == "\x7f":
            break
        c = text[i]
        if c in _QUOTES:
            if i + 1 == size or text[i + 1] not in _ALNUM:
                break
            # A quote inside a word opens a part that can hold spaces.
            closing = text.find(c, i + 1)
            if closing >= 0 and text.find("\n", i + 1, closing) < 0:
                i = closing
        elif c == "\\":
            if text.startswith(" ", i + 1):
                i += 1
        elif c == "<":
            if text.startswith("</", i):
                break
        elif _ends_value(text, i + 1):
            break
        i += 1
    end = i
    # Closing characters without a partner belong to the text around the value.
    extra = {
        closing: text.count(closing, start, end) - text.count(opening, start, end)
        for opening, closing in ("()", "[]", "{}")
    }
    while end > start:
        c = text[end - 1]
        escape = c == "\\" and end < size and text[end] in _QUOTES
        if extra.get(c, 0) <= 0 and c not in ",;" and not escape:
            break
        extra[c] = extra.get(c, 0) - 1
        end -= 1
    return Value(start, end)


def _ends_value(text: str, i: int) -> bool:
    """Say whether the text after a , ; or & starts something new."""
    if i >= len(text) or text[i] <= " " or text[i] in _QUOTES or text[i] in ",;&":
        return True
    for n, c in enumerate(text[i : i + 40]):
        if c in "=:":
            return n > 0
        if c not in _WORD and c != " ":
            return False
    return False


def _harmless(value: str, quoted: bool) -> bool:
    """Say whether a value only stands for a secret."""
    value = value.strip()
    if "[SECRET" in value:
        rest = _MARKS.sub("", value)
        if rest != value:
            return not _has_letter(rest)
    if len(value) > MAX_HARMLESS:
        return False
    if len(value) <= 2 and not _has_letter(value):
        return True
    if not value.strip("*") or len(value) > 2 and not value.strip("xX*.-_#?"):
        return True
    if value.lower().strip("[]()<>:") in _NOTHING or _type_name(value):
        return True
    if any(p.match(value) for p in (_YOURS, _EXAMPLE, _REFERENCE, _SETTINGS, _TEMPLATE)):
        return True
    if quoted:
        return bool(_JOINED.match(value))
    return any(p.match(value) for p in (_STRUCTURE, _GENERIC, _CALL, _INDEX)) or (
        value.startswith("-") and not value.strip("-")
    )


def _plain_word(text: str) -> bool:
    text = text.rstrip(".")
    return len(text) <= 20 and not text.strip(_LETTERS) and text in (text.lower(), text.upper())


def _plain_words(text: str) -> bool:
    fields = text.split()
    return len(fields) > 1 and not any(word.strip(_LETTERS + ".") for word in fields)


def _is_secret(name: str, text: str, v: Value) -> bool:
    """Say whether the value of a name that _secret_name accepted is a secret."""
    content = text[v.start : v.end]
    if _harmless(content, v.quoted):
        return False
    before = text[v.start - 1] if v.start > 0 else ""
    # {token:e,password:t} and n.password=e
    if not v.quoted and before and (before == ":" or "." in name) and _MINIFIED.match(content):
        return False
    if not v.quoted and before == " " and content.lower() in _SENTENCE:
        return False
    setting = before > " " or name == name.upper() and "_" in name
    if not v.quoted and not setting and _plain_word(content):
        return False
    short = _plain(name)
    if (
        short.endswith("authorization")
        and not v.sign_in
        and (len(content.encode("utf-8", "replace")) < 16 or " " in content)
    ):
        return False
    if not content.strip("0123456789.,-") and (
        short.endswith("tokens") or short.endswith("token") and len(content) < 6
    ):
        return False  # a count
    if short.endswith("pwd") and _LOCATION.match(content):
        return False  # the working directory
    return v.quoted or not _variable(name, content)


def _variable(name: str, value: str) -> bool:
    """Say whether a value without quotes is a name in program code."""
    if _MEMBER.match(value):
        return bool(_OWNER.match(value)) or any(
            _secret_name(part) for part in re.split(r"[.\->:?&*!]+", value) if part
        )
    value = value.lstrip("&*!")
    name = name[name.rfind(".") + 1 :]
    if name == name.upper():
        return name == value  # DB_PASSWORD=password is a weak password, not code
    cut = len(value) - len(name)
    if cut < 0 or value[cut:].lower() != name.lower():
        return False
    # access_token and accessToken end with the name token, mytoken does not.
    return cut == 0 or (
        value[cut - 1] == "_"
        or value[cut] in _ALNUM
        and not value[cut].islower()
        and value[cut - 1] in _ALNUM
    )


# The checks. Each one reads the text a fixed number of times.


def _key_blocks(text: str) -> list[Span]:
    found, i = [], 0
    what = _GOOGLE_ACCOUNT if "service_account" in text else _PRIVATE_KEY
    while (start := text.find("-----BEGIN ", i)) >= 0:
        i = start + 11
        if "PRIVATE KEY" not in text[i : i + 64].partition("--")[0]:
            continue
        end = text.find("-----END ", start)
        if end < 0:
            i = len(text)
        else:
            end += 9
            dashes = text.find("-----", end, end + 64)
            i = dashes + 5 if dashes >= 0 else min(len(text), end + 64)
        found.append(Span(start, i, what))
    return found


def _starts_word(text: str, i: int) -> bool:
    return (
        i == 0
        or text[i - 1] not in _ALNUM
        or i >= 2
        and text[i - 2] == "\\"
        or i >= 3
        and text[i - 3] == "%"
    )


def _by_format(text: str) -> list[Span]:
    found = []
    for f in FORMATS:
        i = 0
        while (start := text.find(f.prefix, i)) >= 0:
            i = start + len(f.prefix)
            if not _starts_word(text, start):
                continue
            rest = f.inside.match(text, i).group()  # type: ignore[union-attr]
            i += len(rest)
            if len(rest) < f.least or rest.count(".") < f.dots:
                continue
            if f.prefix == "sk-" and not any(len(p) >= 16 for p in re.split("[-_]", rest)):
                continue  # such as a CSS class
            if _EXAMPLE.match(text[start:i]):
                continue
            # A dot at the end belongs to the sentence.
            found.append(Span(start, i - len(rest) + len(rest.rstrip(".")), f.kind))
    return found


_ADDRESS = re.compile(r"[^\x00-\x20\"'`<>\\]*")


def _addresses(text: str) -> list[Span]:
    """Find the password in scheme://user:PASSWORD@host."""
    found, i = [], 0
    while (at := text.find("://", i)) >= 0:
        i = start = at + 3
        if at == 0 or text[at - 1] not in _ALNUM:
            continue
        # The next address ends this one. Without that limit, a://a://a:// is read again and
        # again to its end.
        again = text.find("://", start)
        limit = len(text) if again < 0 else again
        i = end = _ADDRESS.match(text, start, limit).end()  # type: ignore[union-attr]
        address = text[start:end]
        host = re.split("[/?#]", address, maxsplit=1)[0]
        colon = host.find(":")
        if colon < 0:
            continue
        sign = host.rfind("@")
        if sign < 0 and host[colon + 1 :].strip("0123456789"):
            # Not a port, so a password with a slash that should have been escaped.
            sign = address.rfind("@")
        if sign > colon and not _harmless(address[colon + 1 : sign], True):
            found.append(Span(start + colon + 1, start + sign, _ADDRESS_LOGIN))
    return found


_SEPARATOR = re.compile("[=:]")
_CHAT_NUMBER = _re(r"(?<!\d)\d{6,12}\Z")
_CHAT_KEY = _re(r"[\w-]{34,}")


def _named(text: str) -> list[Span]:
    """Find the value in NAME=value, NAME: value and NAME => value."""
    found: list[Span] = []
    cookies_read = i = 0
    long = _Refused()
    while match := _SEPARATOR.search(text, i):
        sep = match.start()
        i = sep + 1
        if text[sep] == ":" and (key := _CHAT_KEY.match(text, i)):
            if number := _CHAT_NUMBER.search(text[max(0, sep - 13) : sep]):
                i = key.end()
                found.append(Span(sep - len(number.group()), i, _TELEGRAM))
                continue
        name = _name_before(text, sep)
        lower = name.lower()
        if lower in ("cookie", "set-cookie"):
            if sep >= cookies_read:
                more, cookies_read = _cookies(text, sep + 1)
                found += more
            continue
        if lower == "sig":
            start = sep - len(name)
            if start == 0 or text[start - 1] in "?&;":
                v = _bare(text, i)
                if v.end - v.start >= 20:
                    found.append(Span(v.start, v.end, _SIGNATURE))
                    i = v.end
            continue
        if lower == "value":
            _, start = _word_before(text, sep)
            half = _PAIR.search(text[max(0, start - 200) : start])
            name = half.group(1) if half else ""
        what = _secret_name(name)
        if what is None:
            continue
        after = sep + 1
        while after < len(text) and after < sep + 3 and text[after] in "=>":
            after += 1
        if (
            text[sep] == ":"
            and text.startswith("-", after)
            and sep > len(name)
            and text.endswith("${", 0, sep - len(name))
        ):
            after += 1  # the default in ${NAME:-default}
        v = _value_at(text, after)
        # if token == x
        compared = after > sep + 1 and text[after - 1] == "=" and not v.quoted and v.start > after
        # token: Token = x
        typed = text[sep] == ":" and not v.quoted and text.startswith(" = ", v.end)
        if (compared or typed or not _is_secret(name, text, v)) and not long.often(v):
            continue
        found.append(Span(v.start, v.end, what))
        i = max(i, v.end)
    return found


class _Refused:
    """Count how often a long value was read and then not taken.

    A name inside such a value reads the rest of it once more, so token=x_token=x_token and
    so on would take the square of its length. After a few times, the whole value is hidden.
    That is the safe side, and no ordinary text looks like this.
    """

    def __init__(self) -> None:
        self.until = self.times = 0

    def often(self, v: Value) -> bool:
        if v.end - v.start <= MAX_HARMLESS:
            return False
        if v.start >= self.until:
            self.times = 0
        self.until = max(self.until, v.end)
        self.times += 1
        return self.times > MAX_REFUSED


def _cookies(text: str, start: int) -> tuple[list[Span], int]:
    """Find the values in the rest of a Cookie header, and return where it ends."""
    while start < len(text) and text[start] in " \t\"'`\\":
        start += 1
    stop = re.compile("[\"'`\\\\\r\n]").search(text, start)
    end = stop.start() if stop else len(text)
    found, at = [], start
    for part in text[start:end].split(";"):
        name, equals, content = part.partition("=")
        begin = at + len(name) + 1
        at += len(part) + 1
        name = name.strip()
        if not equals or _COOKIE_DETAIL.match(name) or _harmless(content, True):
            continue
        if _secret_name(name) or len(content) >= 16 or _COOKIE_NAME.search(name):
            found.append(Span(begin, begin + len(content), _COOKIE))
    return found, end


_PROGRAMS = {
    "curl": "curl",
    "mysql": "mysql",
    "mariadb": "mysql",
    "sshpass": "sshpass",
    "redis-cli": "redis",
    "docker": "docker",
    "podman": "docker",
    "login": "login",
}
_PROGRAM = re.compile("|".join(_PROGRAMS) + r"|(?<!\\)\n|&&|\|\||\| |; ")


def _secret_option(word: str, seen: set[str]) -> tuple[Kind, int, bool] | None:
    """Read one word of a command: the kind, where the value starts, and if it is a login."""
    if len(word) < 2 or word[0] != "-":
        return None
    if "curl" in seen and (login := _CURL_LOGIN.match(word)):
        return _LOGIN_OPTION, login.end() % len(word), True
    sign_in = seen >= {"docker", "login"}
    if ("mysql" in seen or "sshpass" in seen or sign_in) and word.startswith("-p") and word != "-p":
        return _PASSWORD_OPTION, 3 if sign_in and word[2] == "=" and len(word) > 3 else 2, False
    if (
        ("sshpass" in seen or sign_in)
        and word == "-p"
        or ("redis" in seen and word in ("-a", "--pass"))
    ):
        return _PASSWORD_OPTION, 0, False
    if "=" in word:
        return None  # _named finds it
    what = _secret_name(word)
    return (what, 0, False) if what else None


def _secret_in(value: str, quoted: bool, glued: int, login: bool) -> int:
    """Return where the secret starts in the value of an option, or -1."""
    start = 0
    if login:
        start = value.find(":") + 1
        if start == 0:
            return -1
    secret = value[start:]
    if _PORTS.match(value):
        return -1  # docker run -p 80:80
    if not quoted and start == 0 and glued == 0:
        if secret.startswith("-") or secret.lower() in _SENTENCE:
            return -1  # the next option
    if secret == secret.upper() and not quoted and _secret_name(secret):
        return -1  # the usage text --password PASSWORD
    return -1 if _harmless(secret, quoted) else start


_OPTION = re.compile(r"(?:(?<=[ \t\n\r\"'`(\[{,;=])|\A)-[^\x00-\x20,\"'`]*")
_NEXT_WORD = re.compile(r"[\\\"'`]*(?:[ \t](?:\\\n)?)*")


def _options(text: str) -> list[Span]:
    """Find the value in --password value, curl -u and mysql -p."""
    found: list[Span] = []
    i = read = 0
    long = _Refused()
    seen: set[str] = set()
    while match := _OPTION.search(text, i):
        start, end = match.span()
        i = end
        for program in _PROGRAM.finditer(text, read, start):
            if name := _PROGRAMS.get(program.group()):
                seen.add(name)
            else:
                seen = set()  # a new command
        read = start
        if text[end : end + 1] in tuple(_QUOTES) and text[end + 1 : end + 2] > " " != ",":
            if text[end + 1] != ",":
                end += 1  # the value of -p"x" starts here
        option = _secret_option(text[start:end], seen)
        if option is None:
            continue
        what, glued, login = option
        at = start + glued
        if glued == 0:
            gap = _NEXT_WORD.match(text, end)
            words = gap.group() if gap else ""  # quotes first, then spaces
            quotes = len(words) - len(words.lstrip("\\\"'`"))
            at = end + len(words)
            if quotes and text.startswith(",", at):
                at += 1  # ["--token", "x"]
            elif len(words) == quotes:
                continue
        v = _value_at(text, at)
        begin = _secret_in(text[v.start : v.end], v.quoted, glued, login)
        if begin >= 0 or long.often(v):
            found.append(Span(v.start + max(begin, 0), v.end, what))
            i = max(i, v.end)
    return found


_CLOSING = _re(r"</([\w.:-]*)")


def _elements(text: str) -> list[Span]:
    """Find the value in <password>value</password>."""
    found, last = [], 0
    for match in _CLOSING.finditer(text):
        end = match.start()
        opening = text.rfind(">", last, end)
        begin = opening + 1
        last = match.end()
        if opening < 0 or not text.startswith(">", last):
            continue
        what = _secret_name(match.group(1))
        content = text[begin:end]
        if what and not _harmless(content, True) and not _plain_words(content):
            found.append(Span(begin, end, what))
    return found


def _spoken(text: str) -> list[Span]:
    """Find "the password is x". x needs letters together with a digit or a sign."""
    found, i = [], 0
    while (at := text.find(" is ", i)) >= 0:
        i = at + 3  # the space can start the next one
        if _secret_name(_word_before(text, at)[0]) is None:
            continue
        v = _value_at(text, at + 4)
        content = text[v.start : v.end].rstrip(".,:!?")
        if (
            any(c in _LETTERS for c in content)
            and any(c in "0123456789!@#$%^&*+=~" for c in content)
            and not _harmless(content, v.quoted)
            and not _TECHNICAL.match(content)
            and not _MEMBER.match(content)
        ):
            found.append(Span(v.start, v.end, _SPOKEN))
            i = max(i, v.end)
    return found


def _netrc(text: str) -> list[Span]:
    """Find the value in machine example.com login bob password x."""
    if "login" not in text or "password" not in text:
        return []
    values = [_bare(text, line.end()) for line in _NETRC.finditer(text)]
    return [
        Span(v.start, v.end, _PASSWORD)
        for v in values
        if not _harmless(text[v.start : v.end], False)
    ]


_CHECKS: tuple[Callable[[str], list[Span]], ...] = (
    _key_blocks, _by_format, _addresses, _named, _options, _elements, _spoken, _netrc,
)  # fmt: skip


def _merge(found: list[Span]) -> list[Span]:
    """Sort the spans and join those that overlap. The more severe kind stays."""
    out: list[Span] = []
    for s in sorted(found, key=lambda one: one.start):
        if not out or s.start >= out[-1].end:
            out.append(s)
            continue
        old = out[-1]
        rank = (_RANKS[s.kind.severity], s.kind.confidence)
        kind = s.kind if rank > (_RANKS[old.kind.severity], old.kind.confidence) else old.kind
        out[-1] = Span(old.start, max(old.end, s.end), kind)
    return out


def search(text: str) -> list[Span]:
    """Return the secrets in a text, in order and without overlaps."""
    if len(text) < 5:  # shorter than any secret with its name
        return []
    return _merge([span for check in _CHECKS for span in check(text)])


def by_name(name: str, text: str) -> list[Span]:
    """Look at a text together with its name: {"password": "x"} is harmless without it."""
    name = name[-4 * MAX_NAME :]
    if name.lower() in ("cookie", "set-cookie"):
        return _cookies(text, 0)[0]
    what = _secret_name(name)
    if what is None:
        return []
    scheme = _SCHEME.match(text, 0, 64)
    start = scheme.end() if scheme else 0
    v = Value(start, len(text), True, start > 0)
    return [Span(start, len(text), what)] if _is_secret(name, text, v) else []


class Secrets:
    """Keys, tokens and passwords, in text and in code."""

    name = "secrets"
    version = "0.1.0"
    kinds = frozenset({"text", "bash", "powershell", "python", "sql", "path"})

    def look(self, part: Part) -> Report:
        """Look at the text, and at the name that it has in the action."""
        name = part.field.rpartition("/")[2].replace("~1", "/").replace("~0", "~")
        spans = _merge(search(part.text) + by_name(name, part.text))
        found = [
            Found(
                "secret", s.kind.severity, s.kind.confidence, s.kind.note, s.start, s.end - s.start
            )  # type: ignore[arg-type]
            for s in spans[:MAX_FOUND]
        ]
        return Report(found, complete=len(spans) <= MAX_FOUND)


DETECTORS = [Secrets()]
