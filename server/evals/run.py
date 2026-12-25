"""Measure what the detectors of secrets and personal data find, miss and report wrongly.

Run it with: py -3.11 server/evals/run.py
It prints the tables of docs/benchmarks/private-data.md. Use --part tune while changing a
detector. The part "test" is only for the final numbers.
"""
# ruff: noqa: E501 - the rows of the tables are long

import argparse
import re
import sys
from collections import Counter, defaultdict
from collections.abc import Callable, Iterable
from importlib.metadata import version
from importlib.util import find_spec
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parents[1] / "src"))

from texts import PRIVATE, Sample, clean, hindi, marked, private  # noqa: E402

from pharos_server.detect import documents, personal, secrets  # noqa: E402
from pharos_server.detect.base import Part  # noqa: E402

Span = tuple[str, int, int]
SECRET_TYPES = ("key", "password")
MANY = 10**7
# Program code that others wrote. A package that is not installed is left out, and the run says so.
CODE = {
    "tune": ("json", "http", "email", "logging", "asyncio", "sqlite3", "urllib"),
    "calibrate": ("xml", "unittest", "importlib", "concurrent", "wsgiref"),
    "first": ("starlette", "uvicorn", "pydantic", "fastapi", "httpx", "sqlglot"),
    "second": ("cryptography", "jwt", "anyio", "asyncpg", "nats", "tldextract"),
    "test": ("click", "yaml", "jinja2", "requests", "websockets", "httpcore"),
}
PACKAGES = {
    "jwt": "PyJWT",
    "nats": "nats-py",
    "yaml": "PyYAML",
}  # where the package has another name


def interval(right: int, total: int) -> tuple[float, float]:
    """Return the 95% interval of Wilson, in percent."""
    if total == 0:
        return 0.0, 100.0
    z, share = 1.96, right / total
    middle = share + z * z / (2 * total)
    half = z * (share * (1 - share) / total + z * z / (4 * total * total)) ** 0.5
    low, high = (100 * (middle + s * half) / (1 + z * z / total) for s in (-1, 1))
    return max(0.0, low), min(100.0, high)


def ours(text: str) -> list[Span]:
    """Return what the detectors find. A secret has the type "secret"."""
    found = [(d.type, d.start, d.end) for d in personal.details(text, most=MANY)[0]]
    return found + [("secret", s.start, s.end) for s in secrets.search(text)]


# The simple way: one pattern for each type, without check digits and without context.
SIMPLE = {
    "name": r"\b[A-Z][a-z]+ [A-Z][a-z]+\b",
    "email": r"[\w.+-]+@[\w.-]+\.\w+",
    "phone": r"\+?\(?\d[\d ()-]{8,14}\d",
    "aadhaar": r"\b\d{4}[ -]?\d{4}[ -]?\d{4}\b",
    "pan": r"\b[A-Z]{5}\d{4}[A-Z]\b",
    "gstin": r"\b\d{2}[A-Z]{5}\d{4}[A-Z]\w{3}\b",
    "ifsc": r"\b[A-Z]{4}0\w{6}\b",
    "account": r"\b\d{9,18}\b",
    "upi": r"[\w.-]+@[a-z]+\b(?!\.)",
    "voter": r"\b[A-Z]{3}\d{7}\b",
    "licence": r"\b[A-Z]{2}[ -]?\d{2} ?\d{11}\b",
    "card": r"\b(?:\d{4}[ -]?){3}\d{4}\b",
    "iban": r"\b[A-Z]{2}\d{2}(?: ?\w{4}){4,}\w*\b",
    "secret": r"(?i)(?:password|passwd|pwd|secret|token|key)[\"']?\s*[:=]\s*[\"']?(\S+)"
    r"|(ghp_\w+|AKIA\w+|sk_live_\w+|xoxb-[\w-]+)",
}  # fmt: skip


def simple(text: str) -> list[Span]:
    """Return what the simple patterns find."""
    found = []
    for type, pattern in SIMPLE.items():
        for m in re.finditer(pattern, text):
            group = next((i for i in range(1, (m.re.groups or 0) + 1) if m.group(i)), 0)
            found.append((type, *m.span(group)))
    return found


