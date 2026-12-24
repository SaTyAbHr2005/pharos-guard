"""Find the detectors that exist."""

from functools import cache
from importlib import import_module
from importlib.util import find_spec

from .base import Detector

# In this order. A module that is not written yet is left out.
_MODULES = ("code", "sql", "hidden", "packages", "secrets", "personal", "documents", "injection")


@cache
def detectors() -> tuple[Detector, ...]:
    """Return every detector. Loading a model happens here, one time."""
    found: list[Detector] = []
    for name in _MODULES:
        if find_spec(f"{__package__}.{name}") is not None:
            found += import_module(f"{__package__}.{name}").DETECTORS
    names = [one.name for one in found]
    if len(names) != len(set(names)):
        raise RuntimeError("two detectors have the same name")
    return tuple(found)
