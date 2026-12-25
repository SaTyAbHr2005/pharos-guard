"""The secret check of the server. It must agree with the one on the edge."""

import json
import re
import time
from pathlib import Path

import pytest

from pharos_server.detect.base import Part
from pharos_server.detect.secrets import DETECTORS, FORMATS, search

CASES = Path(__file__).parents[2] / "guard/internal/leaks/testdata/cases.json"
# A ¦ cuts a fake key in two, so that secret scanners stay quiet.
SHARED = json.loads(CASES.read_text("utf-8").replace("¦", ""))
[SECRETS] = DETECTORS


@pytest.mark.parametrize("case", SHARED["found"], ids=lambda case: case["name"])
def test_finds_what_the_edge_finds(case):
    text = case["before"] + case["secret"] + case["after"]
    start = len(case["before"])
    assert [(s.start, s.end) for s in search(text)] == [(start, start + len(case["secret"]))]


@pytest.mark.parametrize("text", SHARED["nothing"])
def test_leaves_alone_what_the_edge_leaves_alone(text):
    assert search(text) == []


@pytest.mark.parametrize("form", FORMATS, ids=lambda form: form.prefix)
def test_every_format(form):
    body = "aB3dE" * 12
    if not form.inside.fullmatch("a"):
        body = body.upper()
    value = form.prefix + "a." * form.dots + body[: form.least]
    [span] = search(f"see {value}")
    assert (span.start, span.end) == (4, 4 + len(value))
    if len(value) > len(form.prefix) + 12 and form.prefix not in ("sk-", "eyJ"):
        assert search("see " + form.prefix + "a") == []


def test_the_name_in_the_action_counts():
    def found(field, text):
        return [(f.start, f.length, f.note) for f in SECRETS.look(Part(field, "text", text)).found]

    assert found("/tool/input/password", "hunter2 x") == [(0, 9, "Password")]
    assert found("/tool/input/Authorization", "Bearer q1w2e3") == [(7, 6, "Sign-in header")]
    assert found("/tool/input/db~1password", "x") == [(0, 1, "Password")]
    assert found("/tool/input/Cookie", "theme=dark; sid=q1") == [(16, 2, "Session cookie")]
    assert found("/tool/input/password_file", "hunter2") == []
    assert found("/tool/input/text", "hunter2") == []


def test_places_count_code_points():
    [one] = SECRETS.look(Part("/x", "text", "é😀 password=hunter2")).found
    assert (one.start, one.length, one.category, one.severity) == (12, 7, "secret", "high")
    assert "hunter2" not in repr(one)


def test_a_long_list_is_not_complete():
    report = SECRETS.look(Part("/x", "text", "password=hunter2\n" * 1001))
    assert len(report.found) == 1000
    assert not report.complete


HARD = (
    'a', ' ', '=', ':', '-', 'a:b ', '://', '://a:b', 'eyJ-', 'sk-', 'password=', 'password="',
    "password='<a ", 'password=\\"', 'password=a"b ', "password=)", "curl -u ", "curl -u a:b ",
    "-----BEGIN ", "a,b=", "token: x\n", "?sig=", "Cookie:", "value:", "</password>", "token is ",
    "machine a login ", "1", "\\", "\ud800", "=" + " " * 50, "é",
)  # fmt: skip


@pytest.mark.parametrize("part", HARD)
def test_strange_text_does_not_take_long(part):
    text = part * (50_000 // len(part)) + "\npassword=hunter2"
    start = time.perf_counter()
    found = search(text)
    assert time.perf_counter() - start < 5  # it takes well below one second on a quiet machine
    assert found[-1].end <= len(text)


def test_the_formats_name_their_source():
    file = Path(__file__).parents[1] / "src/pharos_server/detect/formats.json"
    for row in json.loads(file.read_text("utf-8")):
        assert row["source"] == "" or re.match(r"https://", row["source"]), row["prefix"]
        # Without a page of the vendor, a match is not called always right.
        assert row["source"] or row["confidence"] < 1, row["prefix"]
