"""Work out texts and numbers that a program builds from constants.

Only these few functions are ever called, and only with plain values: never a function
that the inspected code names itself. Each one has a limit on what it may produce, so
that "a" * 10**9 costs nothing.
"""

import base64
import binascii
import bz2
import codecs
import html
import lzma
import re
import urllib.parse
import zlib
from collections.abc import Callable
from typing import Any

HOLE = "\0"  # stands in a text for a part that nobody knows
MAX_SIZE = 200_000  # of one text, in signs or bytes
_MAX_NUMBER = 1 << 256
_MAX_ITEMS = 10_000
_MAX_WIDTH = 1_000


class TooMuch(Exception):
    """The value is unknown, because it would be too large or cannot be worked out."""


def small(value: Any) -> Any:
    """Return the value if it is a plain one and not too large."""
    if value is None or isinstance(value, bool | float):
        return value
    if isinstance(value, int) and abs(value) < _MAX_NUMBER:
        return value
    if isinstance(value, str | bytes | bytearray) and len(value) <= MAX_SIZE:
        return bytes(value) if isinstance(value, bytearray) else value
    if isinstance(value, list | tuple | dict) and len(value) <= _MAX_ITEMS:
        return value
    raise TooMuch


# Decoding. Base64 and the like can be nested, so the caller counts the levels.


def _to_bytes(value: Any) -> bytes:
    if isinstance(value, str) and HOLE not in value:
        return value.encode("utf-8", "surrogatepass")
    if isinstance(value, bytes):
        return value
    raise TooMuch


def b64(value: Any) -> bytes:
    """Decode base64 also when the filling is missing, as many programs do."""
    data = re.sub(rb"[^A-Za-z0-9+/]", b"", _to_bytes(value).translate(_URL_SAFE))
    return base64.b64decode(data + b"=" * (-len(data) % 4))


_URL_SAFE = bytes.maketrans(b"-_", b"+/")


def unhex(value: Any) -> bytes:
    """Decode pairs of hexadecimal digits."""
    return bytes.fromhex(_to_bytes(value).decode("ascii"))


def unpack(value: Any) -> bytes:
    """Undo zlib, gzip, bz2 or lzma, up to the largest size."""
    data = _to_bytes(value)
    tools: list[Any] = [zlib.decompressobj(47), zlib.decompressobj(-15)]
    if data.startswith(b"BZh"):
        tools = [bz2.BZ2Decompressor()]
    elif data.startswith((b"\xfd7zXZ", b"\x5d\0\0")):
        tools = [lzma.LZMADecompressor(memlimit=64 << 20)]
    for tool in tools:
        try:
            found = tool.decompress(data, MAX_SIZE + 1)
        except (zlib.error, OSError, lzma.LZMAError, EOFError, ValueError):
            continue
        if found:
            return small(found)
    raise TooMuch


_CODECS: dict[str, Callable[[Any], Any]] = {
    "base64": b64,
    "hex": unhex,
    "zlib": unpack,
    "zip": unpack,
    "bz2": unpack,
    "rot13": lambda value: codecs.encode(_plain(value), "rot13"),
}
_TEXT_CODECS = (
    "utf8 ascii latin1 iso88591 cp1252 utf16 utf16le utf16be utf32 utf7 unicodeescape "
    "rawunicodeescape"
).split()


def _plain(value: Any) -> str:
    return value.decode("latin-1") if isinstance(value, bytes) else str(value)


def decode(value: Any, name: Any = "utf-8", *_: Any) -> Any:
    """bytes.decode and codecs.decode"""
    known = re.sub(r"[-_ ]|codec", "", str(name).lower())
    if known in _CODECS:
        return _CODECS[known](value)
    if known not in _TEXT_CODECS or not isinstance(value, str | bytes):
        raise TooMuch
    data = value if isinstance(value, bytes) else value.encode("latin-1")
    return data.decode(str(name), "replace").replace(HOLE, "")


def encode(value: Any, name: Any = "utf-8", *_: Any) -> Any:
    """str.encode and codecs.encode"""
    known = re.sub(r"[-_ ]|codec", "", str(name).lower())
    if known == "rot13":
        return codecs.encode(_plain(value), "rot13")
    if known not in _TEXT_CODECS or not isinstance(value, str) or HOLE in value:
        raise TooMuch
    return value.encode(str(name), "replace")


# Building texts


def _format(text: str, *values: Any, **names: Any) -> str:
    """str.format, but only for simple fields. A width such as {:>999999999} costs memory."""
    count = -1

    def fill(field: re.Match[str]) -> str:
        nonlocal count
        if field[0] in ("{{", "}}"):
            return field[0][0]
        name, spec = field[1] or "", field[2] or ""
        if name == "":
            count += 1
            name = str(count)
        if not re.fullmatch(r"\w+", name) or re.search(r"\d{4}|[{}]", spec):
            return HOLE
        try:
            value = values[int(name)] if name.isdigit() else names[name]
        except (IndexError, KeyError):
            return HOLE
        return text_of(value, spec)

    return small(re.sub(r"\{\{|\}\}|\{([^{}:!]*)(?:![rsa])?(?::([^{}]*))?\}", fill, text))


