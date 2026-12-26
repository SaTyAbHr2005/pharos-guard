"""Check formatting, linting and tests for every part of Pharos that exists.

Run it with: py -3.11 scripts/check.py
It uses the standard library only. A missing tool is a failure, never a skip.
"""

import os
import shutil
import subprocess
import sys
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
TIME_LIMIT = 900  # seconds for one step. The Windows machines of GitHub need up to 600


def steps() -> list[tuple[str, list[str], Path]]:
    """List the name, command and folder of every step."""
    python = sys.executable
    found = [
        ("python format", [python, "-m", "ruff", "format", "--check", "."], ROOT),
        ("python lint", [python, "-m", "ruff", "check", "."], ROOT),
    ]
    if (ROOT / "guard/go.mod").exists():
        guard = ROOT / "guard"
        found += [
            ("go format", ["gofmt", "-l", "."], guard),
            ("go vet", ["go", "vet", "-tags=official,real", "./..."], guard),
            ("go test", ["go", "test", "./..."], guard),
            # This one needs Cedar's own tool. Get it with scripts/get_cedar.py
            (
                "cedar comparison",
                ["go", "test", "-tags=official", "-run=Official", "./internal/decision"],
                guard,
            ),
        ]
    if (ROOT / "server/pyproject.toml").exists():
        found.append(("server test", [python, "-m", "pytest", "-q", "server/tests"], ROOT))
    if (ROOT / "sdk/python/pyproject.toml").exists():
        kit, test = ROOT / "sdk/python", [python, "-m", "pytest", "-q", "-p", "no:cacheprovider"]
        agents = "tests/test_langchain.py"
        found += [
            ("python kit test", [*test, "tests", f"--ignore={agents}"], kit),
            ("langchain test", [*test, agents], kit),
        ]
    if (ROOT / "testbed/pyproject.toml").exists():
        test = [python, "-m", "pytest", "-q", "-p", "no:cacheprovider", "tests"]
        found.append(("testbed test", test, ROOT / "testbed"))
    if (ROOT / "dashboard/package.json").exists():
        dashboard = ROOT / "dashboard"
        found += [
            ("dashboard lint", ["npm", "run", "lint"], dashboard),
            ("dashboard types", ["npm", "run", "types"], dashboard),
            ("dashboard test", ["npm", "test"], dashboard),
        ]
    return found


def run(step: tuple[str, list[str], Path]) -> tuple[str, bool, str, float]:
    """Run one step and return its name, result, output and time."""
    name, command, folder = step
    start = time.monotonic()
    program = shutil.which(command[0])
    if program is None:
        return name, False, f"{command[0]} is not installed or not on PATH", 0.0
    try:
        done = subprocess.run(  # noqa: S603 - fixed commands, no shell
            [program, *command[1:]],
            cwd=folder,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=TIME_LIMIT,
        )
    except subprocess.TimeoutExpired:
        return name, False, f"stopped after {TIME_LIMIT} seconds", time.monotonic() - start
    ok = done.returncode == 0
    if name == "go format":  # gofmt lists badly formatted files but still exits with 0
        ok = ok and not done.stdout.strip()
    return name, ok, done.stdout.strip(), time.monotonic() - start


def main() -> int:
    """Run the steps at the same time and report each one."""
    sys.stdout.reconfigure(errors="replace")  # a Windows console cannot show every sign
    with ThreadPoolExecutor(max_workers=min(4, os.cpu_count() or 1)) as pool:
        results = list(pool.map(run, steps()))
    for name, ok, output, seconds in results:
        print(f"{'ok    ' if ok else 'FAILED'} {name} ({seconds:.1f}s)")
        if not ok and output:
            print(output)
    failed = [name for name, ok, _, _ in results if not ok]
    print(f"\n{len(failed)} of {len(results)} failed" if failed else f"\nAll {len(results)} passed")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
