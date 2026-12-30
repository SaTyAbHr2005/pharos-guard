import asyncio
import contextlib
import json
import time

import httpx
import jwt
import pytest
from cryptography.hazmat.primitives.asymmetric.ec import SECP256R1, generate_private_key
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

from pharos_server import signin
from pharos_server.signin import LoginServiceError, NotSignedIn, SignIn, is_safe

ISSUER = "https://login.example.com/acme"


def jwk(key, name, kind):
    maker = {"EdDSA": jwt.algorithms.OKPAlgorithm, "ES256": jwt.algorithms.ECAlgorithm}[kind]
    return {**json.loads(maker.to_jwk(key.public_key())), "kid": name, "alg": kind, "use": "sig"}


class Service:
    """A pretend login service."""

    def __init__(self):
        self.asked, self.status, self.keys, self.changes = [], 200, [], {}
        self.jwks = ISSUER + "/keys"
        client = httpx.AsyncClient(transport=httpx.MockTransport(self.answer))
        self.sign_in = SignIn(None, client)

    async def answer(self, request):
        self.asked.append(str(request.url))
        await asyncio.sleep(0)
        if self.status != 200:
            return httpx.Response(self.status, headers={"location": "https://evil.example.com"})
        if str(request.url) == self.jwks:
            return httpx.Response(200, json={"keys": self.keys})
        return httpx.Response(200, json={"issuer": ISSUER, "jwks_uri": self.jwks, **self.changes})

    def key(self, name):
        return asyncio.run(self.sign_in._key(ISSUER, name))


@pytest.fixture
def service():
    made = Service()
    made.keys = [jwk(Ed25519PrivateKey.generate(), "one", "EdDSA")]
    return made


def test_many_callers_ask_once(service):
    async def many():
        calls = (service.sign_in._key(ISSUER, f"unknown {n}") for n in range(50))
        return await asyncio.gather(*calls, return_exceptions=True)

    found = asyncio.run(many())
    assert {type(one) for one in found} == {NotSignedIn}
    assert len(service.asked) == 2  # what it says about itself, and its keys


def test_a_new_key_is_found_after_a_while(service, monkeypatch):
    assert service.key("one").key_id == "one"
    service.keys = [jwk(generate_private_key(SECP256R1()), "two", "ES256")]
    with pytest.raises(NotSignedIn):
        service.key("two")
    later = time.monotonic() + 31
    monkeypatch.setattr(signin.time, "monotonic", lambda: later)
    assert service.key("two").algorithm_name == "ES256"
    with pytest.raises(NotSignedIn):
        service.key("one")


def test_a_service_that_is_away(service, monkeypatch):
    service.key("one")
    service.status = 500
    later = time.monotonic() + 601
    monkeypatch.setattr(signin.time, "monotonic", lambda: later)
    assert service.key("one").key_id == "one"  # the key from before still counts
    before = len(service.asked)
    for _ in range(10):
        with pytest.raises(LoginServiceError):
            service.key("two")
    assert len(service.asked) == before


def test_a_known_key_never_waits(service, monkeypatch):
    service.key("one")
    # The clock must go on here, because the time limits need it.
    service.sign_in._keys[ISSUER].asked_at -= 31
    monkeypatch.setattr(signin, "_ANSWER_TIME", 0.2)

    async def both():
        hangs = asyncio.Event()

        async def never(_):
            hangs.set()
            await asyncio.sleep(60)

        monkeypatch.setattr(service.sign_in, "_ask", never)
        stranger = asyncio.create_task(service.sign_in._key(ISSUER, "unknown"))
        await hangs.wait()
        known = await asyncio.wait_for(service.sign_in._key(ISSUER, "one"), 0.1)
        with pytest.raises(LoginServiceError):
            await stranger
        return known

    assert asyncio.run(both()).key_id == "one"


@pytest.mark.parametrize(
    "changes",
    [
        {"issuer": "https://evil.example.com"},
        {"jwks_uri": "http://login.example.com/keys"},
        {"jwks_uri": "http://169.254.169.254/latest"},
        {"jwks_uri": "file:///etc/passwd"},
        {"jwks_uri": None},
    ],
)
def test_a_service_that_lies(service, changes):
    service.changes = changes
    with pytest.raises(LoginServiceError):
        service.key("one")
    assert len(service.asked) == 1


def test_a_redirect_is_not_followed(service):
    service.status = 302
    with pytest.raises(LoginServiceError):
        service.key("one")
    assert len(service.asked) == 1


def test_only_these_kinds_of_keys(service):
    service.keys += [
        {"kty": "oct", "k": "AAAA", "kid": "shared", "alg": "HS256"},
        {**service.keys[0], "kid": "for secrets", "use": "enc"},
        {"kty": "??", "kid": "x"},
        "nonsense",
    ]
    service.key("one")
    for name in ("shared", "for secrets", "x", None, 7):
        with pytest.raises(NotSignedIn):
            service.key(name)


def test_safe_addresses():
    for address, safe in {
        "https://login.example.com": True,
        "http://127.0.0.1:47613/realms/acme": True,
        "http://localhost/x": True,
        "http://login.example.com": False,
        "http://127.0.0.1.example.com": False,
        "https://user@login.example.com": False,
        "http://[::1": False,
        "ftp://127.0.0.1": False,
        "": False,
    }.items():
        assert is_safe(address) is safe, address


TENANT, OBJECT = "aaaaaaaa-1111-1111-1111-111111111111", "BBBBBBBB-2222-2222-2222-222222222222"


@pytest.mark.parametrize(
    ("claims", "kept"),
    [
        ({"tid": TENANT, "oid": OBJECT}, f"{TENANT}/{OBJECT.lower()}"),
        ({}, ""), ({"tid": TENANT}, ""), ({"tid": TENANT, "oid": "x"}, ""),
        ({"tid": TENANT, "oid": f"{OBJECT}\n"}, ""), ({"tid": [TENANT], "oid": OBJECT}, ""),
    ],
)  # fmt: skip
def test_who_somebody_is_in_the_directory(claims, kept):
    assert signin._directory(claims) == kept


@pytest.mark.parametrize(("verified", "kept"), [(True, "a@b.c"), (None, "a@b.c"), (False, "")])
def test_an_address_that_nobody_checked_is_not_kept(verified, kept):
    """Accounts at a vendor are joined by it, so nobody may write the one of a colleague."""
    asked = []

    class Tables:
        @contextlib.asynccontextmanager
        async def company(self, tenant_id):
            yield self

        async def execute(self, query, *values):
            asked.append(values)

        async def fetchval(self, query, *values):
            return "usr_1"

        async def fetchrow(self, query, *values):
            return {"user_id": "usr_1", "security_role": False}

    claims = {"sub": "x", "name": "A", "email": "a@b.c", "azp": "x"}
    if verified is not None:
        claims["email_verified"] = verified
    one = SignIn.__new__(SignIn)
    one._database = Tables()
    asyncio.run(one._remember("ten_1", claims))
    assert asked[0][4] == kept