def text_of(value: Any, spec: str = "") -> str:
    """How a value looks inside of a text."""
    if isinstance(value, str) and HOLE in value:
        return value
    if not isinstance(value, str | int | float | bool | None | bytes):
        return HOLE
    if re.search(r"\d{4}", spec):
        return HOLE
    try:
        return format(value, spec)
    except (ValueError, TypeError):
        return HOLE


def percent(text: str, values: Any) -> str:
    """The operator % for texts."""
    if re.search(r"%[^a-zA-Z%]*(\d{4}|\*)", text):
        raise TooMuch
    given = values if isinstance(values, tuple | dict) else (values,)
    if isinstance(given, dict):
        known: Any = {key: text_of(value) for key, value in given.items()}
        text = re.sub(r"%\((\w+)\)[^a-zA-Z%]*[a-zA-Z]", r"%(\1)s", text)
    else:
        known = tuple(
            value if isinstance(value, int | float) else text_of(value) for value in given
        )
    try:
        return small(text % known)
    except (TypeError, ValueError, KeyError, OverflowError):
        raise TooMuch from None


def _join(text: Any, items: Any) -> Any:
    if not isinstance(items, list | tuple | str | dict):
        raise TooMuch
    parts = list(items)
    if isinstance(text, bytes):
        if not all(isinstance(one, bytes) for one in parts):
            raise TooMuch
        return small(text.join(parts))
    known = [one if isinstance(one, str) else HOLE for one in parts]
    if sum(map(len, known)) + len(text) * len(known) > MAX_SIZE:
        raise TooMuch
    return text.join(known)


def _replace(text: Any, old: Any, new: Any, count: Any = -1) -> Any:
    if len(text) + text.count(old) * len(new) > MAX_SIZE:
        raise TooMuch
    return text.replace(old, new, count)


def _translate(text: Any, table: Any) -> Any:
    if not isinstance(text, str) or not isinstance(table, dict) or len(text) > 20_000:
        raise TooMuch
    return small(text.translate(table))


def _make_table(first: Any, second: Any = None, third: Any = None) -> Any:
    if second is None:
        return str.maketrans(first)
    return str.maketrans(first, second, third) if third else str.maketrans(first, second)


_SAFE = (
    "lower upper title capitalize swapcase casefold strip lstrip rstrip removeprefix removesuffix "
    "startswith endswith find rfind index rindex count isdigit isalpha isalnum isupper islower "
    "isspace split rsplit splitlines partition rpartition hex"
).split()
_WIDE = "ljust rjust center zfill expandtabs".split()
# The result of these is right also when a part of the text is not known
_WITH_HOLES = "format format_map join lower upper strip lstrip rstrip replace".split()


def _has_hole(value: Any) -> bool:
    return isinstance(value, str) and HOLE in value


def method(value: Any, name: str, arguments: list[Any], names: dict[str, Any]) -> Any:
    """Call a method of a text or of bytes."""
    if any(not isinstance(one, _PLAIN) for one in [*arguments, *names.values()]):
        raise TooMuch
    if _has_hole(value) and name not in _WITH_HOLES:
        raise TooMuch
    if name == "format" and isinstance(value, str):
        return _format(value, *arguments, **names)
    if name == "format_map" and isinstance(value, str) and isinstance(arguments[0], dict):
        return _format(value, **arguments[0])
    if name == "join":
        return _join(value, *arguments)
    if name == "decode" and isinstance(value, bytes):
        return decode(value, *(arguments or list(names.values())))
    if name == "encode" and isinstance(value, str):
        return encode(value, *(arguments or list(names.values())))
    if name == "replace":
        return _replace(value, *arguments)
    if name == "translate":
        return _translate(value, *arguments)
    if name in _WIDE:
        if any(isinstance(one, int) and one > _MAX_WIDTH for one in arguments):
            raise TooMuch
        return small(getattr(value, name)(*arguments))
    if name in _SAFE:
        return small(getattr(value, name)(*arguments, **names))
    raise TooMuch


_PLAIN = (str, bytes, int, float, bool, list, tuple, dict, type(None), slice)


def _range(*numbers: Any) -> list[int]:
    found = range(*numbers)
    if len(found) > _MAX_ITEMS:
        raise TooMuch
    return list(found)


def _int(value: Any = 0, base: Any = None) -> int:
    if isinstance(value, str | bytes) and len(value) > 80:
        raise TooMuch
    return int(value) if base is None else int(value, base)


def _bytes(value: Any = b"", *more: Any) -> bytes:
    if isinstance(value, int):
        raise TooMuch
    return encode(value, *more) if isinstance(value, str) else bytes(value)


def _str(value: Any = "", *more: Any) -> str:
    return decode(value, *more) if more else text_of(value)


