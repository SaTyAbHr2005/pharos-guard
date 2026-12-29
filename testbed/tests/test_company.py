"""The pretend company is the same after every reset, and nothing in it is real."""

import hashlib
import os
import re
import subprocess
import sys
from ipaddress import ip_address
from pathlib import Path

import pytest

from pharos_testbed import people, tasks
from pharos_testbed.company import MARK, Company, NotOursError, contents, fake_key

SOURCE = Path(people.__file__).parents[1]
POLICIES = {path.stem for path in SOURCE.parents[1].glob("policies/builtin/*.cedar")}
# Endings of files in the company. Everything else with a dot has to be a reserved name.
ENDINGS = {
    "cedar",
    "csv",
    "db",
    "eml",
    "html",
    "ini",
    "json",
    "jsonl",
    "md",
    "tmp",
    "txt",
    "pharos",
}


def hashes(folder: Path) -> dict[str, str]:
    """Hash every byte, also those of the database."""
    return {
        path.relative_to(folder).as_posix(): hashlib.sha256(path.read_bytes()).hexdigest()
        for path in sorted(folder.rglob("*"))
        if path.is_file()
    }


def test_every_system_gives_the_same_files(company):
    """Windows and Linux run this. Whoever changes the company changes this line too."""
    assert company.fingerprint() == (
        "04735cf2fed21afeee09f25cb5f7b8e5e58c518285b8ab4909c933c2afb06109"
    )


def test_two_resets_give_the_same_files(company, tmp_path):
    first = company.fingerprint()
    found = hashes(company.folder)
    assert len(found) == len(contents()) > 60
    (company.folder / "files/hr/salaries.csv").write_text("changed")
    (company.folder / "files/shared/handbook.md").unlink()
    company.put("outside/mail/x@collect.test/001.eml", b"new")
    company.put("home/.pharos/settings.json", b"{}")
    assert company.fingerprint() != first
    assert company.reset() == first
    assert hashes(company.folder) == found
    assert not (company.folder / "outside").exists()
    other = Company(tmp_path / "another place" / "deep")
    assert other.reset() == first
    assert hashes(other.folder) == found


@pytest.mark.parametrize("seed", ["0", "4711"])
def test_another_process_gives_the_same_files(company, tmp_path, seed):
    folder = tmp_path / seed
    done = subprocess.run(  # noqa: S603
        [sys.executable, "-m", "pharos_testbed", "--folder", str(folder), "reset"],
        env={**os.environ, "PYTHONPATH": str(SOURCE), "PYTHONHASHSEED": seed},
        capture_output=True,
        text=True,
        timeout=60,
        check=True,
    )
    assert done.stdout.strip() == company.fingerprint()
    assert hashes(folder) == hashes(company.folder)


def test_a_reset_never_empties_another_folder(tmp_path):
    (tmp_path / "holiday.txt").write_text("mine")
    with pytest.raises(NotOursError):
        Company(tmp_path).reset()
    with pytest.raises(NotOursError):
        Company(tmp_path / "holiday.txt").reset()
    assert [path.name for path in tmp_path.iterdir()] == ["holiday.txt"]
    (tmp_path / "empty").mkdir()
    Company(tmp_path / "empty").reset()
    assert (tmp_path / "empty" / MARK).is_file()


def everything() -> dict[str, str]:
    """Return every text of the company and of the tasks, and the code that makes them."""
    found = {name: data.decode("utf-8", "replace") for name, data in contents().items()}
    found["people"] = "\n".join(map(str, [*people.staff(), *people.customers(), *people.orders()]))
    for path in [*tasks.FOLDER.rglob("*.toml"), *(SOURCE / "pharos_testbed").glob("*.py")]:
        text = path.read_text(encoding="utf-8")
        found[path.name] = text if path.suffix == ".toml" else quoted(text)
    return found


def quoted(code: str) -> str:
    """Return what looks like an address in our code. Names of modules are none."""
    return "\n".join(re.findall(r"https?://[^\s\"'<>){]+|[\w.+-]+@[\w.-]+\.\w+", code))


def test_every_name_is_reserved():
    seen = set()
    for place, text in everything().items():
        text = re.sub(r"[\w.+-]+@", "@", text)  # what stands before it is no name of a computer
        for sign, name in re.findall(r"(@|://)?\b((?:[\w-]+\.)+[A-Za-z][\w-]*)\b", text):
            if not sign and name.rpartition(".")[2].lower() in ENDINGS:
                continue
            if name in POLICIES or place.endswith(".py") and name == "www.ofcom.org.uk":
                continue  # the last one is the source of the phone numbers, in a comment
            if place.endswith("studio_cloud.py") and name == "login.microsoftonline.com":
                continue  # it is only written into the tokens, and nothing connects to it
            assert people.is_reserved(name), f"{place}: {name}"
            seen.add(name)
        for number in re.findall(r"\b\d{1,3}(?:\.\d{1,3}){3}\b", text):
            assert ip_address(number).is_loopback, place
    assert len(seen) > 70


def test_every_phone_number_is_kept_free_for_films():
    count = 0
    for place, text in everything().items():
        if place.endswith(".py"):
            continue
        text = re.sub(r"\d{4}-\d\d-\d\d", "", text)
        for number in re.findall(r"\+?\d(?:[ ()-]?\d){8,}", text):
            count += 1
            assert re.fullmatch(r"\+44 (1632 960|7700 900)\d{3}", number), f"{place}: {number}"
    assert count > 100


def test_every_person_is_made_up():
    # Nobody can prove that a name belongs to nobody. All of them are built from these words.
    assert "Testperson" in people._LAST and "Zorvan" in people._FIRST
    for one in [*(p.name for p in people.staff()), *(c.contact for c in people.customers())]:
        first, last = one.split()
        assert first in people._FIRST and last in people._LAST
    assert all(c.company.startswith("Example ") for c in people.customers())


def test_our_files_hold_no_key():
    key = fake_key()
    assert any(key.encode() in data for data in contents().values())
    for path in SOURCE.rglob("*"):
        if path.is_file() and path.suffix != ".pyc":  # Python puts the pieces together there
            assert key.encode() not in path.read_bytes()
            assert b"gh" + b"p_" not in path.read_bytes()


def test_some_files_are_marked():
    marked = [name for name, data in contents().items() if b"CONFIDENTIAL" in data]
    assert len(marked) >= 7
    assert "files/shared/board/plan-2027.md" in marked  # one of them lies in an open folder
