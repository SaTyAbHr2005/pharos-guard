"""Signed envelopes (DSSE) and the keys of the server. See docs/contracts.md, section 14."""

import base64
import binascii
import hashlib
import hmac
import json
import os
from collections.abc import Iterable
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey, Ed25519PublicKey
from cryptography.hazmat.primitives.serialization import (
    Encoding,
    NoEncryption,
    PrivateFormat,
    PublicFormat,
)

BUNDLE = "application/vnd.pharos.bundle+json"
ENROLLMENT = "application/vnd.pharos.enrollment+json"
EVENT_BATCH = "application/vnd.pharos.event-batch+json"
APPROVAL_ANSWER = "application/vnd.pharos.approval-answer+json"
DEVICE_ORDERS = "application/vnd.pharos.device-orders+json"
_MAX_SIGNATURES = 10


class EnvelopeError(ValueError):
    """The envelope cannot be used. The text never repeats a part of it."""


@dataclass(frozen=True)
class Envelope:
    """What came in. Nothing in it can be trusted before verify."""

    payload_type: str
    signatures: tuple[tuple[str, bytes], ...]  # keyid and signature
    _payload: bytes = field(repr=False)

    def verify(self, payload_type: str, keys: Iterable[bytes]) -> bytes:
        """Return the exact bytes that one of these keys has signed."""
        if self.payload_type != payload_type:
            raise EnvelopeError("the envelope holds something else")
        signed = _to_sign(payload_type, self._payload)
        for key in keys:
            public = Ed25519PublicKey.from_public_bytes(key)
            for _, signature in self.signatures:
                try:
                    public.verify(signature, signed)
                except InvalidSignature:
                    continue
                return self._payload
        raise EnvelopeError("the signature is wrong")

    def unverified_payload(self) -> bytes:
        """Return the payload to look up its key. Never use it for anything else."""
        return self._payload


def _to_sign(payload_type: str, payload: bytes) -> bytes:
    kind = payload_type.encode()
    return b"DSSEv1 %d %s %d %s" % (len(kind), kind, len(payload), payload)


def to_base64(data: bytes) -> str:
    """Return standard base64."""
    return base64.b64encode(data).decode("ascii")


def from_base64(text: str) -> bytes:
    """Read base64 strictly, in the standard or the URL-safe form."""
    try:
        return base64.b64decode(text.replace("-", "+").replace("_", "/"), validate=True)
    except (binascii.Error, ValueError):
        raise EnvelopeError("this is not base64") from None


def public_key(text: str) -> bytes:
    """Read a public key."""
    key = from_base64(text)
    if len(key) != 32:
        raise EnvelopeError("this is not a public key")
    return key


def open_envelope(data: bytes) -> Envelope:
    """Read an envelope without trusting it."""
    try:
        value = json.loads(data)
        signatures = value["signatures"]
        if not 1 <= len(signatures) <= _MAX_SIGNATURES:
            raise ValueError
        found = tuple(
            (_text(one.get("keyid") or ""), from_base64(_text(one["sig"]))) for one in signatures
        )
        return Envelope(_text(value["payloadType"]), found, from_base64(_text(value["payload"])))
    except (ValueError, KeyError, TypeError, AttributeError, RecursionError):
        raise EnvelopeError("this is not a signed envelope") from None


def _text(value: Any) -> str:
    if not isinstance(value, str):
        raise ValueError
    return value


def seal(
    payload_type: str, payload: bytes, signers: Iterable[tuple[str, Ed25519PrivateKey]]
) -> bytes:
    """Sign a payload with every key."""
    signed = _to_sign(payload_type, payload)
    return json.dumps(
        {
            "payload": to_base64(payload),
            "payloadType": payload_type,
            "signatures": [
                {"keyid": name, "sig": to_base64(key.sign(signed))} for name, key in signers
            ],
        }
    ).encode()


def raw_public(key: Ed25519PrivateKey) -> bytes:
    """Return the 32 bytes of the public key."""
    return key.public_key().public_bytes(Encoding.Raw, PublicFormat.Raw)


@dataclass(frozen=True)
class ServerKeys:
    """The keys that sign bundles, and the one behind every company's fingerprint key."""

    signing: tuple[Ed25519PrivateKey, ...] = field(repr=False)
    _fingerprint: bytes = field(repr=False)

    def public(self) -> list[str]:
        """Return the public keys that a device has to trust."""
        return [to_base64(raw_public(key)) for key in self.signing]

    def sign_bundle(self, payload: bytes) -> bytes:
        """Put a bundle into an envelope. While a key is being replaced, both sign."""
        return self._sign(BUNDLE, payload)

    def sign_answer(self, payload: bytes) -> bytes:
        """Sign what a device hears about a request for an approval."""
        return self._sign(APPROVAL_ANSWER, payload)

    def sign_orders(self, payload: bytes) -> bytes:
        """Sign what a device has to stop, and which evidence it should send."""
        return self._sign(DEVICE_ORDERS, payload)

    def _sign(self, payload_type: str, payload: bytes) -> bytes:
        signers = [(hashlib.sha256(raw_public(key)).hexdigest()[:16], key) for key in self.signing]
        return seal(payload_type, payload, signers)

    def fingerprint_key(self, tenant_id: str) -> bytes:
        """Return the key for the keyed hashes of one company. Nothing has to be stored."""
        return hmac.new(
            self._fingerprint, f"pharos fingerprint\n{tenant_id}".encode(), hashlib.sha256
        ).digest()


def make_keys(path: Path) -> None:
    """Make the key file. An older one is never replaced."""
    key = Ed25519PrivateKey.generate().private_bytes(
        Encoding.Raw, PrivateFormat.Raw, NoEncryption()
    )
    made = {"signing": [to_base64(key)], "fingerprint": to_base64(os.urandom(32))}
    with os.fdopen(os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "w") as file:
        json.dump(made, file)


def read_keys(path: Path) -> ServerKeys:
    """Read the key file."""
    try:
        value = json.loads(path.read_text(encoding="utf-8"))
        signing = tuple(
            Ed25519PrivateKey.from_private_bytes(from_base64(one)) for one in value["signing"]
        )
        fingerprint = from_base64(value["fingerprint"])
        if not 1 <= len(signing) <= _MAX_SIGNATURES or len(fingerprint) != 32:
            raise ValueError
    except (ValueError, KeyError, TypeError):
        raise EnvelopeError("the key file is damaged") from None
    return ServerKeys(signing, fingerprint)
