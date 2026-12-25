"""The cleaned text must never hold the original value."""

import base64
import random
import re
from urllib.parse import quote

import pytest

from pharos_server.detect.base import Part
from pharos_server.detect.personal import PersonalData, gstin_sign, verhoeff
from pharos_server.detect.redact import HIDDEN, PART, redact
from pharos_server.detect.redact import LETTERS as ALL_LETTERS
from pharos_server.detect.secrets import Secrets

R = random.Random(14)  # noqa: S311 - test data
LETTERS = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
FIRST = "Priya Daniel Meera Oluwaseun Ingrid Tomasz Leila Hiroshi Beatriz Arjun".split()
LAST = "Raman Okafor Iyer Lindqvist Kowalski Haddad Tanaka Marques Bhattacharya".split()


def signs(count, letters=LETTERS):
    return "".join(R.choice(letters) for _ in range(count))


def aadhaar():
    first = "99990000" + signs(3, "0123456789")
    return next(first + str(d) for d in range(10) if verhoeff(first + str(d)))


def spaced(number):
    return " ".join(number[i : i + 4] for i in range(0, len(number), 4))


def tax_number():
    first = "27" + signs(3, "ABCDEFGHJKLM") + "PA0000" + signs(1, "ABCDEFGHJKLM") + "1Z"
    return first + gstin_sign(first)


# Every kind of value, with text in which the detectors find it.
VALUES = {
    "github": (lambda: "gh" + "p_" + signs(36), "use {} here"),
    "aws": (lambda: "AK" + "IA" + signs(16, "ABCDEFGHJKLMNPQRSTUVWXYZ234567"), "id {}."),
    "password": (lambda: signs(14) + "!7x", "DB_PASSWORD={}\n"),
    "short password": (lambda: signs(5) + "9$", 'password = "{}"'),
    "login": (lambda: signs(12), "postgres://bob:{}@db.example.com/x"),
    "email": (lambda: f"{R.choice(FIRST)}.{R.choice(LAST)}{signs(2, '789')}@example.com", "to {}"),
    "aadhaar": (lambda: spaced(aadhaar()), "Aadhaar {}"),
    "gstin": (tax_number, "GSTIN {}"),
    "card": (lambda: "4242 4242 4242 4242", "card {}"),
    "phone": (lambda: "+91 98100 " + signs(5, "0123456789"), "call {}"),
    "account": (lambda: "00" + signs(12, "0123456789"), "account number {}"),
    "name": (lambda: f"{R.choice(FIRST)} {R.choice(LAST)}", "Customer name: {}\n"),
}  # fmt: skip


