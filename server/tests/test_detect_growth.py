"""No text may make a check take more than linear time.

A device can send 1 MiB. When the time grows with the square of the length, one such text
keeps a detector busy for minutes. So every prefix, separator and label is repeated here in
two lengths. The edge has the same test, with the same pieces for secrets.
"""

# ruff: noqa: E501

import json
import time
from pathlib import Path

import pytest

from pharos_server.detect import documents, personal, redact, secrets
from pharos_server.detect.base import Part

SMALL, TIMES = 3_000, 16
BIG = SMALL * TIMES

FILE = Path(__file__).parents[2] / "guard/internal/leaks/testdata/pieces.json"
SECRETS = [tuple(one) for one in json.loads(FILE.read_text("utf-8").replace("¦", ""))]
SECRETS += [("", form.prefix + more) for form in secrets.FORMATS for more in ("", "a", "a.")]
SECRETS += [
    ("", f"{word}{sign}") for word, _ in secrets._KEYWORDS for sign in ("", "=", ": ", " is ")
]

PERSONAL = [
    ("", "a@"), ("", "a@b"), ("", "a@b.co "), ("", "a@b.co,"), ("", ".a@b"), ("", "%40"), ("", "a%40b.co "),
    ("", "x1@ybl "), ("", "://a@b.co"), ("", "'a"), ("", "a'"), ("", "a."), ("a@", "a."), ("a@", "a-"),
    ("", "phone "), ("", "call "), ("", "call a"), ("call ", "a"), ("", "reach a b at "), ("", "reach a "), ("reach ", "a "),
    ("", "card "), ("", "aadhaar "), ("", "pan card "), ("", "gst no "), ("", "account no "), ("", "ifsc "), ("", "voter "),
    ("", "patient "), ("", "patient: "), ("", "customer A B "), ("", "customer Aa Bb "), ("", "full name"), ("", "full name: "),
    ("", "name: A"), ("name", " "), ("name:", " "), ("", "name: Aa Bb "), ("", "Dear "), ("", "Dear A "), ("Dear ", "A"), ("Dear ", "A-"),
    ("", "Mr. "), ("", "Hi A-a "), ("", "Good morning "), ("patient ", "A"), ("patient ", "A-"), ("patient ", "Aa "), ("patient ", "A "),
    ("patient ", "A'"), ("salary ", "A.A"), ("", "4242 4242 4242 4242 "), ("", "4242424242424242,"), ("card ", "4242"), ("card ", "4 "),
    ("", "card 4242424242424242 "), ("", "9999 0000 1231 "), ("", "aadhaar 999900001231 "), ("", "ABCPA0000Z "), ("", "pan abcpa0000z "),
    ("", "27ABCPA0000Z1ZO "), ("", "DE89"), ("", "DE89 "), ("DE89", "A1B2 "), ("", "DE89 3704 0044 0532 0130 00 "), ("", "+91"),
    ("", "+91 98100 12345 "), ("", "(212) 555-0127 "), ("", "phone 9810012345 "), ("", "account 001122334455 "), ("", "001122334455 "),
    ("", "account 001122334455 ABCD0123456 "), ("", "ABCD0123456 "), ("", "ABC1234567 "), ("", "DL0420110149646 "), ("", "1-"),
    ("", "1 "), ("", "1."), ("", "(1)"), ("", "(1"), ("a,b,c\n", "1,2,3\n"), ("a,b\n", "1,2\n"), ("name,phone,x\n", "Aa Bb,9810012345,1\n"),
    ("a,phone,c\n1,", "9810012345 "), ("a,b,c\n1,", "a@b.co "), ("", "a,b,c\n"), ("", ",,\n"), ("", "|"), ("", "||\n"), ("", "Ab "),
]  # fmt: skip

DOCUMENTS = [
    ("", "confidential"), ("", "confidential "), ("", "confidential\n"), ("", "confidential|"), ("", "| confidential "),
    ("", "a - confidential b - "), ("", "confidential. "), ("", "(confidential) "), ("", "internal "), ("", "for internal use only "),
    ("", "Internal use only. a "), ("", "classification"), ("", "classification "), ("", "classification: "), ("", "\nclassification: "),
    ("classification", " "), ("classification:", " "), ("", "this document is "), ("", "this document and its content "),
    ("", "do not distribute "), ("", "strictly "), ("", "strictly private and "), ("", "tlp:"), ("", "- "), ("", " - "), ("", "#"),
    ("", "\n#"), ("", "- \n"), ("", "[confidential] "), ("", "restricted, "), ("", "(c) "), ("", "need to know "),
]  # fmt: skip


def _seconds(work, text):
    start = time.perf_counter()
    work(text)
    return time.perf_counter() - start


def assert_linear(work, pieces, slack=0.05):
    """Fail for each piece with which the time grows much faster than the length."""
    bad = []
    for first, again, *last in pieces:
        small, big = (first + again * (size // len(again)) + "".join(last) for size in (SMALL, BIG))
        for _ in range(3):  # another program can make one try slow
            before, after = _seconds(work, small), _seconds(work, big)
            if after <= 4 * TIMES * before + slack:
                break
        else:
            bad.append((first, again, round(before, 4), round(after, 4)))
    assert not bad


@pytest.mark.parametrize("check", secrets._CHECKS, ids=lambda check: check.__name__)
def test_secrets(check):
    assert_linear(check, SECRETS)


def test_a_secret_by_its_name():
    assert_linear(lambda text: secrets.by_name("password", text), SECRETS)
    assert_linear(lambda text: secrets.by_name("cookie", text), SECRETS)


def test_personal_data():
    # Without the language model, which reads at most a fixed number of signs.
    assert_linear(lambda text: personal.details(text, most=0), PERSONAL)


def test_markings():
    look = documents.DETECTORS[0].look
    assert_linear(lambda text: look(Part("", "text", text)), DOCUMENTS)


def test_fingerprints():
    key = b"k" * documents.KEY_SIZE
    assert_linear(
        lambda text: documents.fingerprints(text, key), [("", "a"), ("", "a "), ("", "é ")]
    )


def _different(make):
    """Return a text of one size with values that are all different."""

    def text(size):
        out, number, length = [], 0, 0
        while length < size:
            out.append(make(number))
            length += len(out[-1])
            number += 1
        return "".join(out)

    return text


@pytest.mark.parametrize(
    "make",
    [
        lambda n: f"password=x{n}!yZ\n",
        lambda n: f"name{n}@example.com ",
        lambda n: f"password=samestart{n}\n",
        lambda n: f"phone +91 98{n:03} {n * 7919 % 100000:05}\n",
        lambda n: f"password=a{n} a{n} ",
        lambda n: f"password={'ab1!' * 20}{n}\n",
    ],
    ids=["passwords", "emails", "same start", "phones", "short ones", "long ones"],
)
def test_redact_with_many_values(make):
    text = _different(make)
    small, big = text(SMALL), text(BIG)
    before = min(_seconds(redact.redact, small) for _ in range(2))
    after = _seconds(redact.redact, big)
    assert after <= 4 * TIMES * before + 0.5
