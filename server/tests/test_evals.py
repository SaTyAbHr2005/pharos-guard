"""The texts for the measurements must be right themselves."""

import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).parents[1] / "evals"))

import texts  # noqa: E402


@pytest.mark.parametrize("part", texts.SEEDS)
def test_the_places_of_the_private_data_are_right(part):
    samples = texts.private(part, 60)
    assert samples == texts.private(part, 60)  # the seed is fixed
    for sample in samples:
        assert sample.truth
        last = 0
        for type, start, end in sample.truth:
            assert last <= start < end <= len(sample.text)
            value, last = sample.text[start:end], end
            assert "\n" not in value and value == value.strip()
            assert ("@" in value) == (type in ("email", "upi")) or type == "password"
    assert not any(type != "name?" for one in texts.clean(part, 60) for type, _, _ in one.truth)


def test_no_sentence_is_in_two_parts():
    for group in (texts.WITH, texts.WITHOUT):
        every = [template for part in group.values() for _, template in part]
        assert len(every) == len(set(every))
    for group in (texts.FIRST, texts.LAST):
        names = [name for part in group.values() for name in part.split()]
        assert len(names) == len(set(names))
