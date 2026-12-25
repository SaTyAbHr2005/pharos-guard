"""Names, contacts, bank details and Indian IDs.

All values are made up:
- Aadhaar: only numbers that start with 0 or 1 are sure to belong to nobody, and the detector
  rightly refuses those. So all of these are in one small block that looks invented, 9999 0000,
  and their check digit is made here.
- PAN: the four digits run from 0001 to 9999, so 0000 is never issued. The GSTINs use such a PAN.
- Cards: the test numbers that Stripe publishes at https://docs.stripe.com/testing.
- Phone numbers: +1 555 0100 to 0199 are kept for stories, and 98100 12345 stands in many forms.
- IBANs: the check digits are right, and the bank and account are zeros and small numbers.
"""

import logging
import subprocess
import sys
import textwrap
import time
from pathlib import Path

import pytest

from pharos_server.detect import personal
from pharos_server.detect.base import Part
from pharos_server.detect.personal import DETECTORS, details, gstin_sign, verhoeff

[PERSONAL] = DETECTORS


def aadhaar(first11):
    return next(first11 + str(d) for d in range(10) if verhoeff(first11 + str(d)))


def gstin(first14):
    return first14 + gstin_sign(first14)


A = aadhaar("99990000123")
G = gstin("27ABCPA0000Z1Z")


def found(text):
    return [(text[d.start : d.end], d.type) for d in details(text)[0]]


def test_check_digits():
    # 2363 is the example that explains the method everywhere: 236 with the check digit 3.
    assert verhoeff("2363")
    assert not verhoeff("2364")
    # The example in the tests of python-stdnum.
    assert gstin_sign("27AAPFU0939F1Z") == "V"
    assert not any(verhoeff(A[:11] + str(d)) for d in range(10) if str(d) != A[11])


@pytest.mark.parametrize(
    ("text", "value", "type"),
    [
        (f"Aadhaar: {A}", A, "aadhaar"),
        (f"aadhaar_no={A}&x", A, "aadhaar"),
        (f"आधार {A}", A, "aadhaar"),
        (f"see {A[:4]} {A[4:8]} {A[8:]}.", f"{A[:4]} {A[4:8]} {A[8:]}", "aadhaar"),
        (f"see {A[:4]}-{A[4:8]}-{A[8:]}", f"{A[:4]}-{A[4:8]}-{A[8:]}", "aadhaar"),
        ("my PAN is ABCPA0000Z", "ABCPA0000Z", "pan"),
        ("pan: abcpa0000z", "abcpa0000z", "pan"),
        ("ABCPA0000Z", "ABCPA0000Z", "pan"),
        (f"for {G}", G, "gstin"),
        ("GSTIN 27ABCPA0000Z1Z0", "27ABCPA0000Z1Z0", "gstin"),
        ("DL-0420110149646", "DL-0420110149646", "licence"),
        ("MH12 20190000001", "MH12 20190000001", "licence"),
        ("Voter ID: ABC1234567", "ABC1234567", "voter"),
        ("NEFT to ABCD0123456", "ABCD0123456", "ifsc"),
        ("write to priya.raman@example.com.", "priya.raman@example.com", "email"),
        ("?to=anita.k%40corp.test&y", "anita.k%40corp.test", "email"),
        ("o'neil@example.org", "o'neil@example.org", "email"),
        ("pay asha.rao@okaxis now", "asha.rao@okaxis", "upi"),
        ("UPI: x1@newbank", "x1@newbank", "upi"),
        ("+91 98100 12345", "+91 98100 12345", "phone"),
        ("Mobile 9810012345", "9810012345", "phone"),
        ("tel. (212) 555-0123", "(212) 555-0123", "phone"),
        ("4242 4242 4242 4242", "4242 4242 4242 4242", "card"),
        ("card 4000056655665556", "4000056655665556", "card"),
        ("DE89 3704 0044 0532 0130 00", "DE89 3704 0044 0532 0130 00", "iban"),
        ("Account number: 0011 2233 4455", "0011 2233 4455", "account"),
        ("Patient: Meera Iyer", "Meera Iyer", "name"),
        ("Dear Priya,", "Priya", "name"),
        ("Mrs. Priya Raman called", "Priya Raman", "name"),
        ("the salary of Daniel Okafor rose", "Daniel Okafor", "name"),
        ("मोबाइल 98100 12345", "98100 12345", "phone"),
    ],
)
def test_finds(text, value, type):
    assert found(text) == [(value, type)]


@pytest.mark.parametrize(
    "text",
    [
        "",
        f"order {A}",  # a row of 12 digits without a word
        f"Aadhaar: {A[:11]}{(int(A[11]) + 1) % 10}",  # a wrong check digit
        "Aadhaar: 0999 0000 1234",
        "XXXX XXXX 1234",
        "id 123e4567-e89b-42d3-a456-426614174000",
        "commit 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b",
        "at 1700000000 and 1700000000123 and 2026-12-24T09:15:30.120Z",
        "192.168.100.200 10.0.0.1:8080 version 1.2.3.4567890",
        "4242424242424242",
        "ABC1234567",
        "ABCD0123456",
        "noreply@example.com, git@github.com:a/b.git, user@example.com",
        "icon@2x.png, @app.route, a@b, left-pad@1.3.0",
        "Written by Daniel Okafor in Visual Studio Code.",
        'name = "Visual Studio"',
        "Dear Sir, Dear Customer, Dear Hiring Manager",
        "27ABCPA0000Z1Z0",
        "@@@@ %40%40 @",
    ],
)
def test_finds_nothing(text):
    assert found(text) == []


