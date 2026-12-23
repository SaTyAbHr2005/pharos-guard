import json
from pathlib import Path

import pytest

from pharos_server import ids

VALUES = json.loads(
    (Path(__file__).parents[2] / "contracts/testvalues/ids.json").read_text(encoding="utf-8")
)


@pytest.mark.parametrize("case", VALUES["generated"], ids=lambda case: case["id"])
def test_shared_generated_values(case):
    made = ids._build(case["prefix"], case["unix_ms"], bytes.fromhex(case["random_hex"]))
    assert made == case["id"]
    assert ids.is_valid_id(made)


@pytest.mark.parametrize("value", VALUES["valid"])
def test_shared_valid_values(value):
    assert ids.is_valid_id(value)


@pytest.mark.parametrize("value", VALUES["invalid"])
def test_shared_invalid_values(value):
    assert not ids.is_valid_id(value)


def test_new_ids_are_valid_and_different():
    made = [ids.new_id(prefix) for prefix in ids.PREFIXES for _ in range(100)]
    assert all(map(ids.is_valid_id, made))
    assert len(set(made)) == len(made)


@pytest.mark.parametrize(
    ("prefix", "unix_ms", "random"),
    [("nope", 0, bytes(10)), ("act", -1, bytes(10)), ("act", 2**48, bytes(10)), ("act", 0, b"")],
)
def test_bad_input_is_refused(prefix, unix_ms, random):
    with pytest.raises(ValueError):
        ids._build(prefix, unix_ms, random)
