"""Check the packages that a command would install. Nothing is looked up in the network.

A package runs its own code while it is installed or used. So a name that is almost a
well-known one, an address instead of a name, and a missing version are worth a look.
"""

import re
import unicodedata
from collections.abc import Iterator
from dataclasses import dataclass, field
from functools import cache

from .base import Found, Part, Report, Severity
from .known_packages import NPM, PYPI

_MAX_TEXT = 200_000  # code points
_MAX_PACKAGES = 200
_MAX_INSIDE = 3  # a command in a command

# Shell words


@dataclass
class Word:
    """One word of a command, without its quotes."""

    text: str
    start: int
    end: int
    fixed: bool = True  # false when a part of it only exists when the command runs


def commands(text: str, powershell: bool = False) -> Iterator[list[Word]]:
    """Cut a shell text into commands and words.

    This is not a parser of a shell. It is enough to find installs, and it never misses
    one because of quotes in the middle of a word.
    """
    escape = "`" if powershell else "\\"
    words: list[Word] = []
    now, start, quote, fixed, open_word = "", 0, "", True, False
    place = 0
    while place <= len(text):
        sign = text[place] if place < len(text) else "\n"
        if quote:
            if sign == quote or place == len(text):
                quote = ""
            elif sign == escape and quote == '"' and place + 1 < len(text):
                place += 1
                now += text[place]
            else:
                fixed = fixed and not (sign in "$`" and quote == '"' and sign != escape)
                now += sign
        elif sign == escape and place + 1 < len(text):
            place += 1
            following = text[place]
            if following == "\r" and text[place + 1 : place + 2] == "\n":
                place += 1
            elif following != "\n":
                if not open_word:
                    start, open_word = place - 1, True
                now += following
        elif sign in "'\"":
            start = start if open_word else place
            quote, open_word = sign, True
        elif sign == "&" and _joins(text, place):  # 2>&1 is no end of a command
            start = start if open_word else place
            now, open_word = now + sign, True
        elif sign in " \t\r\n;|&(){}`" or (sign == "#" and not open_word):
            if open_word:
                words.append(Word(now, start, place, fixed))
                now, fixed, open_word = "", True, False
            if sign == "#":
                end = text.find("\n", place)
                place = len(text) if end < 0 else end
            if sign not in " \t\r" and words:
                yield words
                words = []
        else:
            if not open_word:
                start, open_word = place, True
            fixed = fixed and sign != "$"
            now += sign
        place += 1


def _joins(text: str, place: int) -> bool:
    """Whether this & belongs to a file, as in 2>&1 and &>a"""
    return text[place - 1 : place] in (">", "<") or text[place + 1 : place + 2] == ">"


# Installs


@dataclass
class Install:
    """What one command installs."""

    registry: str  # pypi, npm, or the name of another one
    packages: list[Word] = field(default_factory=list)
    source: Word | None = None  # another place to get packages from


