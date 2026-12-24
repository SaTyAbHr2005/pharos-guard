"""Markings of confidential documents, and the comparison with registered files."""

import random
import time

import pytest

from pharos_server.detect.base import Part
from pharos_server.detect.documents import (
    DETECTORS,
    MemoryStore,
    compare,
    fingerprints,
    key_for,
    register,
)

[DOCUMENTS] = DETECTORS
KEY = key_for(b"k" * 32, "ten_a")


def marked(text):
    return [
        (text[f.start : f.start + f.length], f.severity)
        for f in DOCUMENTS.look(Part("/x", "text", text)).found
    ]


@pytest.mark.parametrize(
    ("text", "word"),
    [
        ("CONFIDENTIAL\n\nPlan for the spring", "CONFIDENTIAL"),
        ("Plan for the spring\n\nStrictly confidential", "Strictly confidential"),
        ("Brightwell Textiles | Confidential | Page 3 of 9", "Confidential"),
        ("Page 3 - Company Confidential", "Company Confidential"),
        ("**Classification: Restricted**", "Restricted"),
        ("Data classification = secret", "secret"),
        ("<!-- sensitivity: confidential -->", "confidential"),
        ("TLP:RED", "RED"),
        ("> Private and confidential", "Private and confidential"),
        ("This document is strictly confidential and stays here.", "strictly confidential"),
        ("© 2026 Example Ltd. | Not for distribution", "Not for distribution"),
        ("Attorney-Client Privileged", "Attorney-Client Privileged"),
    ],
)
def test_a_marking(text, word):
    assert marked(text) == [(word, "high")]


@pytest.mark.parametrize("text", ["Internal use only", "Example Ltd | For internal use only"])
def test_an_internal_marking(text):
    [(_, severity)] = marked(text)
    assert severity == "medium"


@pytest.mark.parametrize(
    "text",
    [
        "",
        "The talks were confidential, and nobody wrote about them.",
        "Please keep this confidential.",
        "We use a confidential computing service.",
        "## Confidential information\n\nThis chapter explains the term.",
        "kind: Secret",
        "secret",
        "visibility: internal",
        "internal",
        "access: restricted area ahead",
        "This email is confidential and only for the person named above.",
        "The word 'secret' has six letters.",
        "class ConfidentialClient:",
        "import internal",
    ],
)
def test_no_marking(text):
    assert marked(text) == []


def words(seed, count):
    random_words = random.Random(seed)  # noqa: S311 - test data
    return " ".join(f"w{random_words.randrange(5000)}" for _ in range(count))


def test_a_copy_is_recognised():
    store = MemoryStore()
    store.add(register("file_1", words(1, 2000), KEY))
    store.add(register("file_2", words(2, 2000), KEY))

    report, same = compare(words(1, 2000), KEY, store)
    assert [one.file_id for one in same] == ["file_1"]
    assert same[0].of_file == same[0].of_text == 1
    [one] = report.found
    assert (one.category, one.severity, one.start) == ("confidential_data", "high", None)
    assert compare(words(3, 2000), KEY, store)[0].found == []


def test_every_part_of_19_words_is_recognised():
    text = words(1, 500)
    store = MemoryStore()
    store.add(register("file_1", text, KEY))
    parts = text.split()
    for at in range(len(parts) - 19):
        part = "  ".join(parts[at : at + 19]).upper()
        assert compare(f"{words(at + 9, 30)}\n«{part}»\n{words(at + 8, 30)}", KEY, store)[1], at


def test_the_fingerprints_need_the_key():
    text = words(1, 200)
    other = key_for(b"k" * 32, "ten_b")
    assert not fingerprints(text, KEY) & fingerprints(text, other)
    assert not fingerprints(text, KEY) & fingerprints(text, key_for(b"x" * 32, "ten_a"))
    assert all(0 <= one < 1 << 63 for one in fingerprints(text, KEY))
    with pytest.raises(ValueError, match="32 bytes"):
        key_for(b"short", "ten_a")
    with pytest.raises(ValueError, match="32 bytes"):
        fingerprints(text, b"")


def test_what_is_kept_holds_no_text():
    file = register("file_1", "alpha beta gamma delta epsilon zeta eta theta iota kappa " * 20, KEY)
    assert "alpha" not in repr(file)


def test_too_little_and_too_much():
    assert fingerprints("only a few words", KEY) == frozenset()
    assert compare("", KEY, MemoryStore()) == compare("a few words", KEY, MemoryStore())
    with pytest.raises(ValueError, match="too few words"):
        register("file_1", "only a few words", KEY)
    with pytest.raises(ValueError, match="more than"):
        register("file_1", "a " * 3_000_000, KEY)


def test_a_file_can_be_replaced_and_removed():
    store = MemoryStore()
    store.add(register("file_1", words(1, 200), KEY))
    store.add(register("file_1", words(2, 200), KEY))
    assert not compare(words(1, 200), KEY, store)[1]
    assert compare(words(2, 200), KEY, store)[1]
    store.remove("file_1")
    assert not compare(words(2, 200), KEY, store)[1]


@pytest.mark.parametrize("part", ["a", " ", "confidential ", "secret|", "| ", "\n", "-", "#", "( "])
def test_strange_text_does_not_take_long(part):
    text = part * (100_000 // len(part))
    start = time.perf_counter()
    DOCUMENTS.look(Part("/x", "text", text))
    fingerprints(text, KEY)
    assert time.perf_counter() - start < 5