def spellings(value):
    raw = value.encode()
    yield from (value, value.upper(), value.lower(), quote(value, safe=""), raw.hex())
    yield value.replace("@", "\\u0040")
    yield re.sub("[ -]", "", value)
    yield base64.b64encode(raw).decode().rstrip("=")
    yield base64.urlsafe_b64encode(b"user:" + raw).decode()
    if len(value) >= 12:
        yield value[: max(ALL_LETTERS, len(value) * 2 // 3)]
        yield value[min(len(value) // 3, len(value) - ALL_LETTERS) :]


@pytest.mark.parametrize("kind", VALUES)
def test_the_value_is_gone(kind):
    make, sentence = VALUES[kind]
    for _ in range(25):
        value = make()
        text = "\n".join(
            ["The first line.", sentence.format(value), "and again"]
            + [f"<{one}>" for one in spellings(value)]
            + [sentence.format(make())]
        )
        done = redact(text)
        assert done.complete
        clean = done.text
        for one in spellings(value):
            assert one.lower() not in clean.lower(), kind
        # Nor any longer part that is more than an ordinary word.
        low = value.lower()
        if kind not in ("name", "short password"):
            for i in range(len(low) - PART + 1):
                part = low[i : i + PART]
                if not part.isalpha() and len(set(part)) > 2:
                    assert part not in clean.lower(), kind
            for i in range(len(low) - ALL_LETTERS + 1):
                assert low[i : i + ALL_LETTERS] not in clean.lower(), kind
        if kind == "name":
            assert not any(word in clean for word in value.split())
        assert "The first line." in clean
        assert redact(clean).text == clean


@pytest.mark.parametrize("seed", range(40))
def test_mixed_texts(seed):
    """Many values of all kinds in one text, cut and joined in strange ways."""
    r = random.Random(seed)  # noqa: S311
    values, pieces = [], []
    for _ in range(12):
        kind = r.choice(list(VALUES))
        make, sentence = VALUES[kind]
        value = make()
        values.append((kind, value))
        pieces.append(sentence.format(value))
        pieces.append(r.choice(["\n", " ", ", ", " | ", "\n\n- "]))
    clean = redact("".join(pieces)).text
    for kind, value in values:
        assert value.lower() not in clean.lower(), kind
    for detector in (Secrets(), PersonalData()):
        assert detector.look(Part("", "text", clean)).found == []


def test_the_same_value_gets_the_same_name():
    done = redact(
        "Customer Priya Raman (priya@example.com) wrote to our customer Daniel Okafor.\n"
        "Daniel answered PRIYA@EXAMPLE.COM: +91 98100 12345 or +919810012345, Priya!"
    )
    assert done.text == (
        "Customer [PERSON 1] ([EMAIL 1]) wrote to our customer [PERSON 2].\n"
        "[PERSON 2] answered [EMAIL 1]: [PHONE 1] or [PHONE 1], [PERSON 1]!"
    )
    assert done.counts == {"PERSON": 2, "EMAIL": 1, "PHONE": 1}


AADHAAR = next(f"2345678901{n:02}" for n in range(100) if verhoeff(f"2345678901{n:02}"))


@pytest.mark.parametrize(
    ("label", "number", "size"),
    [("Aadhaar", AADHAAR, 4), ("card", "4111111111111111", 4), ("phone", "+919810012345", 5)],
)
def test_a_number_in_every_spelling(label, number, size):
    groups = [number[i : i + size] for i in range(0, len(number), size)]
    signs = ("", " ", ".", "/", "-", "  ", " - ", "\t", "\n", "_", "\u00a0", "\u2013", ", ")
    spellings = [sign.join(groups) for sign in signs] + [" ".join(number.lstrip("+"))]
    text = f"{label}: {number} ; " + " ; ".join(spellings) + " ; order 2345 is late"
    clean = redact(text).text
    left = re.sub(r"\D", "", re.sub(r"\[[A-Z]+ \d+\]", "", clean.partition("order")[0]))
    assert left == "", clean
    assert len(set(re.findall(r"\[[A-Z]+ \d+\]", clean))) == 1, clean
    assert clean.endswith("order 2345 is late")
    # A longer part of it is not left either.
    part = f"{label}: {number}, and {'.'.join(number.lstrip('+')[1:10])} again"
    assert redact(part).text.endswith("] again")


def test_overlapping_values():
    token = "gh" + "p_" + signs(36)
    done = redact(f"https://bob:{token}@example.com/?token={token}")
    assert token not in done.text
    assert done.counts == {"SECRET": 1}


def test_the_name_in_the_action():
    assert redact("Bearer q1w2e3r4", "/tool/input/Authorization").text == "Bearer [SECRET 1]"
    assert redact("x y", "/tool/input/password").text == "[SECRET 1]"


@pytest.mark.parametrize(
    "text", ["", "Nothing to see here.", "[SECRET 1] and [EMAIL 2]", "password=[SECRET 1]", "नमस्ते"]
)
def test_nothing_to_do(text):
    assert redact(text).text == text
    assert redact(text).counts == {}


def test_too_long():
    done = redact("a" * ((1 << 20) + 1))
    assert (done.text, done.complete) == (HIDDEN, False)