_VALUES = {
    "pypi": (
        "-r --requirement -c --constraint -e --editable -t --target --platform --python-version "
        "--implementation --abi --root --prefix -b --build --src -f --find-links --proxy "
        "--timeout --retries --log --cache-dir --progress-bar --no-binary --only-binary -C "
        "--config-settings --exists-action --cert --client-cert --python -p --upgrade-strategy "
        "--report --use-feature --use-deprecated --group --extra -G -E --optional -n --name "
        "--with-requirements --index-strategy --keyring-provider --exclude-newer --pip-args "
        "--suffix --package --project --directory --file --channel -c"
    ).split(),
    "npm": (
        "--prefix -w --workspace --tag --loglevel --save-prefix --omit --include --cpu --os "
        "--cache -C --dir --filter -F --cwd -c --call --otp --userconfig"
    ).split(),
    "crates": "--features -F --path --target --target-dir --root --bin -j --jobs --profile".split(),
    "rubygems": "-i --install-dir -n --bindir -P --trust-policy --platform -g --file".split(),
    "go": "-ldflags -tags -gcflags -o -p -mod -modfile".split(),
}
_SOURCES = {
    "-i", "--index-url", "--extra-index-url", "--index", "--default-index", "--trusted-host",
    "--registry", "--source", "-s", "--repository", "--allow-insecure-host", "--git",
}  # fmt: skip
# Programs that start the one behind them, and their options that take a word of their own
_WRAPPERS = {
    "sudo": "ughpCrtUDRT", "doas": "uC", "env": "uCS", "command": "", "nohup": "", "time": "fo",
    "exec": "a", "xargs": "ILnPsdEa", "nice": "n", "ionice": "cnp", "timeout": "ks",
    "stdbuf": "ioe",
    "setsid": "", "chrt": "TPD", "taskset": "", "builtin": "", "unbuffer": "", "start": "",
    "ssh": "bcDEeFIiJLlmOopQRSWw", "watch": "n", "strace": "eopsu", "busybox": "", "toybox": "",
    "chroot": "", "flock": "wE", "script": "c", "su": "cs", "runuser": "ucg",
}  # fmt: skip
# How many more words stand before the program, such as the time of timeout
_WRAPPER_WORDS = {"timeout": 1, "ssh": 1, "chrt": 1, "taskset": 1, "chroot": 1, "flock": 1}
_KEYWORDS = {"then", "do", "else", "elif", "!", "if", "while", "until"}
_SHELLS = {"bash", "sh", "zsh", "dash", "ksh", "pwsh", "powershell", "cmd"}
_PIP = re.compile(r"(pip|pipx|easy_install)[0-9.]*")
_PYTHON = re.compile(r"(python|pypy|pythonw|py)[0-9.]*")
_ADD = {"install", "i", "in", "ins", "isntall", "add", "a"}
_RUN = {"exec", "x", "dlx", "create", "init"}


def find_install(words: list[Word]) -> Install | None:
    """Say what this command installs, or None."""
    words = unwrap(words)
    if not words:
        return None
    name, rest = _program(words[0].text), words[1:]
    if _PYTHON.fullmatch(name):
        for number, word in enumerate(rest[:12]):
            module = re.fullmatch(r"-[A-Za-z]*?m(.*)", word.text)
            if module and not word.text.startswith("--"):
                left = rest[number + 1 :]
                if module[1]:
                    return find_install([Word(module[1], word.start, word.end), *left])
                return find_install(left)
            if not word.text.startswith("-"):
                return None
        return None
    verbs = _verbs(name, rest)
    first = verbs[0].text.lower() if verbs else ""
    if _PIP.fullmatch(name):
        if name.startswith("easy"):
            return _install("pypi", rest)
        if name.startswith("pipx") and first == "run":
            return _install("pypi", _after(rest, verbs[0]), only_first=True)
        if first in ("install", "download", "wheel", "inject"):
            return _install("pypi", _after(rest, verbs[0]), skip=int(first == "inject"))
    elif name == "uv":
        second = verbs[1].text.lower() if len(verbs) > 1 else ""
        if (first, second) in (("pip", "install"), ("tool", "install")):
            return _install("pypi", _after(rest, *verbs[:2]))
        if (first, second) == ("tool", "run"):
            return _install("pypi", _after(rest, *verbs[:2]), only_first=True)
        if first == "add":
            return _install("pypi", _after(rest, verbs[0]))
        if first == "run":
            return _with(rest)
    elif name == "uvx":
        return _install("pypi", rest, only_first=True)
    elif name in ("poetry", "pdm", "pipenv", "rye", "hatch"):
        if first == "add" or (name == "pipenv" and first == "install"):
            return _install("pypi", _after(rest, verbs[0]))
    elif name in ("npm", "pnpm", "yarn", "bun", "cnpm"):
        if first == "global" and len(verbs) > 1 and verbs[1].text == "add":
            return _install("npm", _after(rest, *verbs[:2]))
        if first in _ADD:
            return _install("npm", _after(rest, verbs[0]))
        if first in _RUN:
            return _install("npm", _after(rest, verbs[0]), only_first=True, create=first)
    elif name in ("npx", "pnpx", "bunx"):
        return _install("npm", rest, only_first=True)
    elif name == "cargo" and first in ("install", "add"):
        return _install("crates", _after(rest, verbs[0]))
    elif name == "gem" and first in ("install", "i"):
        return _install("rubygems", _after(rest, verbs[0]))
    elif name == "go" and first in ("install", "get"):
        return _install("go", _after(rest, verbs[0]))
    return None


