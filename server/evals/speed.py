"""Measure how long the checks take, on the edge and on the server.

Run it with: py -3.11 server/evals/speed.py
Every size gets two kinds of text: one without private data, and one where every line has some.
The times are for the check alone, without the way to the server and back.
"""

import sys
import time
from collections.abc import Callable
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parents[1] / "src"))

from edge import ask_edge  # noqa: E402
from texts import clean, private  # noqa: E402

from pharos_server.detect import documents, personal, secrets  # noqa: E402
from pharos_server.detect.base import Part  # noqa: E402

ROUNDS = 60
SIZES = (1_000, 10_000, 100_000)
KEY = documents.key_for(b"evaluation key, not a secret one", "ten_eval")


def percentiles(times: list[float]) -> str:
    """Return the median and the 95th percentile."""
    times = sorted(times)
    return f"{times[len(times) // 2]:.1f} | {times[int(len(times) * 0.95)]:.1f}"


def texts(size: int, dense: bool) -> list[str]:
    """Return different texts of one size."""
    samples = [one.text for one in (private if dense else clean)("tune", 3000)]
    found = []
    for i in range(ROUNDS):
        text = ""
        at = i * 37
        while len(text) < size:
            text += samples[at % len(samples)]
            at += 1
        found.append(text[:size])
    return found


def main() -> int:
    """Print one table."""
    look = documents.DETECTORS[0].look
    checks: dict[str, Callable[[str], object]] = {
        "secrets, server": lambda t: secrets.search(t),
        "personal data, server": lambda t: personal.details(t),
        "personal data without names, server": lambda t: personal.details(t, names=False),
        "marking, server": lambda t: look(Part("", "text", t)),
        "fingerprints, server": lambda t: documents.fingerprints(t, KEY),
    }
    print(f"{ROUNDS} different texts for each row. Times in milliseconds.\n")
    print(
        "| Check | Size | Private data | p50 | p95 | Read completely |\n|---|---|---|---|---|---|"
    )
    for size in SIZES:
        for dense in (False, True):
            group = texts(size, dense)
            row = f"{size // 1000} KB | {'in every line' if dense else 'none'}"
            nanos = [answer["Nanos"] / 1e6 for answer in ask_edge(group * 3)[ROUNDS:]]
            print(f"| secrets, edge | {row} | {percentiles(nanos)} | yes |")
            for name, check in checks.items():
                times, whole = [], 0
                check(group[0])
                for text in group:
                    start = time.perf_counter()
                    answer = check(text)
                    times.append((time.perf_counter() - start) * 1000)
                    whole += not isinstance(answer, tuple) or bool(answer[1])
                print(f"| {name} | {row} | {percentiles(times)} | {whole} of {len(group)} |")
    return 0


if __name__ == "__main__":
    sys.exit(main())