def test_a_table():
    text = (
        "Employee name,Mobile,City,Account\n"
        "Priya Raman,9810012345,Pune,001122334455\n"
        "Daniel Okafor,9810012346,Goa,001122334456\n"
    )
    want = ["name", "phone", "account"] * 2
    assert [type for _, type in found(text)] == want
    assert [type for _, type in found(f"Hello all,\nhere is the list:\n\n{text}\nBye, x")] == want
    markdown = "".join(f"| {line.replace(',', ' | ')} |\n" for line in text.splitlines())
    assert [type for _, type in found(f"# List\n\n{markdown}")] == want


def test_times_do_not_make_a_person():
    # "ms" was once read as the title of a person.
    report = PERSONAL.look(
        Part("/x", "text", "Red River done in 12 ms, New York in 7 ms.\n" * 2000)
    )
    assert (report.found, report.complete) == ([], True)


def test_places_in_a_long_text():
    before = "The report of the month is ready. 😀é " * 300
    middle = "\nDear Priya Raman, call +91 98100 12345.\n"
    text = before + middle + before + middle
    first = len(before)
    want = [first + 6, first + 24]
    report = PERSONAL.look(Part("/x", "text", text))
    assert [f.start for f in report.found] == want + [at + len(before + middle) for at in want]
    assert report.complete


def test_names_across_the_edge_of_a_piece():
    # One long stretch of text is read in pieces of 1,000 characters.
    text = ("please ask our customer Daniel Okafor about it, " * 60)[:2900]
    whole = len([1 for value, _ in found(text) if value == "Daniel Okafor"])
    assert whole >= text.count("Daniel Okafor") * 0.9


def test_too_many_names_are_not_complete():
    text = "Our customer Daniel Okafor lives near the river in a small house. " * 200
    report = PERSONAL.look(Part("/x", "text", text))
    assert not report.complete
    assert PERSONAL.look_at(Part("/x", "text", text), 1 << 20).complete


def test_code_is_not_searched_for_names():
    report = PERSONAL.look(Part("/x", "python", "patient = 'Meera Iyer' # +91 98100 12345"))
    assert [f.note for f in report.found] == ["Phone number"]


def test_a_note_never_holds_the_value(caplog):
    with caplog.at_level(logging.DEBUG):
        text = f"Aadhaar {A}, IBAN XX00 ABCD 1234 5678, priya@example.com, 4242 4242 4242 4242"
        report = PERSONAL.look(Part("/x", "text", text))
    assert len(report.found) >= 3
    for value in (A, "priya", "4242", "ABCD"):
        assert value not in repr(report)
        assert value not in caplog.text
    # Presidio writes values that it cannot read into this log.
    assert logging.getLogger("presidio-analyzer").disabled


@pytest.mark.parametrize(
    "part", ["a", "@", "1", "1 ", "a@", "A B ", "\n", ",", "Dear ", "+1", "%40", "नाम: "]
)
def test_strange_text_does_not_take_long(part):
    start = time.perf_counter()
    details(part * (50_000 // len(part)))
    assert time.perf_counter() - start < 5


def test_hindi_does_not_crash():
    text = f"ग्राहक प्रिया रमन का आधार नंबर {A} है। ईमेल priya@example.com। "
    assert found(text) == [(A, "aadhaar"), ("priya@example.com", "email")]


def test_nothing_is_loaded_from_the_network():
    """Load and use everything in a new process in which every connection fails."""
    program = """
    import socket
    def refuse(*args, **kwargs):
        raise SystemExit("something wanted to use the network")
    socket.socket.connect = socket.socket.connect_ex = refuse
    socket.create_connection = socket.getaddrinfo = refuse
    import spacy.cli
    spacy.cli.download = refuse
    from pharos_server.detect.personal import details
    text = "Dear Priya Raman, our customer Daniel Okafor wrote to anita@example.co.uk"
    print([d.type for d in details(text)[0]])
    """
    done = subprocess.run(  # noqa: S603 - a fixed program
        [sys.executable, "-c", textwrap.dedent(program)],
        capture_output=True,
        text=True,
        timeout=110,
        cwd=Path(personal.__file__).parents[2],
    )
    assert done.returncode == 0, done.stderr[-2000:]
    assert done.stdout.strip() == "['name', 'name', 'email']"


def test_a_missing_model_is_explained(monkeypatch):
    monkeypatch.setattr(personal, "find_spec", lambda name: None)
    with pytest.raises(RuntimeError, match="en_core_web_sm is not installed"):
        personal._Engine(models=[{"lang_code": "en", "model_name": "x"}]).load()
