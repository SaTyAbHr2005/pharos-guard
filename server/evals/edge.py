"""Ask the secret check of the edge, which is written in Go.

Run it with: py -3.11 server/evals/edge.py
It changes the shared test cases in random ways, adds program code, and prints how often the
edge and the server give another answer. That number should be 0.
"""

import json
import os
import random
import shutil
import subprocess
import sys
import tempfile
from importlib.util import find_spec
from pathlib import Path
from typing import Any

ROOT = Path(__file__).parents[2]
sys.path.insert(0, str(ROOT / "server/src"))

from pharos_server.detect.secrets import search  # noqa: E402

BITS = [
    "=", ":", " ", "\n", '"', "'", "`", "\\", "-", "password", "token", "${", "}", "(", ")", "is ",
    "curl ", "-u ", "login ", "docker ", "-p", "mysql ", ".", "@", "://", "</", "<", ">", ",", ";",
    "&", "é", "😀", "\t", "key", "value", "API ", "Cookie:", "[SECRET]", "sig", "x" * 40, "0",
]  # fmt: skip


def ask_edge(texts: list[str]) -> list[dict[str, Any]]:
    """Return what the edge finds in each text, and the time it took."""
    go = shutil.which("go")
    if go is None:
        raise SystemExit("go is not on PATH")
    with tempfile.TemporaryDirectory() as folder:
        file = Path(folder) / "texts.json"
        file.write_text(json.dumps(texts, ensure_ascii=False), "utf-8")
        subprocess.run(  # noqa: S603 - a fixed command
            [go, "test", "-count=1", "-run=TestAnswersForTheServer", "./internal/leaks"],
            cwd=ROOT / "guard",
            env={**os.environ, "PHAROS_COMPARE": str(file)},
            check=True,
            timeout=300,
        )
        return json.loads(Path(f"{file}.answers").read_text("utf-8"))


def changed_cases(count: int) -> list[str]:
    """Return the shared cases with random changes."""
    r = random.Random(5)  # noqa: S311 - test data
    file = ROOT / "guard/internal/leaks/testdata/cases.json"
    cases = json.loads(file.read_text("utf-8").replace("¦", ""))
    base = [c["before"] + c["secret"] + c["after"] for c in cases["found"]] + cases["nothing"]
    texts = list(base)
    for _ in range(count):
        text = r.choice(base)[:400]
        for _ in range(r.randint(1, 5)):
            at, how = r.randint(0, len(text)), r.random()
            if how < 0.5:
                text = text[:at] + r.choice(BITS) + text[at:]
            elif how < 0.8:
                text = text[:at] + text[at + r.randint(1, 6) :]
            else:
                text += r.choice(["\n", " ", ""]) + r.choice(base)[:300]
        texts.append(text)
    return texts


def repeated_pieces() -> list[str]:
    """Return texts that could take long, and in which long values are given up."""
    file = ROOT / "guard/internal/leaks/testdata/pieces.json"
    pieces = json.loads(file.read_text("utf-8").replace("¦", ""))
    return [
        first + again * (size // len(again)) + "".join(last)
        for first, again, *last in pieces
        for size in (300, 6_000)
    ]


def program_code() -> list[str]:
    """Return the source of some packages."""
    texts = []
    for package in ("json", "email", "asyncio", "http", "starlette", "pydantic", "sqlglot"):
        spec = find_spec(package)
        for folder in (spec.submodule_search_locations or []) if spec else []:
            files = sorted(Path(folder).rglob("*.py"))
            texts += [path.read_text("utf-8", errors="replace") for path in files]
    return texts


def main() -> int:
    """Compare both and print the count."""
    texts = changed_cases(20_000) + repeated_pieces() + program_code()
    answers = ask_edge(texts)
    other = 0
    for text, answer in zip(texts, answers, strict=True):
        edge = [
            (m["Start"], m["Length"], m["Note"], m["Severity"], m["Confidence"])
            for m in answer["Found"]
        ]
        other += edge != [(s.start, s.end - s.start, *s.kind) for s in search(text)]
    print(f"{len(texts)} texts, {sum(map(len, texts)):,} characters: {other} with another answer")
    return 1 if other else 0


if __name__ == "__main__":
    sys.exit(main())
