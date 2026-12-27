import copy
import hashlib
import json
import re
from datetime import datetime
from pathlib import Path

import pytest
from jsonschema import Draft202012Validator, FormatChecker, ValidationError, validators
from referencing import Registry
from referencing.jsonschema import DRAFT202012

from pharos_server import contracts
from pharos_server.contracts import ContractError

ROOT = Path(__file__).parents[2]
SCHEMAS = {
    path.name.removesuffix(".schema.json"): json.loads(path.read_text(encoding="utf-8"))
    for path in sorted((ROOT / "contracts/schemas").glob("*.schema.json"))
}
# The version that this project writes. Go, the Python kit and the server have to agree.
VERSION = re.search(
    r'^const Version = "(.+)"$',
    (ROOT / "guard/internal/contracts/contracts.go").read_text(encoding="utf-8"),
    re.MULTILINE,
).group(1)
KINDS = {kind.__name__.lower(): kind for kind in contracts.Contract.__subclasses__()}
VALID = sorted((ROOT / "contracts/examples").glob("*/valid-*.json"))
INVALID = sorted((ROOT / "contracts/examples").glob("*/invalid-*.json"))

_formats = FormatChecker(formats=())


@_formats.checks("date-time", raises=ValueError)
def _is_time(value):
    return not isinstance(value, str) or datetime.strptime(value, "%Y-%m-%dT%H:%M:%S.%fZ")


def _pattern(validator, pattern, value, schema):
    # In JSON Schema "$" is the very end. In Python it also matches before a last newline.
    if isinstance(value, str) and not re.search(re.sub(r"\$$", r"\\Z", pattern), value):
        yield ValidationError("pattern")


# Without "$schema", the library keeps using _Validator when one file refers to another.
_registry = Registry().with_resources(
    (
        schema["$id"],
        DRAFT202012.create_resource({k: v for k, v in schema.items() if k != "$schema"}),
    )
    for schema in SCHEMAS.values()
)
_Validator = validators.extend(Draft202012Validator, {"pattern": _pattern})


def schema_accepts(name, value):
    checker = _Validator(SCHEMAS[name], registry=_registry, format_checker=_formats)
    return checker.is_valid(value)


def model_accepts(name, value):
    try:
        contracts.decode(KINDS[name], json.dumps(value).encode())
    except ContractError:
        return False
    return True


def label(path):
    return f"{path.parent.name}/{path.stem}"


def test_every_message_has_a_schema_a_model_and_examples():
    names = set(SCHEMAS) - {"common"}
    assert names == set(KINDS)
    assert names == {path.parent.name for path in VALID} == {path.parent.name for path in INVALID}


@pytest.mark.parametrize("path", VALID, ids=label)
def test_valid_example_survives_reading_and_writing(path):
    original = json.loads(path.read_bytes())
    kind = KINDS[path.parent.name]
    assert schema_accepts(path.parent.name, original)
    assert json.loads(contracts.encode(contracts.decode(kind, path.read_bytes()))) == original
    extra = json.dumps({"from_the_future": {"a": 1}, **original}).encode()
    assert json.loads(contracts.encode(contracts.decode(kind, extra))) == original


@pytest.mark.parametrize("path", INVALID, ids=label)
def test_invalid_example_is_refused(path):
    with pytest.raises(ContractError):
        contracts.decode(KINDS[path.parent.name], path.read_bytes())


JUNK = (None, True, 0, -1, 1.5, "", "x", "self", "x\n", "x" * 9000, [], ["self"], [None], {})


def changes(value, path=()):
    """Yield every way to remove or replace one part of a message."""
    items = value.items() if isinstance(value, dict) else enumerate(value)
    for key, child in list(items):
        yield (*path, key), "removed", None
        for junk in JUNK:
            yield (*path, key), "replaced", junk
        if isinstance(child, list) and child:
            yield (*path, key), "replaced", child + child[:1]
        if isinstance(child, str):
            yield (*path, key), "replaced", child + "\n"
        if isinstance(child, dict | list):
            yield from changes(child, (*path, key))