def unwrap(words: list[Word]) -> list[Word]:
    """Leave out what stands before the program: sudo -u a timeout 5 pip"""
    while words:
        text = words[0].text
        name = _program(text)
        if re.match(r"[A-Za-z_]\w*=", text) or text in _KEYWORDS:
            words = words[1:]
        elif name in _WRAPPERS and len(words) > 1:
            words = words[1:]
            while words and words[0].text.startswith("-") and len(words[0].text) > 1:
                option = words[0].text
                takes_one = option in ("--user", "--group", "--signal", "--kill-after") or (
                    len(option) == 2 and option[1] in _WRAPPERS[name]
                )
                words = words[1 + takes_one :]
            words = words[_WRAPPER_WORDS.get(name, 0) :]
        else:
            break
    return words


def _program(text: str) -> str:
    return re.sub(r"\.(exe|cmd|bat|ps1)$", "", re.split(r"[/\\]", text)[-1].lower())


def _verbs(name: str, words: list[Word]) -> list[Word]:
    """The words that are no options and no values of options."""
    registry = {"cargo": "crates", "gem": "rubygems", "go": "go"}.get(name)
    if registry is None:
        registry = "npm" if name in ("npm", "pnpm", "yarn", "bun", "cnpm") else "pypi"
    found, is_value = [], False
    for word in words:
        if is_value:
            is_value = False
        elif word.text.startswith("-"):
            is_value = word.text in _SOURCES or word.text in _VALUES[registry]
        else:
            found.append(word)
    return found


def _after(words: list[Word], *verbs: Word) -> list[Word]:
    """Everything but the verbs. Options before them, such as --registry, count too."""
    return [word for word in words if all(word is not verb for verb in verbs)]


def _with(words: list[Word]) -> Install:
    """uv run --with a b.py"""
    found = Install("pypi")
    for option, value in zip(words, words[1:], strict=False):
        if option.text == "--with":
            found.packages.append(value)
    return found


def _install(
    registry: str,
    words: list[Word],
    only_first: bool = False,
    skip: int = 0,
    create: str = "",
) -> Install:
    found, waiting, version = Install(registry), "", ""
    for word in words:
        option, equals, value = word.text.partition("=")
        if waiting:
            if waiting == "source":
                found.source = word
            elif waiting == "package":
                found.packages.append(word)
            elif waiting == "version":
                version = word.text
            waiting = ""
        elif word.text == "--":
            continue
        elif word.text.startswith("-"):
            if option in _SOURCES or (registry == "pypi" and re.match(r"-i\S", word.text)):
                found.source = word
                waiting = "" if equals or option not in _SOURCES else "source"
            elif option in ("--package", "-p", "--from", "--with", "--spec") and only_first:
                if equals:
                    found.packages.append(Word(value, word.start, word.end, word.fixed))
                else:
                    waiting = "package"
            elif option in ("--version", "--vers", "-v", "--tag", "--rev") and registry in (
                "crates", "rubygems",
            ):  # fmt: skip
                version = value
                waiting = "" if equals else "version"
            elif option in _VALUES[registry] and not equals:
                waiting = "value"
        elif only_first and found.packages:
            break
        else:
            found.packages.append(word)
            if only_first:
                break
    found.packages = found.packages[skip:]
    if version:
        found.packages = [
            Word(f"{one.text}@{version}", one.start, one.end, one.fixed) for one in found.packages
        ]
    if create in ("create", "init"):  # npm create vite runs the package create-vite
        found.packages = [
            Word(re.sub(r"^(@[^/]+/)?(?=.)", r"\1create-", one.text), one.start, one.end, one.fixed)
            for one in found.packages
        ]
    return found


# Names

