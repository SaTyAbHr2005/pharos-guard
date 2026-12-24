"""Turn Python values into JSON for the edge, and cleaned JSON back into arguments."""

import dataclasses
import datetime
import decimal
import enum
import inspect
import math
import pathlib
import uuid
from collections.abc import Mapping
from collections.abc import Set as AnySet
from typing import Any

_MAX_DEPTH = 50  # the contract allows 64 for the whole message
_MAX_PARTS = 200_000
_MAX_SAFE = 2**53 - 1
_AS_TEXT = (
    datetime.date,
    datetime.time,
    datetime.timedelta,
    decimal.Decimal,
    pathlib.PurePath,
    uuid.UUID,
)


class TooMuchError(ValueError):
    """The value is too deep or has too many parts to be checked."""


def to_json(value: Any) -> tuple[Any, bool]:
    """Return the value as JSON, and whether all of it can be seen there.

    Of a value that JSON does not know, only the type is shown.
    """
    reader = _Reader()
    return reader.read(value, 0), reader.complete


class _Reader:
    def __init__(self) -> None:
        self.complete = True
        self._left = _MAX_PARTS

    def read(self, value: Any, depth: int) -> Any:
        self._left -= 1
        if depth > _MAX_DEPTH or self._left < 0:
            raise TooMuchError
        if value is None or isinstance(value, bool):
            return value
        if isinstance(value, str):
            # Half a character cannot be written as UTF-8. A subclass can print something else.
            return str.encode(value, "utf-8", "replace").decode("utf-8")
        if isinstance(value, enum.Enum):
            return self.read(value.value, depth + 1)
        if isinstance(value, int):
            whole = int(value)
            return whole if abs(whole) <= _MAX_SAFE else self._large(whole)
        if isinstance(value, float):
            return float(value) if math.isfinite(value) else {"python_type": "float"}
        if isinstance(value, _AS_TEXT):
            return str(value)
        if isinstance(value, bytes | bytearray):
            try:
                return bytes(value).decode("utf-8")
            except UnicodeDecodeError:
                return self._hidden(value)
        if isinstance(value, Mapping):
            return self._fields(value.items(), len(value), depth)
        if isinstance(value, list | tuple | AnySet):
            return [self.read(inner, depth + 1) for inner in value]
        if dataclasses.is_dataclass(value) and not isinstance(value, type):
            names = [field.name for field in dataclasses.fields(value)]
            return self._fields(((n, getattr(value, n, None)) for n in names), len(names), depth)
        names = getattr(type(value), "model_fields", None)  # a Pydantic model
        if isinstance(names, dict):
            found = {name: getattr(value, name, None) for name in names}
            found |= getattr(value, "model_extra", None) or {}
            return self._fields(found.items(), len(found), depth)
        return self._hidden(value)

    def _fields(self, items: Any, count: int, depth: int) -> dict[str, Any]:
        found = {}
        for name, inner in items:
            key = self.read(name, depth + 1)
            found[key if isinstance(key, str) else str(key)] = self.read(inner, depth + 1)
        if len(found) != count:
            self.complete = False  # two names look the same
        return found

    def _large(self, value: int) -> Any:
        try:
            return str(value)
        except ValueError:  # Python does not print thousands of digits
            return self._hidden(value)

    def _hidden(self, value: Any) -> dict[str, str]:
        self.complete = False
        kind = type(value)
        return {"python_type": f"{kind.__module__}.{kind.__qualname__}"}


class Arguments:
    """The arguments of one call, by the names that the function gives them."""

    def __init__(self, signature: inspect.Signature, args: tuple, kwargs: dict[str, Any]) -> None:
        self._bound = signature.bind(*args, **kwargs)
        self._bound.apply_defaults()

    def to_json(self) -> dict[str, Any]:
        """Return what the edge checks."""
        return to_json(self._bound.arguments)[0]

    def replace(self, cleaned: dict[str, Any]) -> bool:
        """Use the cleaned arguments. Return False when one cannot be put back exactly."""
        now = self.to_json()
        if cleaned.keys() != now.keys():
            return False
        kinds = self._bound.signature.parameters
        for name, value in cleaned.items():
            if value == now[name]:
                continue
            old = self._bound.arguments[name]
            if kinds[name].kind is inspect.Parameter.VAR_POSITIONAL:
                old, new = list(old), tuple(value)
            else:
                new = value
            # Without a difference, JSON holds everything that there is to know about it.
            if not _same(old, now[name]):
                return False
            self._bound.arguments[name] = new
        return True

    @property
    def args(self) -> tuple:
        """Return the arguments by position."""
        return self._bound.args

    @property
    def kwargs(self) -> dict[str, Any]:
        """Return the arguments by name."""
        return self._bound.kwargs


def _same(value: Any, as_json: Any) -> bool:
    if type(value) is not type(as_json):
        return False
    if isinstance(value, list):
        return len(value) == len(as_json) and all(map(_same, value, as_json))
    if isinstance(value, dict):
        return value.keys() == as_json.keys() and all(_same(value[n], as_json[n]) for n in value)
    return value == as_json