@pytest.mark.parametrize("path", VALID, ids=label)
def test_model_and_schema_agree_on_every_small_change(path):
    original = json.loads(path.read_bytes())
    name = path.parent.name
    different, refused = [], 0
    for place, how, new in changes(original):
        changed = copy.deepcopy(original)
        parent = changed
        for key in place[:-1]:
            parent = parent[key]
        if how == "removed":
            del parent[place[-1]]
        else:
            parent[place[-1]] = new
        by_schema = schema_accepts(name, changed)
        refused += not by_schema
        if by_schema != model_accepts(name, changed):
            different.append((place, how, str(new)[:20], f"schema accepts: {by_schema}"))
    assert refused > 20
    assert not different


def test_document_samples_follow_the_schemas():
    text = (ROOT / "docs/contracts.md").read_text(encoding="utf-8")
    samples = [json.loads(block) for block in re.findall(r"```json\n(.*?)```", text, flags=re.S)]
    names = [n for n in SCHEMAS if n != "common"]
    matched = {name for name in names for sample in samples if schema_accepts(name, sample)}
    assert matched == set(names) - {"abilities"}


def test_changed_schema_needs_a_new_version():
    versions = json.loads((ROOT / "contracts/versions.json").read_text(encoding="utf-8"))
    current = VERSION
    # Parsed and sorted first, so only a real change counts.
    digest = hashlib.sha256(json.dumps(SCHEMAS, sort_keys=True).encode()).hexdigest()
    assert versions.get(current) == digest, (
        f"The schemas changed but the version is still {current}. Raise it in guard, the kit "
        f"and admin.py, and add it to contracts/versions.json with {digest}"
    )
    assert list(versions)[-1] == current
    assert len(set(versions.values())) == len(versions)


def test_limits():
    deepest = b"[" * contracts.MAX_DEPTH + b"]" * contracts.MAX_DEPTH
    assert contracts.parse("test", deepest)
    for bad in (b"[" + deepest + b"]", b"[" * 100_000):
        with pytest.raises(ContractError):
            contracts.parse("test", bad)
    with pytest.raises(ContractError, match="larger"):
        contracts.decode(contracts.Action, b" " * (contracts.MAX_MESSAGE_SIZE + 1))


def test_errors_do_not_repeat_values():
    text = (ROOT / "contracts/examples/action/valid-shell-command.json").read_text(encoding="utf-8")
    for old in ('"pre_tool_call"', '"act_01MAH2YB2WMTB8V4HKF3WM3TB9"', '"shell"'):
        for bad in ('"hunter2"', '"hunter2', '{"x": "hunter2"}'):
            with pytest.raises(ContractError) as caught:
                contracts.decode(contracts.Action, text.replace(old, bad, 1).encode())
            assert "hunter2" not in str(caught.value)
            assert caught.value.__context__ is None


HASHES = json.loads((ROOT / "contracts/testvalues/action_hash.json").read_text(encoding="utf-8"))


@pytest.mark.parametrize("case", HASHES, ids=lambda case: case["name"])
def test_shared_action_hashes(case):
    message = json.loads((ROOT / "contracts/examples/action/valid-shell-command.json").read_bytes())
    message["tenant_id"] = case["tenant_id"]
    message["actor"]["user_id"] = case["user_id"]
    message["agent"]["product"] = case["agent_product"]
    message["tool"] = {
        "kind": case["tool_kind"],
        "name": case["tool_name"],
        "vendor_call_id": None,
        "mcp_server": case["mcp_server"],
        "input": json.loads(case["tool_input_json"]),
        "cwd": case["cwd"],
        "declared": case["declared"],
    }
    action = contracts.decode(contracts.Action, json.dumps(message).encode())
    if case["hash"] is None:
        with pytest.raises(ContractError):
            contracts.action_hash(action, case["files"])
    else:
        assert contracts.action_hash(action, case["files"]) == case["hash"]


def test_versions_of_the_same_first_number_are_read():
    text = (ROOT / "contracts/examples/abilities").glob("valid-*.json")
    message = json.loads(next(iter(sorted(text))).read_text(encoding="utf-8"))
    assert message["schema_version"] == VERSION
    for writer in ("sdk/python/src/pharos_guard/_edge.py", "server/src/pharos_server/bundles.py"):
        assert f'"{VERSION}"' in (ROOT / writer).read_text(encoding="utf-8")
    for version in ("1.0", "1.1", "1.27"):
        contracts.from_value(contracts.Abilities, message | {"schema_version": version})
    for version in ("0.6", "2.0", "1", "1.01", "1.0.0", "1.0\n", "", 1.0, None):
        with pytest.raises(ContractError):
            contracts.from_value(contracts.Abilities, message | {"schema_version": version})
