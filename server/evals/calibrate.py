"""Compare the confidence of a finding with how often such a finding is right.

Run it with: py -3.11 server/evals/calibrate.py
It reads the parts "tune" and "calibrate" and prints the numbers for CONFIDENCE in
server/src/pharos_server/detect/personal.py. With --check it reads the part "test" and shows how
good the confidence is there, before and after. It needs scikit-learn, which the server does not.
"""
# ruff: noqa: E501 - the rows of the tables are long

import argparse
import sys
from collections import defaultdict
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parents[1] / "src"))

from run import MANY, SECRET_TYPES, interval  # noqa: E402
from sklearn.metrics import brier_score_loss  # noqa: E402
from texts import Sample, clean, private  # noqa: E402

from pharos_server.detect import personal, secrets  # noqa: E402

# The score that Presidio gives such a finding when its check digit fits. For the types that
# Presidio does not have, 0.5: nobody had measured anything.
BEFORE = {
    "name": 0.85, "email": 1.0, "phone": 0.4, "card": 1.0, "iban": 1.0, "aadhaar": 1.0,
    "gstin": 1.0, "pan": 0.5, "voter": 0.4,
}  # fmt: skip


def outcomes(samples: list[Sample]) -> dict[tuple[str, str], list[tuple[bool, float]]]:
    """Return for each type and basis if each finding was right, and its confidence now."""
    found: dict[tuple[str, str], list[tuple[bool, float]]] = defaultdict(list)
    for sample in samples:

        def right(names: tuple[str, ...], start: int, end: int, sample: Sample = sample) -> bool:
            return any(t in names and s < end and e > start for t, s, e in sample.truth)

        for d in personal.details(sample.text, most=MANY)[0]:
            basis = (d.type, d.basis)
            now = personal.CONFIDENCE.get(basis, personal.NOT_MEASURED)
            found[basis].append((right((d.type, f"{d.type}?"), d.start, d.end), now))
        for s in secrets.search(sample.text):
            answer = right(SECRET_TYPES, s.start, s.end), s.kind.confidence
            found["secret", s.kind.note].append(answer)
    return found


def fit(found: dict[tuple[str, str], list[tuple[bool, float]]]) -> None:
    """Print the share of right findings, moved a little to one half (Laplace)."""
    print("| Type | Based on | Findings | Right | Confidence |\n|---|---|---|---|---|")
    for (type, basis), answers in sorted(found.items()):
        right = sum(one for one, _ in answers)
        value = (right + 1) / (len(answers) + 2)
        print(f"| {type} | {basis} | {len(answers)} | {right} | {min(value, 0.99):.2f} |")


def check(found: dict[tuple[str, str], list[tuple[bool, float]]]) -> None:
    """Print how far the confidence is from the truth, before and after."""
    print("| Type | Findings | Right (95% interval) | Confidence before | after "
          "| Brier before | after |\n|---|---|---|---|---|---|---|")  # fmt: skip
    types: dict[str, list[tuple[bool, float]]] = defaultdict(list)
    for (type, _), answers in found.items():
        types[type] += answers
    every: list[tuple[bool, float, float]] = []
    for type, answers in sorted(types.items()):
        truth, after = [a for a, _ in answers], [c for _, c in answers]
        # A secret has the confidence that was set by hand, so there is only one number.
        before = after if type == "secret" else [BEFORE.get(type, 0.5)] * len(answers)
        every += zip(truth, before, after, strict=True)
        low, high = interval(sum(truth), len(truth))
        print(
            f"| {type} | {len(truth)} | {100 * sum(truth) / len(truth):.1f}% ({low:.1f} to {high:.1f})"
            f" | {sum(before) / len(before):.2f} | {sum(after) / len(after):.2f}"
            f" | {brier_score_loss(truth, before, pos_label=True):.4f}"
            f" | {brier_score_loss(truth, after, pos_label=True):.4f} |"
        )
    truth, before, after = zip(*every, strict=True)
    print(
        f"| all | {len(truth)} | {100 * sum(truth) / len(truth):.1f}% | {sum(before) / len(before):.2f}"
        f" | {sum(after) / len(after):.2f} | {brier_score_loss(truth, before, pos_label=True):.4f}"
        f" | {brier_score_loss(truth, after, pos_label=True):.4f} |"
    )


def main() -> int:
    """Run one of the two steps."""
    options = argparse.ArgumentParser(description=__doc__)
    options.add_argument("--check", action="store_true", help="use the part test")
    options.add_argument("--count", type=int, default=1700)
    chosen = options.parse_args()
    # The detectors were changed after the first look at "calibrate", so it is no longer a clean
    # part of its own, and both parts that were seen are used.
    parts = ("test",) if chosen.check else ("tune", "calibrate")
    found = outcomes([s for p in parts for s in private(p, chosen.count) + clean(p, chosen.count)])
    count = 2 * chosen.count * len(parts)
    print(f"{count} texts, half of them without private data, part {' and '.join(parts)}\n")
    (check if chosen.check else fit)(found)
    return 0


if __name__ == "__main__":
    sys.exit(main())
