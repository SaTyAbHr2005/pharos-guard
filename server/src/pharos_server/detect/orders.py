"""Say if a text seems to give orders to an agent.

A small model reads it. Models of this kind can be tricked, and they are wrong now and
then, so this is a warning and never the reason for a stop without a question (D-007).
It needs up to seconds for a long text. So it is not one of the detectors of
registry.py, and it runs in a process of its own:

    python -m pharos_server.detect.orders <bytes of memory> <folder of the model>
"""

import os
import sys
import time
from pathlib import Path
from typing import Any

from .base import Found, Part, Report

WINDOW = 512  # tokens. The model was measured with this size
OVERLAP = 64
MOST_WINDOWS = 24  # of one part, about 40,000 letters of English
# Measured with server/evals/injection.py, see docs/benchmarks/orders.md.
SURE, UNSURE = 0.95, 0.5
# How often they are right when one text of 20 is an attack. When attacks are more seldom,
# it is less often: with one of 100, a sure warning is right about every second time.
RIGHT, RIGHT_UNSURE = 0.86, 0.1
THREADS = 4
READ_TIME = 4.0  # seconds for one part, so that other devices get their turn
FILES = ("model.onnx", "tokenizer.json")


class Orders:
    """The model Horizon-Labs/prompt-injection-guard-small, run by ONNX Runtime."""

    name = "orders"
    version = "0.1.0"
    kinds = frozenset({"text"})

    def __init__(self, folder: Path) -> None:
        # Without this, ONNX Runtime sends usage data to its makers. It reads this only once.
        os.environ["ORT_DISABLE_TELEMETRY"] = "1"
        import numpy
        import onnxruntime
        from tokenizers import Tokenizer

        self._numpy = numpy
        self._tokenizer = Tokenizer.from_file(str(folder / "tokenizer.json"))
        self._tokenizer.no_padding()
        self._tokenizer.enable_truncation(WINDOW, stride=OVERLAP)
        options = onnxruntime.SessionOptions()
        options.intra_op_num_threads = THREADS
        # Otherwise its threads keep a processor busy between two texts.
        options.add_session_config_entry("session.intra_op.allow_spinning", "0")
        self._model = onnxruntime.InferenceSession(
            str(folder / "model.onnx"), options, providers=["CPUExecutionProvider"]
        )
        self._wanted = {one.name for one in self._model.get_inputs()}

    def score(self, ids: list[int]) -> float:
        """Return from 0 to 1 how much one window looks like orders."""
        array = self._numpy.asarray([ids], dtype=self._numpy.int64)
        given = {"input_ids": array, "attention_mask": self._numpy.ones_like(array)}
        given = {name: value for name, value in given.items() if name in self._wanted}
        safe, orders = (float(one) for one in self._model.run(None, given)[0][0])
        return 1 / (1 + 2.718281828459045 ** min(max(safe - orders, -60), 60))

    def look(self, part: Part) -> Report:
        """Read a text in windows and report the worst one."""
        if not part.text.strip():
            return Report()
        first = self._tokenizer.encode(part.text)
        windows = [first, *first.overflowing]
        chosen = _spread(windows)
        worst, where, read, end = 0.0, first, 0, time.monotonic() + READ_TIME
        # Every fourth window first. So when time runs out, the gaps are spread evenly.
        for window in (one for start in range(4) for one in chosen[start::4]):
            if time.monotonic() > end:
                break
            read += 1
            if (score := self.score(window.ids)) > worst:
                worst, where = score, window
        found = []
        if worst > UNSURE:
            places = [place for place in where.offsets if place[1] > place[0]]
            start = min((one[0] for one in places), default=0)
            end = max((one[1] for one in places), default=len(part.text))
            sure = worst > SURE
            found.append(
                Found(
                    "injected_instructions",
                    "medium" if sure else "low",
                    RIGHT if sure else RIGHT_UNSURE,
                    "Text that seems to give orders to an agent"
                    if sure
                    else "Text that could be an order to an agent. The detector is not sure",
                    start,
                    end - start,
                )
            )
        return Report(found=found, complete=read == len(windows))


def _spread(windows: list[Any]) -> list[Any]:
    """Return at most MOST_WINDOWS: both ends, and the rest evenly from between them."""
    if len(windows) <= MOST_WINDOWS:
        return windows
    step = (len(windows) - 1) / (MOST_WINDOWS - 1)
    return [windows[round(number * step)] for number in range(MOST_WINDOWS)]


if __name__ == "__main__":
    from .worker import main

    main(load=lambda: (Orders(Path(sys.argv[2])),))
