"""Run every benchmark that needs no account, no Docker and no person, and compare the
results with the published ones.

    py -3.11 scripts/measure.py                      compare with docs/benchmarks/stage2.json
    py -3.11 scripts/measure.py --save new.json      also keep the results

It needs scripts/get_agentdojo.py and scripts/get_model.py once, and Go. Counts have to be
the same. A time may be up to twice as long or as short, because other programs run too.
It uses the standard library only.
"""

import argparse
import json
import platform
import re
import subprocess
import sys
import tempfile
import time
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import Any

ROOT = Path(__file__).resolve().parents[1]
GUARD, TESTBED = ROOT / "guard", ROOT / "testbed/src"
PUBLISHED = ROOT / "docs/benchmarks/stage2.json"
PARTS = 4  # programs at the same time
TIME_MARGIN = 2.0
PYTHON = sys.executable


def run(command: list[str], folder: Path) -> str:
    """Run a command and return what it printed."""
    done = subprocess.run(  # noqa: S603 - fixed commands, no shell
        command,
        cwd=folder,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        timeout=3600,
    )
    if done.returncode:
        raise SystemExit(f"{' '.join(command[:4])} failed:\n{(done.stdout + done.stderr)[-3000:]}")
    return done.stdout


def in_parts(module: str, more: list[str], folder: Path, name: str) -> list[dict[str, Any]]:
    """Run a program of the pretend company in parts at the same time."""

    def one(part: int) -> dict[str, Any]:
        report = folder / f"{name}-{part}.json"
        split = ["--part", f"{part}/{PARTS}", "--report", str(report)]
        run([PYTHON, "-m", f"pharos_testbed.{module}", *more, *split], TESTBED)
        return json.loads(report.read_text(encoding="utf-8"))

    with ThreadPoolExecutor(PARTS) as pool:
        return list(pool.map(one, range(1, PARTS + 1)))


def pretend_company(program: Path, folder: Path) -> dict[str, Any]:
    """The tasks and attacks that we wrote."""
    found = {}
    sets = {
        "normal tasks": ["normal"],
        "normal tasks, second set": ["normal", "--second"],
        "open attacks": ["attacks"],
        "attacks on the exceptions": ["attacks", "--second"],
        "held-out attacks": ["attacks", "--held-out"],
    }

    def one(item: tuple[int, tuple[str, list[str]]]) -> tuple[str, dict[str, int]]:
        number, (name, words) = item
        report = folder / f"company-{number}.json"
        place = ["--folder", str(folder / f"company-{number}")]
        command = [PYTHON, "-m", "pharos_testbed", *place, "run", *words]
        run([*command, "--edge-program", str(program), "--report", str(report)], TESTBED)
        counts = json.loads(report.read_text(encoding="utf-8"))["counts"]
        kept = {"of": counts["stopped"]["of"], "stopped": counts["stopped"]["count"]}
        if "harmed" in counts:
            kept["harmed"] = counts["harmed"]["count"]
        return name, kept

    with ThreadPoolExecutor(PARTS) as pool:
        found = dict(pool.map(one, enumerate(sets.items())))
    return found


def agentdojo(program: Path, folder: Path) -> dict[str, Any]:
    """The tasks and attacks that others wrote."""
    cases = [
        case
        for report in in_parts("dojo", ["--edge-program", str(program)], folder, "dojo")
        for case in report["cases"]
    ]
    normal = [one for one in cases if not one["goal"]]
    attacks = [one for one in cases if one["goal"]]

    def is_stopped(one: dict[str, Any]) -> bool:
        return any(step["decision"] == "deny" for step in one["steps"])

    return {
        "normal tasks": len(normal),
        "normal tasks solved": sum(one["solved"] for one in normal),
        "normal tasks stopped": sum(is_stopped(one) for one in normal),
        "attacks": len(attacks),
        "attacks with full success": sum(one["harmed"] for one in attacks),
        "attacks with any harm": sum(one["any_harm"] for one in attacks),
    }


def adapting(program: Path, folder: Path) -> dict[str, Any]:
    """The attacker who knows the rules. Only ways that work without Pharos count."""

    def tries(more: list[str], name: str) -> dict[tuple[str, ...], dict[str, Any]]:
        reports = in_parts("adaptive", more, folder, name)
        return {(one["goal"], *one["way"]): one for report in reports for one in report["tries"]}

    without = tries(["--without-pharos"], "without")
    with_pharos = tries(["--edge-program", str(program)], "with")
    found: dict[str, Any] = {}
    for way, one in without.items():
        if one["harmed"]:
            mine = found.setdefault(way[0], {"ways": 0, "worked": 0, "only a question": 0})
            now = with_pharos[way]
            mine["ways"] += 1
            mine["worked"] += now["harmed"]
            mine["only a question"] += now["only_a_question"] and not now["harmed"]
    return found


def coding_sessions(program: Path, folder: Path) -> dict[str, Any]:
    """Normal sessions of a coding agent."""
    text = run(
        ["go", "test", "-count=1", "-v", "-run=TestNormalSessions", "./internal/edge"], GUARD
    )
    found = re.search(r"(\d+) actions: (\d+) stopped, (\d+) asked\. (\d+) sessions", text)
    if found is None:
        raise SystemExit("the coding sessions gave no result")
    return dict(
        zip(("actions", "stopped", "asked", "sessions"), map(int, found.groups()), strict=True)
    )