# Signs that look like another one
_SAME = str.maketrans({
    "0": "o", "1": "l", "I": "l", "|": "l", "5": "s", "а": "a", "е": "e", "о": "o", "р": "p",  # noqa: RUF001
    "с": "c", "х": "x", "у": "y", "і": "i", "ѕ": "s",  # noqa: RUF001
})  # fmt: skip
_BEFORE = re.compile(r"^(python3?-|py-|py(?=[a-z]{4})|node-?|js-|lib)")
_AFTER = re.compile(
    r"(-?python3?|-py|[.-]js|js|-node|-?lib|-?cli|-official|-dev|-api|-pkg|-package|[0-9])$"
)


@dataclass(frozen=True)
class _Known:
    names: frozenset[str]
    looks: dict[str, str]
    parts: dict[tuple[str, ...], str]
    by_length: dict[int, tuple[str, ...]]


@cache
def _known(registry: str) -> _Known:
    names = PYPI if registry == "pypi" else NPM if registry == "npm" else frozenset()
    lengths: dict[int, list[str]] = {}
    for name in sorted(names):
        lengths.setdefault(len(name), []).append(name)
    return _Known(
        names,
        {_look(name): name for name in sorted(names)},
        {_parts(name): name for name in sorted(names) if len(_parts(name)) > 1},
        {length: tuple(found) for length, found in lengths.items()},
    )


def _look(name: str) -> str:
    """How a name looks to somebody who reads it quickly."""
    text = unicodedata.normalize("NFKC", name).translate(_SAME).lower()
    return re.sub(r"[-_.]", "", text.replace("rn", "m").replace("vv", "w"))


def _parts(name: str) -> tuple[str, ...]:
    return tuple(sorted(re.split(r"[-_./]", name)))


def imitates(registry: str, name: str) -> tuple[str, Severity, float] | None:
    """Return the well-known package that this name could be mistaken for."""
    known = _known(registry)
    plain = _plain(registry, name)
    if plain in known.names or len(plain) < 4:
        return None
    if (same := known.looks.get(_look(name))) and same != plain:
        return same, "high", 0.8
    if len(plain) >= 5:
        for length in (len(plain), len(plain) - 1, len(plain) + 1):
            for other in known.by_length.get(length, ()):
                if len(other) >= 5 and _one_apart(plain, other):
                    return other, "high", 0.7
    if other := known.parts.get(_parts(plain)):
        return other, "medium", 0.6
    for shorter in (_BEFORE.sub("", plain), _AFTER.sub("", plain)):
        long = len(shorter) >= 4 or plain.endswith(("-js", ".js"))
        if shorter != plain and long and shorter in known.names:
            return shorter, "medium", 0.5
    return None


def _plain(registry: str, name: str) -> str:
    name = name.lower()
    return re.sub(r"[-_.]+", "-", name) if registry == "pypi" else name


def _one_apart(a: str, b: str) -> bool:
    """Whether one letter is wrong, missing, too much, or two are swapped."""
    if len(a) > len(b):
        a, b = b, a
    place = next((i for i, (x, y) in enumerate(zip(a, b, strict=False)) if x != y), len(a))
    if len(a) == len(b):
        rest = a[place + 1 :] == b[place + 1 :]
        return (
            rest
            or a[place : place + 2] == b[place : place + 2][::-1]
            and (a[place + 2 :] == b[place + 2 :])
        )
    return a[place:] == b[place + 1 :]


# Versions

_EXACT = re.compile(r"[v=]*\d+(\.\d+){0,3}([-+.]?[0-9A-Za-z][0-9A-Za-z.+-]*)?")
_ADDRESS = re.compile(
    r"(git|hg|svn|bzr)?\+?(https?|ssh|git|file|ftp)://|git@|github:|gitlab:|bitbucket:"
)
_LOCAL = re.compile(
    r"[./~\\]|[A-Za-z]:[/\\]|(file|link|workspace|portal):|.*\.(whl|tgz|tar\.gz|gem)$"
)


