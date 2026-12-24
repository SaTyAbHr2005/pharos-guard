import base64
import json
from pathlib import Path

import pytest
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

from pharos_server import envelopes
from pharos_server.envelopes import EnvelopeError, open_envelope, public_key, seal

ROOT = Path(__file__).parents[2]
SHARED = json.loads((ROOT / "contracts/testvalues/envelope.json").read_text(encoding="utf-8"))
KEY = Ed25519PrivateKey.from_private_bytes(base64.b64decode(SHARED["seed"]))
TRUSTED = [public_key(SHARED["public_key"])]


def test_the_example_of_the_specification():
    kind, text = "http://example.com/HelloWorld", b"hello world"
    expected = b"DSSEv1 29 http://example.com/HelloWorld 11 hello world"
    assert envelopes._to_sign(kind, text) == expected


def test_both_languages_make_the_same_envelope():
    payload = SHARED["payload"].encode()
    made = seal(SHARED["payload_type"], payload, [(SHARED["keyid"], KEY)])
    assert json.loads(made) == SHARED["envelope"]
    assert open_envelope(made).verify(SHARED["payload_type"], TRUSTED) == payload


def test_what_is_refused():
    kind, good = SHARED["payload_type"], SHARED["envelope"]
    other = [public_key(SHARED["other_public_key"])]
    changed = {**good, "payload": base64.b64encode(b"{}").decode()}
    for value, wanted, keys in (
        (good, kind, other),
        (good, kind, []),
        (good, "application/json", TRUSTED),
        ({**good, "payloadType": "application/json"}, "application/json", TRUSTED),
        (changed, kind, TRUSTED),
    ):
        with pytest.raises(EnvelopeError):
            open_envelope(json.dumps(value).encode()).verify(wanted, keys)
    for value in (
        {**good, "signatures": []},
        {**good, "signatures": good["signatures"] * 11},
        {**good, "payload": "not base64!"},
        {**good, "payload": None},
        {"payload": good["payload"]},
        [],
    ):
        with pytest.raises(EnvelopeError):
            open_envelope(json.dumps(value).encode())


def test_url_safe_base64_and_a_second_signature():
    good = SHARED["envelope"]
    signature = good["signatures"][0]
    safe = signature["sig"].replace("+", "-").replace("/", "_")
    wrong = {"sig": base64.b64encode(b"x" * 64).decode()}
    value = {**good, "more": 1, "signatures": [wrong, {"sig": safe}]}
    found = open_envelope(json.dumps(value).encode()).verify(SHARED["payload_type"], TRUSTED)
    assert found == SHARED["payload"].encode()


def test_the_key_file(tmp_path):
    path = tmp_path / "keys.json"
    envelopes.make_keys(path)
    keys = envelopes.read_keys(path)
    with pytest.raises(FileExistsError):
        envelopes.make_keys(path)
    first, second = keys.fingerprint_key("ten_a"), keys.fingerprint_key("ten_b")
    assert first != second and len(first) == 32
    assert keys.fingerprint_key("ten_a") == first
    assert "PrivateKey" not in repr(keys) and "bytes" not in repr(keys)
    for text in ("", "{}", '{"signing": [], "fingerprint": ""}'):
        path.write_text(text)
        with pytest.raises(EnvelopeError):
            envelopes.read_keys(path)