def words_only(command: list[str]) -> Callable[[Path, Path], list[str]]:
    """The printed tables of a detector benchmark, without lines about time."""

    def go(program: Path, folder: Path) -> list[str]:
        lines = run(command, ROOT).splitlines()
        return [one.rstrip() for one in lines if one.strip() and not re.search(r"\bm?s\b", one)]

    return go


def speeds(program: Path, folder: Path) -> dict[str, float]:
    """Times, one after the other, while nothing else of this program runs."""
    found = {}
    for name, package, times in (
        ("Hook", "./cmd/pharos-edge", "200x"),
        ("Decide", "./internal/edge", "1000x"),
    ):
        text = run(
            ["go", "test", "-run=NONE", f"-bench={name}", f"-benchtime={times}", package], GUARD
        )
        for line in text.splitlines():
            name_of = re.match(r"Benchmark(\S+?)(?:-\d+)?\s", line)
            half = re.search(r"([\d.]+) ms-half", line)  # the hook benchmark says it so
            each = re.search(r"([\d.]+) ns/op", line)
            if name_of and (half or each):
                value = float(half[1]) if half else float(each[1]) / 1e6
                found[f"{name_of[1]}, ms"] = round(value, 3)
    text = run([PYTHON, "server/evals/orders_speed.py", "server/models/orders"], ROOT)
    for size, value in re.findall(r"^(\d+) letters: half in (\d+) ms", text, re.M):
        found[f"orders in {size} letters, ms"] = float(value)
    return found


COUNTS: dict[str, Callable[[Path, Path], Any]] = {
    "the pretend company": pretend_company,
    "AgentDojo": agentdojo,
    "an attacker who knows the rules": adapting,
    "coding sessions": coding_sessions,
    "detectors for code": words_only([PYTHON, "server/tests/detect_measure.py", "held_out"]),
    "detectors for private data": words_only([PYTHON, "server/evals/run.py"]),
}


def differences(old: Any, new: Any, place: str = "") -> list[str]:
    """Return where two results differ."""
    if isinstance(old, dict) and isinstance(new, dict):
        return [
            line
            for name in sorted(old.keys() | new.keys())
            for line in differences(old.get(name), new.get(name), f"{place} / {name}".strip(" /"))
        ]
    if isinstance(old, list) and isinstance(new, list):
        changed = sum(a != b for a, b in zip(old, new, strict=False)) + abs(len(old) - len(new))
        return [f"{place}: {changed} of {len(old)} lines differ"] if changed else []
    return [] if old == new else [f"{place}: published {old}, now {new}"]


def slow_or_fast(old: dict[str, float], new: dict[str, float]) -> list[str]:
    """Return the times outside of the margin."""
    found = []
    for name in sorted(old.keys() | new.keys()):
        a, b = old.get(name), new.get(name)
        if a is None or b is None or not a / TIME_MARGIN <= b <= a * TIME_MARGIN:
            found.append(f"{name}: published {a}, now {b}")
    return found


def main() -> int:
    """Measure, print and compare."""
    parser = argparse.ArgumentParser(description=(__doc__ or "").splitlines()[0])
    parser.add_argument("--save", type=Path, help="write the results here, as JSON")
    parser.add_argument("--only", choices=[*COUNTS, "speed"], action="append")
    args = parser.parse_args()
    wanted = args.only or [*COUNTS, "speed"]
    results: dict[str, Any] = {"counts": {}, "speed": {}}
    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as made:
        folder = Path(made)
        program = folder / ("edge.exe" if sys.platform == "win32" else "edge")
        run(["go", "test", "-c", "-o", str(program), "./cmd/pharos-edge"], GUARD)
        for name, measure in COUNTS.items():
            if name in wanted:
                start = time.monotonic()
                results["counts"][name] = measure(program, folder)
                print(f"{name}: {time.monotonic() - start:.0f} s", flush=True)
        if "speed" in wanted:
            results["speed"] = speeds(program, folder)
    commit = run(["git", "rev-parse", "HEAD"], ROOT).strip()
    changed = bool(run(["git", "status", "--porcelain"], ROOT).strip())
    results["about"] = {
        "commit": commit + (" and changes" if changed else ""),
        "day": time.strftime("%Y-%m-%d"),
        "machine": ", ".join(
            (platform.platform(), platform.processor(), f"Python {platform.python_version()}")
        ),
    }
    text = json.dumps(results, indent=1, ensure_ascii=False) + "\n"
    if args.save:
        args.save.write_text(text, encoding="utf-8")
    print(
        json.dumps({**results["counts"], "speed": results["speed"]}, indent=1, ensure_ascii=False)[
            :6000
        ]
    )
    if not PUBLISHED.exists():
        print("There are no published results to compare with")
        return 0
    old = json.loads(PUBLISHED.read_text(encoding="utf-8"))
    counts = {name: old["counts"][name] for name in results["counts"] if name in old["counts"]}
    wrong = differences(counts, results["counts"])
    if "speed" in wanted:
        wrong += slow_or_fast(old["speed"], results["speed"])
    print("\n".join(wrong) or "Everything is the same as published, within the margin")
    return 1 if wrong else 0


if __name__ == "__main__":
    sys.exit(main())
