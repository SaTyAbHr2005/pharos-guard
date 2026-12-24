"""Turn Python values into JSON for the edge, and cleaned JSON back into arguments."""

import dataclasses
import inspect
import math
from typing import Any

_MAX_DEPTH = 50  # the contract allows 64 for the whole message
_MAX_SAFE = 2**53 - 1


def to_json(value: Any, depth: int = 0) -> Any:
    """Return the value as JSON. Of a value that JSON does not know, only the type is shown."""
    if depth > _MAX_DEPTH:
        return {"python_type": "too deep"}
    if value is None or isinstance(value, bool):
        return value
    if isinstance(value, str):
        # Half a character cannot be written as UTF-8.
        return str(value).encode("utf-8", "replace").decode("utf-8")
    if isinstance(value, int):
        return int(value) if abs(value) <= _MAX_SAFE else str(int(value))
    if isinstance(value, float):
        return float(value) if math.isfinite(value) else {"python_type": "float"}
    if isinstance(value, dict) and all(isinstance(name, str) for name in value):
        return {to_json(name): to_json(inner, depth + 1) for name, inner in value.items()}
    if isinstance(value, list | tuple):
        return [to_json(inner, depth + 1) for inner in value]
    if dataclasses.is_dataclass(value) and not isinstance(value, type):
        return {
            field.name: to_json(getattr(value, field.name, None), depth + 1)
            for field in dataclasses.fields(value)
        }
    fields = getattr(type(value), "model_fields", None)  # a Pydantic model
    if isinstance(fields, dict):
        return {name: to_json(getattr(value, name, None), depth + 1) for name in fields}
    kind = type(value)
    return {"python_type": f"{kind.__module__}.{kind.__qualname__}"}


class Arguments:
    """The arguments of one call, by the names that the function gives them."""

    def __init__(self, signature: inspect.Signature, args: tuple, kwargs: dict[str, Any]) -> None:
        self._bound = signature.bind(*args, **kwargs)
        self._bound.apply_defaults()

    def to_json(self) -> dict[str, Any]:
        """Return what the edge checks."""
        return {name: to_json(value) for name, value in self._bound.arguments.items()}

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
