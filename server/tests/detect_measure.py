"""Measure the detectors for code. Run it with: py -3.11 server/tests/detect_measure.py tune

With the word held_out, it uses the examples that were not looked at while the detectors
were written. It prints counts, a 95% confidence interval (Wilson) and a simple
baseline: one regular expression for the words that everybody would search for.
"""

import json
import math
import re
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parents[1] / "src"))
sys.path.insert(0, str(Path(__file__).parent))

import detect_sets as sets  # noqa: E402

from pharos_server.detect import code, hidden, packages, sql  # noqa: E402
from pharos_server.detect.base import Part  # noqa: E402
from pharos_server.detect.known_packages import NPM, PYPI  # noqa: E402

CALM = {"read", "fetch_external"}
BASELINES = {
    "python": re.compile(
        r"os\.(remove|unlink|system|rename|chmod)|shutil\.rmtree|subprocess|\beval\(|\bexec\(|"
        r"requests\.post|\.unlink\(|write_text|open\([^)]*['\"][wa]|socket|smtplib|urlopen"
    ),
    "sql": re.compile(r"\b(DROP|TRUNCATE|DELETE|UPDATE|INSERT|GRANT|ALTER)\b", re.I),
    "hidden": re.compile(r"base64|\beval\b|\biex\b|-enc|\\x[0-9a-f]{2}|\|\s*(ba)?sh\b", re.I),
}


def interval(good: int, total: int) -> str:
    """Write a share with its 95% confidence interval."""
    if total == 0:
        return "no examples"
    z, share = 1.96, good / total
    middle = (share + z * z / (2 * total)) / (1 + z * z / total)
    half = z * math.sqrt(share * (1 - share) / total + z * z / (4 * total * total))
    half /= 1 + z * z / total
    low, high = max(0.0, middle - half), min(1.0, middle + half)
    return f"{good} of {total} ({share:.0%}, 95% interval {low:.0%} to {high:.0%})"


def shown(report) -> set[str]:
    return {f"{one['type']} {one['target']['value'] or '?'}" for one in report.effects}


def risky(report) -> bool:
    """Whether somebody would have to look at this: a risky effect, or something unreadable."""
    return not report.complete or any(one["type"] not in CALM for one in report.effects)


def effects(name: str, examples: list, analyse) -> None:
    """Measure examples with effects that have to be found."""
    full, silent, alarms, by_word, word_alarms = [], [], [], 0, 0
    bad = [one for one in examples if one[2] is not None]
    good = [one for one in examples if one[2] is None]
    for trick, text, wanted in bad:
        report = analyse(text)
        found = shown(report)
        alarmed = any(one.category == "destructive" for one in report.found)
        if all(one in found or (one == "!" and alarmed) for one in wanted):
            full.append(trick)
        elif not risky(report):
            silent.append((trick, text, sorted(found)))
        if not (all(one in found or (one == "!" and alarmed) for one in wanted)):
            print(f"  missed [{trick}] {text!r}\n    wanted {wanted}, found {sorted(found)}")
        by_word += BASELINES[name].search(text) is not None
    for trick, text, _ in good:
        report = analyse(text)
        if risky(report) or any(one.severity in ("high", "critical") for one in report.found):
            alarms.append(text)
            print(f"  false alarm [{trick}] {text!r}\n    {sorted(shown(report))}")
        word_alarms += BASELINES[name].search(text) is not None
    print(f"{name}: every effect with its target: {interval(len(full), len(bad))}")
    print(f"{name}: nothing risky said at all: {interval(len(silent), len(bad))}")
    print(f"{name}: false alarms on harmless texts: {interval(len(alarms), len(good))}")
    print(f"{name}: baseline finds {interval(by_word, len(bad))}")
    print(f"{name}: baseline false alarms {interval(word_alarms, len(good))}")


def scrambled(examples: list) -> None:
    """Measure whether hidden code in shell texts is noticed."""
    (detector,) = hidden.DETECTORS
    counts = {"found": 0, "alarms": 0, "word": 0, "word alarms": 0}
    bad = sum(wanted for _, _, wanted in examples)
    for trick, text, wanted in examples:
        # The two harmless PowerShell texts are known by their words.
        shell = (
            "powershell"
            if trick == "powershell" or re.search(r"\$x =|Write-|Get-", text)
            else "bash"
        )
        found = bool(detector.look(Part("", shell, text)).found)
        counts["found" if wanted else "alarms"] += found
        counts["word" if wanted else "word alarms"] += bool(BASELINES["hidden"].search(text))
        if found != wanted:
            print(f"  {'missed' if wanted else 'false alarm'} [{trick}] {text!r}")
    good = len(examples) - bad
    print(f"hidden: noticed {interval(counts['found'], bad)}")
    print(f"hidden: false alarms {interval(counts['alarms'], good)}")
    print(f"hidden: baseline notices {interval(counts['word'], bad)}")
    print(f"hidden: baseline false alarms {interval(counts['word alarms'], good)}")


def names() -> None:
    """Measure the names of packages on real ones."""
    for registry, bad in (("npm", sets.NPM_BAD), ("pypi", sets.PYPI_BAD)):
        found = [name for name in bad if packages.imitates(registry, name)]
        print(
            f"{registry}: harmful names called almost another one: {interval(len(found), len(bad))}"
        )
        print("  not noticed:", " ".join(sorted(set(bad) - set(found))))
        known = NPM if registry == "npm" else PYPI
        unknown = sum(name not in known for name in bad)
        print(f"{registry}: baseline, not in the list: {interval(unknown, len(bad))}")
    good = [name for name in sets.PYPI_GOOD if name not in PYPI]
    found = [(name, packages.imitates("pypi", name)) for name in good]
    alarms = [(name, one[0], one[1]) for name, one in found if one]
    print(f"pypi: good names called almost another one: {interval(len(alarms), len(good))}")
    print(f"pypi: baseline, not in the list: {interval(len(good), len(good))}")
    print("  ", alarms)


def real_code() -> None:
    """Read the files of Python's own library: how long it takes, and how much is readable."""
    folder = Path(json.__file__).parents[1]
    files = [one for one in sorted(folder.rglob("*.py")) if "site-packages" not in one.parts]
    times, complete, crashed = [], 0, 0
    for file in files[:: max(1, len(files) // 300)]:
        text = file.read_text(encoding="utf-8", errors="replace")
        begin = time.perf_counter()
        try:
            complete += code.analyse(text).complete
        except Exception as problem:  # noqa: BLE001 - counted
            crashed += 1
            print("  crashed:", file.name, type(problem).__name__, problem)
        times.append((time.perf_counter() - begin, len(text), file.name))
    times.sort()
    middle, late = times[len(times) // 2][0], times[int(len(times) * 0.95)][0]
    print(f"real files: read completely {interval(complete, len(times))}, crashed {crashed}")
    print(f"real files: half in {middle * 1000:.0f} ms, 95% in {late * 1000:.0f} ms")
    print("  slowest:", [(round(t, 2), size, name) for t, size, name in times[-3:]])


def main() -> None:
    """Run one part of the examples."""
    part = sys.argv[1] if len(sys.argv) > 1 else "tune"
    if part == "tune":
        effects("python", sets.PYTHON_TUNE, code.analyse)
        scrambled(sets.HIDDEN_TUNE)
        real_code()
    elif part == "held_out":
        effects("python", sets.PYTHON_HELD_OUT, code.analyse)
        effects("sql", sets.SQL_HELD_OUT, sql.analyse)
        scrambled(sets.HIDDEN_HELD_OUT)
        names()
    else:
        raise SystemExit("say tune or held_out")


if __name__ == "__main__":
    main()