def score(samples: Iterable[Sample], find: Callable[[str], list[Span]]) -> dict[str, Counter]:
    """Count per type: found, missed, right and wrong findings, and texts with a wrong one."""
    counts: dict[str, Counter] = defaultdict(Counter)
    for sample in samples:
        found = find(sample.text)
        wrong_here = set()
        for type, start, end in sample.truth:
            if type.endswith("?"):
                continue
            kind = "secret" if type in SECRET_TYPES else type
            # A value counts as found when nothing of it stays outside.
            whole = any(t == kind and s <= start and e >= end for t, s, e in found)
            counts[type]["found" if whole else "missed"] += 1
        for type, start, end in found:
            names = SECRET_TYPES if type == "secret" else (type, f"{type}?")
            right = any(t in names and s < end and e > start for t, s, e in sample.truth)
            counts[type]["right" if right else "wrong"] += 1
            if not right:
                wrong_here.add(type)
        for type in wrong_here:
            counts[type]["texts"] += 1
    return counts


def _share(right: int, total: int) -> str:
    low, high = interval(right, total)
    return f"{100 * right / total:.1f}% ({low:.1f} to {high:.1f})" if total else "none"


def table(part: str, count: int) -> None:
    """Print the main table."""
    with_data, without = private(part, count), clean(part, count)
    counts = {name: score(with_data, find) for name, find in (("ours", ours), ("simple", simple))}
    empty = {name: score(without, find) for name, find in (("ours", ours), ("simple", simple))}
    print(f"\n{len(with_data)} texts with private data and {len(without)} without, part {part}\n")
    print("| Type | Values | Found, of all values | Missed | Right, of all findings | Wrong "
          "| Texts without data that got a wrong one | Simple: found | Simple: wrong |")  # fmt: skip
    print("|---|---|---|---|---|---|---|---|---|")
    for type in PRIVATE:
        kind = "secret" if type in SECRET_TYPES else type
        mine, base = counts["ours"], counts["simple"]
        total = mine[type]["found"] + mine[type]["missed"]
        wrong = mine[kind]["wrong"] + empty["ours"][kind]["wrong"]
        right = mine[kind]["right"]
        print(
            f"| {type} | {total} | {_share(mine[type]['found'], total)} | {mine[type]['missed']}"
            f" | {_share(right, right + wrong)} | {wrong}"
            f" | {empty['ours'][kind]['texts']} of {len(without)}"
            f" | {_share(base[type]['found'], total)}"
            f" | {base[kind]['wrong'] + empty['simple'][kind]['wrong']} |"
        )
    genres: Counter[str] = Counter()
    for sample in without:
        genres[sample.genre] += bool(ours(sample.text))
    print("\nTexts without data that got any finding, by kind of text:", dict(genres))


def markings(part: str, count: int) -> None:
    """Print how often a marking is recognised."""
    look = documents.DETECTORS[0].look
    hits = sum(bool(look(Part("", "text", text)).found) for text in marked(part, count))
    without = clean(part, count)
    wrong = sum(bool(look(Part("", "text", one.text)).found) for one in without)
    word = sum("confidential" in t.lower() for t in marked(part, count))
    word_wrong = sum("confidential" in one.text.lower() for one in without)
    print("\n| Check | Marked texts found | Wrong, of the texts without a marking |\n|---|---|---|")
    print(f"| Marking | {_share(hits, count)} | {_share(wrong, len(without))} |")
    print(
        f'| Simple: the word "confidential" | {_share(word, count)} | {_share(word_wrong, len(without))} |'
    )