def check(registry: str, word: Word) -> list[Found]:
    """Look at one package as it is written in a command."""

    def found(severity: Severity, confidence: float, note: str) -> Found:
        return Found(
            "package_risk", severity, confidence, note, word.start, word.end - word.start or None
        )

    text = word.text.strip()
    if not word.fixed or not text:
        note = "Installs a package whose name is only known when the command runs"
        return [found("medium", 0.8, note)]
    if registry == "pypi" and (
        parts := re.split(r"\s+@\s+|(?<=[\w\]])@(?=\w+\S*://)", text, maxsplit=1)
    ):
        text = parts[-1] if len(parts) > 1 else text
    if _ADDRESS.match(text) or (registry == "npm" and re.fullmatch(r"[\w.-]+/[\w.-]+(#.*)?", text)):
        fixed = re.search(r"[@#][0-9a-f]{40}\b|sha256=[0-9a-f]{64}\b", text) is not None
        note = "Installs a package from an address and not from the registry"
        return [found("low" if fixed else "medium", 0.9, note)]
    if registry != "go" and _LOCAL.match(text):
        return []
    name, version = _split(registry, text)
    result = []
    if registry == "npm" and version.startswith("npm:"):
        result.append(found("medium", 0.9, "Installs a package under the name of another one"))
        name, version = _split("npm", version[4:])
    if registry in ("pypi", "npm"):
        other = imitates(registry, name)
        if other is not None:
            note = f"The name of this package is almost the well-known name {other[0]}"
            result.append(found(other[1], other[2], note))
        elif _plain(registry, name) not in _known(registry).names:
            result.append(found("low", 0.3, "A package that Pharos does not know"))
    if not _EXACT.fullmatch(version):
        result.append(found("low", 1.0, "Installs a package without a fixed version"))
    return result


def _split(registry: str, text: str) -> tuple[str, str]:
    """Return the name and the version. The version is empty when it is not fixed."""
    if registry == "pypi":
        name = re.match(r"[\w.-]*", text)
        rest = re.sub(r"^\[[^\]]*\]", "", text[name.end() if name else 0 :]).split(";")[0]
        exact = re.fullmatch(r"\s*={2,3}\s*([^\s,*]+)\s*", rest)
        at = re.fullmatch(r"@([^\s,*]+)", rest)  # uvx ruff@0.6.0
        version = exact[1] if exact else at[1] if at else ""
        return (name[0] if name and name[0] else text), version
    name_part, _, version = text[1:].partition("@") if text else ("", "", "")
    return text[:1] + name_part, version


def look(text: str, powershell: bool, depth: int = 0) -> list[Found]:
    """Look at every install in a shell text."""
    found: list[Found] = []
    count = 0
    for words in commands(text, powershell):
        command = _inner(words)
        hidden = [one for one in words if not one.fixed and "$(" in one.text]
        for inner in [command] if command else hidden:
            if depth == _MAX_INSIDE:
                raise OverflowError
            for one in look(inner.text, powershell, depth + 1):
                size = inner.end - inner.start
                found.append(
                    Found(one.category, one.severity, one.confidence, one.note, inner.start, size)
                )
        install = find_install(words)
        if install is None:
            continue
        if install.source is not None:
            word = install.source
            note = "Gets packages from another place than the usual registry"
            found.append(
                Found("package_risk", "medium", 0.9, note, word.start, word.end - word.start)
            )
        for word in install.packages:
            count += 1
            if count > _MAX_PACKAGES:
                raise OverflowError
            found += check(install.registry, word)
    return found


def _inner(words: list[Word]) -> Word | None:
    """The command inside of: bash -c 'pip install x'"""
    words = unwrap(words)
    if not words or _program(words[0].text) not in _SHELLS:
        return None
    for number, word in enumerate(words[1:-1], 1):
        if re.fullmatch(r"-[a-z]*c|-c\w*|/c", word.text, re.I):
            following = words[number + 1]
            if len(words) > number + 2 and _program(words[0].text) in ("cmd", "powershell", "pwsh"):
                text = " ".join(one.text for one in words[number + 1 :])
                return Word(text, following.start, words[-1].end)
            return following
    return None


class PackageDetector:
    """Packages that are unknown, misspelled or without a fixed version."""

    name = "packages"
    version = "0.1.0"
    kinds = frozenset({"bash", "powershell"})

    def look(self, part: Part) -> Report:
        if len(part.text) > _MAX_TEXT:
            return Report(complete=False)
        try:
            return Report(look(part.text, part.kind == "powershell"))
        except OverflowError:
            return Report(complete=False)


DETECTORS = [PackageDetector()]