# Functions of the inspected program that stand for one of these
FUNCTIONS: dict[str, Callable[..., Any]] = {
    "base64.b64decode": lambda value, *_: b64(value),
    "base64.standard_b64decode": b64,
    "base64.urlsafe_b64decode": b64,
    "base64.decodebytes": b64,
    "base64.b32decode": lambda value, *_: base64.b32decode(_to_bytes(value), casefold=True),
    "base64.b16decode": lambda value, *_: unhex(value),
    "base64.b85decode": lambda value: base64.b85decode(_to_bytes(value)),
    "base64.a85decode": lambda value: base64.a85decode(_to_bytes(value)),
    "base64.b64encode": lambda value, *_: base64.b64encode(_to_bytes(value)),
    "binascii.unhexlify": unhex,
    "binascii.a2b_hex": unhex,
    "binascii.a2b_base64": b64,
    "bytes.fromhex": unhex,
    "bytearray.fromhex": unhex,
    "codecs.decode": decode,
    "codecs.encode": encode,
    "zlib.decompress": lambda value, *_: unpack(value),
    "gzip.decompress": unpack,
    "bz2.decompress": unpack,
    "lzma.decompress": lambda value, *_: unpack(value),
    "urllib.parse.unquote": lambda value: urllib.parse.unquote(_whole(value)),
    "urllib.parse.unquote_plus": lambda value: urllib.parse.unquote_plus(_whole(value)),
    "urllib.parse.quote": lambda value, *_: urllib.parse.quote(_whole(value)),
    "html.unescape": lambda value: html.unescape(_whole(value)),
    "str.maketrans": _make_table,
    "chr": chr,
    "ord": ord,
    "len": len,
    "hex": hex,
    "bin": bin,
    "abs": abs,
    "bool": bool,
    "int": _int,
    "float": float,
    "str": _str,
    "bytes": _bytes,
    "bytearray": _bytes,
    "list": lambda value=(): list(value),
    "tuple": lambda value=(): tuple(value),
    "reversed": lambda value: list(value)[::-1],
    "sorted": lambda value: sorted(value),
    "range": _range,
    "enumerate": lambda value, start=0: list(enumerate(value, start)),
    "zip": lambda *values: list(zip(*values, strict=False)),
    "min": min,
    "max": max,
    "sum": lambda value, start=0: sum(value, start),
}
# What these return was hidden before
DECODERS = {
    name
    for name in FUNCTIONS
    if name.split(".")[0] in ("base64", "binascii", "bytes", "bytearray", "codecs", "zlib", "gzip")
    or name in ("bz2.decompress", "lzma.decompress", "chr")
} - {"base64.b64encode", "codecs.encode", "bytes", "bytearray"}


def _whole(value: Any) -> str:
    if not isinstance(value, str) or HOLE in value:
        raise TooMuch
    return value


def call(name: str, arguments: list[Any], names: dict[str, Any]) -> Any:
    """Work out one of the functions above. TooMuch means that the result is not known."""
    if any(not isinstance(one, _PLAIN) for one in [*arguments, *names.values()]):
        raise TooMuch
    if name != "str" and any(_has_hole(one) for one in arguments):
        raise TooMuch
    try:
        return small(FUNCTIONS[name](*arguments, **names))
    except (ValueError, TypeError, OverflowError, ArithmeticError, LookupError, RecursionError):
        raise TooMuch from None
    except (binascii.Error, MemoryError):
        raise TooMuch from None


def operate(sign: str, left: Any, right: Any) -> Any:
    """Work out left + right and the like."""
    if not isinstance(left, _PLAIN) or not isinstance(right, _PLAIN):
        raise TooMuch
    if sign not in ("+", "*", "%") and (_has_hole(left) or _has_hole(right)):
        raise TooMuch
    if sign == "%" and isinstance(left, str):
        return percent(left, right)
    if sign == "*":
        for one, times in ((left, right), (right, left)):
            if isinstance(times, int) and isinstance(one, str | bytes | list | tuple):
                if len(one) * max(times, 0) > MAX_SIZE:
                    raise TooMuch
    numbers = isinstance(left, int | float) and isinstance(right, int | float)
    if sign in ("**", "<<") and not (numbers and abs(right) <= 256 and abs(left) < 1 << 64):
        raise TooMuch
    try:
        return small(_SIGNS[sign](left, right))
    except (ValueError, TypeError, OverflowError, ArithmeticError, KeyError):
        raise TooMuch from None


_SIGNS: dict[str, Callable[[Any, Any], Any]] = {
    "+": lambda a, b: a + b,
    "-": lambda a, b: a - b,
    "*": lambda a, b: a * b,
    "/": lambda a, b: a / b,
    "//": lambda a, b: a // b,
    "%": lambda a, b: a % b,
    "**": lambda a, b: a**b,
    "<<": lambda a, b: a << b,
    ">>": lambda a, b: a >> b,
    "&": lambda a, b: a & b,
    "|": lambda a, b: a | b,
    "^": lambda a, b: a ^ b,
    "==": lambda a, b: a == b,
    "!=": lambda a, b: a != b,
    "<": lambda a, b: a < b,
    ">": lambda a, b: a > b,
    "<=": lambda a, b: a <= b,
    ">=": lambda a, b: a >= b,
    "in": lambda a, b: a in b,
    "not in": lambda a, b: a not in b,
}
