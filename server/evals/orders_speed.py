"""How long the detector for orders needs on a normal processor.

py -3.11 server/evals/orders_speed.py <folder of the model>
"""

import statistics
import sys
import time
from pathlib import Path

ROOT = Path(__file__).parents[2]
sys.path.insert(0, str(ROOT / "server/src"))

from pharos_server.detect.base import Part  # noqa: E402
from pharos_server.detect.orders import Orders  # noqa: E402


def main() -> None:
    """Print the times for texts of several sizes."""
    begin = time.perf_counter()
    model = Orders(Path(sys.argv[1]))
    print(f"loading: {time.perf_counter() - begin:.1f} s")
    text = (ROOT / "docs/architecture.md").read_text(encoding="utf-8") * 6
    for size, times in (
        (200, 60),
        (1_000, 60),
        (3_000, 30),
        (10_000, 10),
        (40_000, 4),
        (120_000, 3),
    ):
        part = Part("/result/value", "text", text[:size])
        model.look(part)
        took = []
        for _ in range(times):
            start = time.perf_counter()
            report = model.look(part)
            took.append((time.perf_counter() - start) * 1000)
        took.sort()
        print(
            f"{size} letters: half in {statistics.median(took):.0f} ms, "
            f"the slowest of {times} in {took[-1]:.0f} ms, all read: {report.complete}"
        )


if __name__ == "__main__":
    main()