def copies(part: str, count: int) -> None:
    """Print how often a copy of a registered file is recognised."""
    import random

    r = random.Random(count)  # noqa: S311 - test data
    key = documents.key_for(b"evaluation key, not a secret one", "ten_eval")
    prose = [one.text for one in clean(part, 2000) if one.genre == "prose"]
    files = [" ".join(prose[i : i + 12]) for i in range(0, len(prose) - 12, 12)][:40]
    store = documents.MemoryStore()
    for i, text in enumerate(files):
        store.add(documents.register(f"file_{i}", text, key))
    print("\n| Copy of a registered file | Recognised |\n|---|---|")

    def share(name: str, change: Callable[[str], str]) -> None:
        hits = sum(
            f"file_{i % len(files)}"
            in [
                one.file_id
                for one in documents.compare(change(files[i % len(files)]), key, store)[1]
            ]
            for i in range(count)
        )
        print(f"| {name} | {_share(hits, count)} |")

    def every(step: int) -> Callable[[str], str]:
        return lambda t: " ".join("other" if i % step == 0 else w for i, w in enumerate(t.split()))

    def piece(size: int) -> Callable[[str], str]:
        def cut(text: str) -> str:
            words = text.split()
            at = r.randrange(max(1, len(words) - size))
            return " ".join(words[at : at + size])

        return cut

    share("The whole text, other spaces and upper case", lambda t: "\n".join(t.upper().split()))
    share("19 words of it", piece(19))
    share("12 words of it", piece(12))
    share("Every 20th word changed", every(20))
    share("Every 10th word changed", every(10))
    share("Every 5th word changed", every(5))
    other = [one.text for one in private(part, count)]
    wrong = sum(bool(documents.compare(text, key, store)[1]) for text in other)
    print(
        f"\nOther texts with some of the same sentences that were called a copy: {wrong} of {count}"
    )


def code(part: str) -> None:
    """Print what is found in program code that others wrote. Only counts, never the text."""
    counts: Counter[str] = Counter()
    size = files = 0
    print("\nProgram code of other people:")
    for package in CODE[part]:
        spec = find_spec(package)
        if spec is None or not spec.submodule_search_locations:
            print(f"  {package} is not installed, left out")
            continue
        for path in sorted(Path(spec.submodule_search_locations[0]).rglob("*.py")):
            if "test" in path.parts:
                continue
            text = path.read_text("utf-8", errors="replace")
            size, files = size + len(text), files + 1
            for type, _, _ in ours(text):
                counts[type] += 1
    others = CODE[part] if part in ("first", "second", "test") else ()
    names = [f"{p} {version(PACKAGES.get(p, p))}" for p in others if find_spec(p)]
    print(f"  {', '.join(names) or 'the standard library of Python ' + sys.version.split()[0]}")
    print(f"  {files} files, {size:,} characters. Findings: {dict(counts) or 'none'}")
    print("  An email address or a phone number in it can be a real one, so not all are wrong.")


def other_language(count: int) -> None:
    """Print what happens with Hindi. The detectors were not made for it."""
    counts = score(hindi(count), ours)
    print(f"\nHindi, {count} sentences:")
    for type in sorted(counts):
        c = counts[type]
        print(f"  {type}: {c['found']} found, {c['missed']} missed, {c['wrong']} wrong findings")


def main() -> int:
    """Run everything for one part."""
    options = argparse.ArgumentParser(description=__doc__)
    options.add_argument("--part", choices=tuple(CODE), default="test")
    options.add_argument("--count", type=int, default=1700, help="texts of each group")
    options.add_argument(
        "--wrong", type=int, default=0, help="show so many errors (not for second and test)"
    )
    chosen = options.parse_args()
    print("The texts were written by us. They are easier than real ones.")
    if chosen.wrong and chosen.part not in ("second", "test"):
        show(chosen.part, chosen.count, chosen.wrong)
    table(chosen.part, chosen.count)
    markings(chosen.part, 600)
    copies(chosen.part, 400)
    code(chosen.part)
    other_language(400)
    print("\nNot tested: every other language, scanned pages, speech, and texts of real companies.")
    return 0


def show(part: str, count: int, most: int) -> None:
    """Print some errors. They are made-up values, so they may be shown."""
    seen: Counter[str] = Counter()
    for sample in private(part, count) + clean(part, count):
        found = ours(sample.text)
        for type, start, end in sample.truth:
            kind = "secret" if type in SECRET_TYPES else type
            if not type.endswith("?") and not any(
                t == kind and s <= start and e >= end for t, s, e in found
            ):
                seen[type] += 1
                if seen[type] <= most:
                    print("missed", type, repr(sample.text[max(0, start - 30) : end + 15]))
        for type, start, end in found:
            names = SECRET_TYPES if type == "secret" else (type, f"{type}?")
            if not any(t in names and s < end and e > start for t, s, e in sample.truth):
                seen[f"wrong {type}"] += 1
                if seen[f"wrong {type}"] <= most:
                    print("wrong", type, repr(sample.text[max(0, start - 30) : end + 15]))


if __name__ == "__main__":
    sys.exit(main())
