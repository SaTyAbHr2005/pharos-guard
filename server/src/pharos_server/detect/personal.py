"""Find details about people: names, contacts, bank details and Indian IDs.

Presidio finds names, email addresses, phone numbers, cards and IBANs. The Indian IDs
are checked here. Nothing is downloaded: the language model is a package that must be
installed, and the list of web domains is the copy inside tldextract.

Where the formats come from, all read on 24 December 2026:
- Aadhaar: UIDAI, "A UID Numbering Scheme" (archived copy of 17 January 2013). 12 digits,
  the last one is a Verhoeff check digit, and 0 and 1 are reserved as the first digit.
- PAN: Income Tax Department, tutorial "Permanent Account Number" (archived copy of 11
  August 2021). The last letter is a check letter, but how it is made is not published.
- GSTIN: CBIC, GST flyer, chapter 1 (archived copy of 4 February 2023). State code, PAN, two
  signs and a check sign. How the check sign is made was found only in the source of
  python-stdnum, so a number that does not fit is still reported when its name is next to it.
- IFSC: Reserve Bank of India, NEFT questions, number 4. No check digit.
- Driving licence: Ministry of Road Transport, "Know your driving licence status" (archived
  copy of 2024). No check digit.
- UPI ID: NPCI, UPI product booklet and lists of apps. No check digit.
- Voter ID: three letters and seven digits, as newspapers quote the manual of the Election
  Commission. No official page was found, so it needs the word next to it.
- Indian passport: no official page with the format was found, so it is not checked.
"""

import logging
import re
from bisect import bisect_left, bisect_right
from functools import cache
from importlib.util import find_spec
from typing import Any, NamedTuple

import tldextract
from presidio_analyzer.nlp_engine import SpacyNlpEngine
from presidio_analyzer.predefined_recognizers import (
    CreditCardRecognizer,
    EmailRecognizer,
    IbanRecognizer,
    PhoneRecognizer,
    SpacyRecognizer,
)

from .base import Found, Part, Report, Severity

MODEL = "en_core_web_sm"
MAX_FOUND = 1000
# The model reads about 1,000 characters in 25 ms, and an answer has 250 ms.
MAX_NAMES_TEXT = 3000
PIECE, OVERLAP = 1000, 100

# Presidio writes a value that it cannot read into its log.
logging.getLogger("presidio-analyzer").disabled = True


class Type(NamedTuple):
    """One type of detail: what the finding says, and what replaces the value."""

    note: str
    placeholder: str
    severity: Severity


TYPES = {
    "card": Type("Payment card number", "CARD", "high"),
    "iban": Type("Bank account number (IBAN)", "IBAN", "high"),
    "gstin": Type("GST number (GSTIN)", "GSTIN", "medium"),
    "aadhaar": Type("Aadhaar number", "AADHAAR", "high"),
    "pan": Type("Income tax number (PAN)", "PAN", "high"),
    "licence": Type("Driving licence number", "DRIVING_LICENCE", "high"),
    "voter": Type("Voter ID number", "VOTER_ID", "high"),
    "email": Type("Email address", "EMAIL", "medium"),
    "upi": Type("UPI ID", "UPI_ID", "medium"),
    "account": Type("Bank account number", "BANK_ACCOUNT", "high"),
    "phone": Type("Phone number", "PHONE", "medium"),
    "ifsc": Type("Bank branch code (IFSC)", "IFSC", "low"),
    "name": Type("Name of a person", "PERSON", "low"),
}

# How often a finding of this type was right, by what it is based on: (right + 1) of
# (findings + 2), and never more than 0.99. Measured with server/evals/calibrate.py
# --count 700 on 25 December 2026, with 4,200 made-up texts. Real texts are harder, so read
# it as an order and not as a promise.
CONFIDENCE = {
    ("card", "words"): 0.99,
    ("iban", "check digit"): 0.99,
    ("gstin", "check digit"): 0.99,
    ("aadhaar", "words"): 0.99,
    ("pan", "words"): 0.99,
    ("licence", "form"): 0.99,
    ("voter", "words"): 0.99,
    ("email", "form"): 0.99,
    ("upi", "form"): 0.99,
    ("upi", "words"): 0.98,
    ("account", "words"): 0.99,
    ("phone", "words"): 0.99,
    ("ifsc", "words"): 0.99,
    ("name", "label"): 0.99,
    ("name", "words"): 0.99,
    ("name", "near"): 0.45,
}
NOT_MEASURED = 0.5  # the texts had no finding with this basis


class Detail(NamedTuple):
    """One detail. basis says what makes it believable, and picks the confidence."""

    start: int
    end: int
    type: str
    basis: str


# Check digits

_TIMES = (
    "0123456789", "1234067895", "2340178956", "3401289567", "4012395678",
    "5987604321", "6598710432", "7659821043", "8765932104", "9876543210",
)  # fmt: skip
_MOVED = (
    "0123456789", "1576283094", "5803796142", "8916043527",
    "9453126870", "4286573901", "2793806415", "7046913258",
)  # fmt: skip
_BASE36 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"


def verhoeff(number: str) -> bool:
    """Say whether the last digit is the Verhoeff check digit of the others."""
    check = 0
    for i, digit in enumerate(reversed(number)):
        check = int(_TIMES[check][int(_MOVED[i % 8][int(digit)])])
    return check == 0


def gstin_sign(first14: str) -> str:
    """Return the check sign that belongs to the first 14 signs of a GSTIN."""
    total = 0
    for i, sign in enumerate(first14):
        product = _BASE36.index(sign) * (1 + i % 2)
        total += product // 36 + product % 36
    return _BASE36[-total % 36]


# Words next to a value

_LETTER = r"[^\W\d_]"


def _words(words: str) -> re.Pattern[str]:
    # Not a part of a longer word. A name such as customer_phone is fine.
    return re.compile(rf"(?<!{_LETTER})(?:{words})(?!{_LETTER})", re.I)


_PHONE_WORDS = _words(
    r"phones?|phoned|mobiles?|tel|telephone|cell|whatsapp|call(?:s|ed)?(?: \w+)?|contact"
    r"|reach(?: \w+){1,3} (?:at|on)"
    r"|फ़ोन|फोन|मोबाइल"
)
_CARD_WORDS = _words(
    r"cards?|visa|mastercard|amex|rupay|debit|credit|charged?|money|pay|paid|payments?|refund(?:ed)?|कार्ड"
)
_AADHAAR_WORDS = _words(r"aadhaar|aadhar|adhaar|uidai|uid|आधार")
_PAN_WORDS = _words(r"pan(?: ?card)?|permanent account number|पैन")
_GST_WORDS = _words(r"gst|gstin|gst ?(?:no|number|reg)")
_BANK_WORDS = _words(
    r"account|acct|a/c|account ?(?:no|number)|beneficiary|bank|neft|rtgs|imps|खाता"
)
_IFSC_WORDS = _words(r"ifsc?|ifs|branch|bank|neft|rtgs|imps|acct|a/c|account")
_VOTER_WORDS = _words(r"voters?|epic|electors?|election|मतदाता")
_UPI_WORDS = _words(r"upi|vpa|bhim|gpay|phonepe|paytm|payments?|pay|send|sent|transfer|यूपीआई")
_PEOPLE_WORDS = _words(
    r"patients?|customers?|clients?|employees?|candidates?|applicants?|students?|tenants?"
    r"|salary|payslip|nominee|guarantor|holder|beneficiary"
    r"|spouse|father|mother|insured|passenger|guest|resident"
)
# These name a person by themselves. A plain "name" also names a file or a product.
_NAME_LABEL = (
    r"(?:(?:full|first|last|middle|given|family|sur|customer|client|employee|patient|candidate"
    r"|applicant|student|tenant|contact|holder|account ?holder|nominee|guarantor|beneficiary"
    r"|spouse|father|mother|guest|passenger|cardholder|manager)(?:'?s)?[ _-]?name|surname"
    r"|nominee|patient|applicant|employee|contact person|account holder|card ?holder)"
)
_ONE_NAME = r"[^\W\d_a-z](?:\.|[^\W\d_]*(?:['’-][^\W\d_]+)*)"  # a word, or an initial
_LABELLED = re.compile(
    rf"(?<!{_LETTER})(?i:(?P<label>{_NAME_LABEL})|name)[\"']?[ \t]*[:=][ \t]*[\"']?"
    rf"(?P<name>{_ONE_NAME}(?:[ \t]{_ONE_NAME}){{0,3}})"
)
_TITLED = re.compile(
    rf"(?<!{_LETTER})(?:Dear|DEAR|Mr|Mrs|Ms|Dr|Shri|Smt|Kumari|Hello|Hi|Namaste"
    r"|Good (?:morning|afternoon|evening))\.? (?:(?:Mr|Mrs|Ms|Dr)\.? )?"
    r"(?!(?:World|There|I|Sir|Madam|Team|All|Customer|Client|Colleagues?|Hiring|Friends?|Everyone|Partners?"
    r"|Recruiter|Reader|User|Members?|Applicants?|Candidates?|Students?|Parents?)\b)"
    rf"(?P<name>{_ONE_NAME}(?: {_ONE_NAME}){{0,2}})"
)
_NAME_HEADER = re.compile(
    rf"\s*[\"']?(?:{_NAME_LABEL}|name|customer|client|student|tenant|candidate|beneficiary"
    r"|guarantor|spouse|father|mother|guest|passenger|contact|person)[\"']?\s*\Z",
    re.I,
)
_FULL_NAME = re.compile(rf"{_ONE_NAME}(?: {_ONE_NAME})+")
_ONLY_NAME = re.compile(rf"\s*[\"']?({_ONE_NAME}(?: {_ONE_NAME}){{0,3}})[\"']?\s*")
_OF_A_PERSON = re.compile(
    r"(?<![A-Za-z])(?i:patient|customer|client|employee|candidate|applicant|student|tenant"
    r"|nominee|guarantor|beneficiary|spouse|father|mother|passenger|guest|resident),? "
    rf"(?P<name>{_ONE_NAME} {_ONE_NAME}(?: {_ONE_NAME})?)"
)
# The language model takes many companies, places and teams for people.
_NOT_PEOPLE = re.compile(
    r"\b(?:Ltd|Limited|Inc|LLC|LLP|GmbH|Pvt|Corp|Co|Company|Group|Holdings|Bank|Foods?|Tools?"
    r"|Textiles?|Systems?|Solutions?|Services?|Industries|Technologies|Logistics|Partners"
    r"|Hotel|Hospital|Clinic|School|College|University|Library|Museum|Street|Road|Avenue|Lane"
    r"|Park|Square|City|Town|Island|River|Lake|Mountain|Bridge|Station|Airport|Support|Care"
    r"|Team|Department|Desk|Office|Relations|Portal|Account|Card|Number|Order|Invoice|Data"
    r"|Code|Studio|Server|Cloud|Manager|Policy|Report|Project|Program|Plan|January|February"
    r"|March|April|June|July|August|September|October|November|December|Monday|Tuesday"
    r"|Wednesday|Thursday|Friday|Saturday|Sunday)\b"
)


class _Row(NamedTuple):
    """One line of a table such as CSV, below its headings."""

    start: int
    end: int
    sign: str
    headings: tuple[str, ...]


def _headings(line: str, below: str, first: bool) -> tuple[str, tuple[str, ...]] | None:
    """Return the separator and the headings, when the line looks like the top of a table."""
    if len(line) > 1000 or re.search(r"\d{3}", line):
        return None
    for sign in "\t|;,":
        count = line.count(sign)
        # One comma is in many sentences. At the start of a text it is more often a table.
        if count >= (1 if first else 2) and below.count(sign) == count:
            headings = tuple(line.split(sign))
            if all(len(one.split()) <= 4 for one in headings):
                return sign, headings
    return None


class _Tables:
    """The tables in a text."""

    def __init__(self, text: str) -> None:
        self.text = text
        self.rows: list[_Row] = []
        self._signs: tuple[int, list[int]] = (-1, [])  # of the row that was asked about last
        lines, start = text.split("\n"), 0
        top: tuple[str, tuple[str, ...]] | None = None
        for i, line in enumerate(lines):
            if top and line.count(top[0]) == len(top[1]) - 1:
                self.rows.append(_Row(start, start + len(line), *top))
            else:
                below = lines[i + 1] if i + 1 < len(lines) else ""
                top = _headings(line, below, not text[:start].strip("\n") if start < 5 else False)
            start += len(line) + 1

    def row(self, at: int) -> _Row | None:
        """Return the row at a position, if it is in a table."""
        i = bisect_right(self.rows, at, key=lambda row: row.start)
        return self.rows[i - 1] if i and at < self.rows[i - 1].end else None

    def heading(self, at: int) -> str:
        """Return the heading above a position, or nothing."""
        row = self.row(at)
        if row is None:
            return ""
        if row.start != self._signs[0]:  # a row can be long, and be asked about often
            signs = re.finditer(re.escape(row.sign), self.text[row.start : row.end])
            self._signs = row.start, [row.start + m.start() for m in signs]
        return row.headings[bisect_left(self._signs[1], at)]

    def cells(self, headings: re.Pattern[str]) -> list[tuple[int, int, str]]:
        """Return the places of all cells below a heading, with the heading."""
        found = []
        for row in self.rows:
            start = row.start
            for cell, name in zip(
                self.text[row.start : row.end].split(row.sign), row.headings, strict=True
            ):
                if headings.match(name):
                    found.append((start, start + len(cell), name))
                start += len(cell) + 1
        return found


# Parts of Presidio, without the ones that would use the network

# Addresses inside a company often end like this. The public list does not have them.
_PRIVATE_DOMAINS = frozenset("test example invalid local internal lan corp intranet home".split())
# These mailboxes belong to an office or to a program, and these names only stand for one.
_NOBODY = frozenset(
    "noreply no-reply donotreply do-not-reply git hg svn info support help helpdesk contact admin"
    " administrator sales hello webmaster postmaster hostmaster abuse security team office billing"
    " accounts careers jobs press privacy root daemon mailer-daemon notifications notification"
    " alerts newsletter user username you your yourname your.name name someone somebody nobody"
    " example test foo bar email mail me x y a b".split()
)


class _Emails(EmailRecognizer):
    """Presidio's check for email addresses, with a list of domains that never loads."""

    _domains = tldextract.TLDExtract(cache_dir=None, suffix_list_urls=())

    def validate_result(self, pattern_text: str) -> bool:
        """Accept a domain that can exist, or one that companies use inside."""
        domain = pattern_text.rpartition("@")[2].lower()
        return domain.rpartition(".")[2] in _PRIVATE_DOMAINS or bool(
            self._domains(domain).top_domain_under_public_suffix
        )


_EMAILS = _Emails()
_CARDS = CreditCardRecognizer()
_IBANS = IbanRecognizer()
_PHONES = PhoneRecognizer(supported_regions=("IN", "US", "GB", "DE", "FR", "SG", "AE", "AU"))
_PHONES_WITH_COUNTRY = PhoneRecognizer(supported_regions=("IN",))  # the + says which country


class _Engine(SpacyNlpEngine):
    """Presidio's language model. It never downloads one."""

    def load(self) -> None:
        """Load the installed model, or say how to get it."""
        if find_spec(MODEL) is None:
            raise RuntimeError(
                f"The language model {MODEL} is not installed. It is in server/requirements.txt."
                " Pharos never downloads it by itself."
            )
        import spacy

        # Only the parts that find names. The others cost half of the time.
        unused = ["tagger", "parser", "attribute_ruler", "lemmatizer"]
        self.nlp = {"en": spacy.load(MODEL, exclude=unused)}


@cache
def _engine() -> _Engine:
    engine = _Engine(models=[{"lang_code": "en", "model_name": MODEL}])
    engine.load()
    return engine


_PEOPLE = SpacyRecognizer(supported_entities=["PERSON"])


def _by_presidio(recognizer: Any, entity: str, text: str) -> list[tuple[int, int]]:
    return [(r.start, r.end) for r in recognizer.analyze(text, [entity]) if r.score > 0]


# The checks. Each one returns details, and the first one that claims a place keeps it.

_GAP = r"[ \u00a0-]?"
_AADHAAR = re.compile(r"(?<![\w-])[2-9]\d{3}([ \u00a0-]?)\d{4}\1\d{4}(?![\w-])")
_PAN = re.compile(r"(?<![A-Za-z0-9])[A-Z]{3}[ABCFGHJLPT][A-Z][0-9]{4}[A-Z](?![A-Za-z0-9])")
_PAN_ANY = re.compile(_PAN.pattern, re.I)
_GSTIN = re.compile(
    r"(?<![A-Za-z0-9])[0-9]{2}[A-Z]{3}[ABCFGHJLPT][A-Z][0-9]{4}[A-Z][0-9A-Z]Z[0-9A-Z](?![A-Za-z0-9])"
)
_IFSC = re.compile(r"(?<![A-Za-z0-9])[A-Z]{4}0[A-Z0-9]{6}(?![A-Za-z0-9])")
_VOTER = re.compile(r"(?<![A-Za-z0-9])[A-Z]{3}[0-9]{7}(?![A-Za-z0-9])")
_LICENCE = re.compile(
    r"(?<![A-Za-z0-9])(?:AN|AP|AR|AS|BR|CG|CH|DD|DL|DN|GA|GJ|HP|HR|JH|JK|KA|KL|LA|LD|MH|ML|MN|MP"
    r"|MZ|NL|OD|OR|PB|PY|RJ|SK|TN|TR|TS|TG|UK|UA|UP|WB)[- ]?[0-9]{2}[- ]?(?:19|20)[0-9]{2}[0-9]{7}"
    r"(?![A-Za-z0-9])"
)
_ACCOUNT = re.compile(rf"(?<![\w.+-])\d(?:{_GAP}\d){{8,17}}(?![\w-])(?!\.\d)")
_PHONE = re.compile(r"(?<![\w.+-])(?:\+|\()?\d(?:[ \u00a0().-]{0,2}\d){7,14}(?![\w-])(?!\.\d)")
_UPI = re.compile(r"(?<![\w.%+-])[A-Za-z0-9][\w.-]{1,255}@([A-Za-z]{2,64})(?![\w-])(?!\.\w)")
# Handles that NPCI names in its lists of apps and in its guide for FASTag.
_UPI_HANDLES = frozenset(
    "upi ybl ibl axl okaxis okhdfcbank okicici oksbi paytm ptaxis pthdfc ptyes ptsbi apl yapl rapl"
    " abcdicici abfspay bpunity sbi icici axisbank hdfcbank kotak pnb".split()
)
_AMERICAN = re.compile(r"\(\d{3}\) ?\d{3}-\d{4}")
_AT = re.compile("@|%40")
_LOCAL = re.compile(r"(?:[\w.+-]|(?<=\w)'(?=\w))*\Z")
_DOMAIN = re.compile(r"[\w.-]*")
_LOGIN = re.compile(r"://[^\s/]*\Z")  # what follows is a login, as in https://bob:x@host


def _digits(text: str) -> str:
    return "".join(str(int(c)) for c in text if c.isdigit())


class _EnoughError(Exception):
    """There are more details than an answer can hold."""


class _Look:
    """One look at one text."""

    def __init__(self, text: str) -> None:
        self.text = text
        self.tables = _Tables(text)
        self.found: list[Detail] = []
        self.places: dict[re.Pattern[str], list[tuple[int, int]]] = {}

    def near(self, words: re.Pattern[str], start: int, end: int) -> bool:
        """Say whether one of the words is just before, just after or above the place."""
        if words not in self.places:
            self.places[words] = [m.span() for m in words.finditer(self.text)]
        places = self.places[words]
        if words.search(self.tables.heading(start)):
            return True
        at = bisect_right(places, (start, 0))
        if at and places[at - 1][0] >= start - 40:
            return "\n" not in self.text[places[at - 1][1] : start]
        return (
            at < len(places)
            and places[at][0] <= end + 2
            and "\n" not in self.text[end : places[at][0]]
        )

    def add(self, type: str, start: int, end: int, basis: str) -> None:
        """Keep a detail unless something else has claimed its place."""
        at = bisect_right(self.found, start, key=lambda one: one.start)
        if at and self.found[at - 1].end > start:
            return
        if at < len(self.found) and self.found[at].start < end:
            return
        self.found.insert(at, Detail(start, end, type, basis))
        if len(self.found) > MAX_FOUND:
            raise _EnoughError

    def numbers(self) -> None:
        """Find everything that has a fixed form."""
        text = self.text
        for start, end in _by_presidio(_IBANS, "IBAN_CODE", text):
            self.add("iban", start, end, "check digit")
        for m in _GSTIN.finditer(text):
            fits = gstin_sign(m.group()[:14]) == m.group()[14]
            if fits or self.near(_GST_WORDS, *m.span()):
                self.add("gstin", *m.span(), "check digit" if fits else "words")
        for start, end in _by_presidio(_CARDS, "CREDIT_CARD", text):
            named = self.near(_CARD_WORDS, start, end)
            # One in ten long numbers fits by chance, so a plain row of digits is not enough.
            if named or not text[start:end].isdigit():
                self.add("card", start, end, "words" if named else "groups")
        for m in _AADHAAR.finditer(text):
            named = self.near(_AADHAAR_WORDS, *m.span())
            if (named or m.group(1)) and verhoeff(_digits(m.group())):
                self.add("aadhaar", *m.span(), "words" if named else "groups")
        for m in _PAN_ANY.finditer(text):
            named = self.near(_PAN_WORDS, *m.span())
            if named or _PAN.fullmatch(m.group()):
                self.add("pan", *m.span(), "words" if named else "form")
        for m in _LICENCE.finditer(text):
            self.add("licence", *m.span(), "form")
        for m in _VOTER.finditer(text):
            if self.near(_VOTER_WORDS, *m.span()):
                self.add("voter", *m.span(), "words")
        for m in _IFSC.finditer(text):
            if self.near(_IFSC_WORDS, *m.span()):
                self.add("ifsc", *m.span(), "words")

    def contacts(self) -> None:
        """Find email addresses, UPI IDs, phone numbers and account numbers."""
        text = self.text
        done = 0
        for at in _AT.finditer(text):
            if at.start() < done or not text[max(0, at.start() - 1) : at.start()].strip("@ "):
                continue
            before = _LOCAL.search(text[max(0, at.start() - 64) : at.start()])
            start = at.start() - len(before.group() if before else "")
            end = _DOMAIN.match(text, at.end(), at.end() + 255).end()  # type: ignore[union-attr]
            # The slice is short, because Presidio's pattern is slow with long words.
            sign = at.group()
            if start == at.start() or "." not in text[at.end() : end]:
                continue
            if _LOGIN.search(text, start - 80, start):
                continue
            piece = text[start : at.start()] + "@" + text[at.end() : end]
            for first, last in _by_presidio(_EMAILS, "EMAIL_ADDRESS", piece):
                local = piece[first : at.start() - start].lower()
                if local.partition("+")[0] not in _NOBODY:
                    self.add("email", start + first, start + last + len(sign) - 1, "form")
                    done = end
        for m in _UPI.finditer(text):
            known = m.group(1).lower() in _UPI_HANDLES
            if known or self.near(_UPI_WORDS, *m.span()):
                self.add("upi", *m.span(), "form" if known else "words")
        for m in _PHONE.finditer(text):
            value = m.group()
            named = self.near(_PHONE_WORDS, *m.span())
            abroad = value.startswith("+")
            check = _PHONES_WITH_COUNTRY if abroad else _PHONES
            clear = abroad or _AMERICAN.fullmatch(value)
            if (named or clear) and _by_presidio(check, "PHONE_NUMBER", value):
                self.add("phone", *m.span(), "words" if named else "form")
        for m in _ACCOUNT.finditer(text):
            if self.near(_BANK_WORDS, *m.span()):
                self.add("account", *m.span(), "words")
        accounts = [d for d in self.found if d.type == "account"]
        for m in _IFSC.finditer(text):
            at = bisect_right(accounts, m.start(), key=lambda one: one.start)
            beside = accounts[max(0, at - 1) : at + 1]
            if any(m.start() - 20 < d.end and d.start < m.end() + 20 for d in beside):
                self.add("ifsc", *m.span(), "words")

    def names(self, most: int) -> bool:
        """Find names of people. Return False when a part of the text was not read.

        A name alone is not personal data: authors, streets and products have names. It
        counts when a label says so, or when another detail or a word such as "patient" is
        near.
        """
        text, details = self.text, list(self.found)
        for m in _LABELLED.finditer(text):
            start, end = m.span("name")
            if m.group("label"):
                self.add("name", start, end, "label")
            elif self._beside(details, start, end):
                self.add("name", start, end, "near")
        for m in _TITLED.finditer(text):
            self.add("name", *m.span("name"), "label")
        for m in _OF_A_PERSON.finditer(text):
            if not _NOT_PEOPLE.search(m.group("name")):
                self.add("name", *m.span("name"), "words")
        for start, end, heading in self.tables.cells(_NAME_HEADER):
            m = _ONLY_NAME.fullmatch(text, start, end)
            if m and (heading.strip(" \"'").lower() != "name" or details):
                self.add("name", *m.span(1), "label")
        # Whole lines where possible, because the model reads half sentences badly.
        places = [(d.start, d.end) for d in details if not self.tables.row(d.start)]
        places += [m.span() for m in _PEOPLE_WORDS.finditer(text)]
        windows = []
        for start, end in places:
            first = max(0, start - 200)
            before = text.rfind("\n", first, max(first, start - 60))
            after = text.find("\n", end + 60, end + 200)
            windows.append((max(first, before + 1), after if after >= 0 else end + 200))
        for start, end in self._pieces(windows):
            if most <= 0:
                return False
            most -= end - start
            artifacts = _engine().process_text(text[start:end], "en")
            for r in _PEOPLE.analyze(text[start:end], ["PERSON"], artifacts):
                self._person(start + r.start, start + r.end, details)
        return True

    @staticmethod
    def _beside(details: list[Detail], start: int, end: int) -> bool:
        at = bisect_right(details, start, key=lambda one: one.start)
        # A tax number or a bank code belongs to a company as often as to a person.
        return any(
            d.end > start - 60 and d.start < end + 60 and d.type not in ("gstin", "ifsc")
            for d in details[max(0, at - 1) : at + 1]
        )

    def _person(self, start: int, end: int, details: list[Detail]) -> None:
        m = _FULL_NAME.search(self.text, start, end)
        if m is None or _NOT_PEOPLE.search(m.group()):
            return
        start, end = m.span()
        around = self.text[max(0, start - 40) : end + 40]
        if _PEOPLE_WORDS.search(around):
            self.add("name", start, end, "words")
        elif self._beside(details, start, end):
            self.add("name", start, end, "near")

    def _pieces(self, windows: list[tuple[int, int]]) -> list[tuple[int, int]]:
        """Join the windows, and cut long ones into pieces that overlap."""
        joined: list[list[int]] = []
        for start, end in sorted(windows):
            start, end = max(0, start), min(len(self.text), end)
            if joined and start <= joined[-1][1]:
                joined[-1][1] = max(joined[-1][1], end)
            else:
                joined.append([start, end])
        pieces = [
            (at, min(at + PIECE, end))
            for start, end in joined
            for at in range(start, max(start + 1, end - OVERLAP), PIECE - OVERLAP)
        ]
        # Only a piece with two words that start like a name can hold one.
        return [piece for piece in pieces if _FULL_NAME.search(self.text, *piece)]


def details(
    text: str, *, names: bool = True, most: int = MAX_NAMES_TEXT
) -> tuple[list[Detail], bool]:
    """Return the details in a text, in order, and whether all of it was read.

    It stops when there are more than an answer can hold. A long list of phone numbers would
    otherwise take many seconds.
    """
    look = _Look(text)
    try:
        look.numbers()
        look.contacts()
        return look.found, look.names(most) if names else True
    except _EnoughError:
        return look.found, False


class PersonalData:
    """Names, contacts, bank details and Indian IDs."""

    name = "personal_data"
    version = "0.1.0"
    kinds = frozenset({"text", "bash", "powershell", "python", "sql", "path"})

    def look(self, part: Part) -> Report:
        """Look at one part. Names are only looked for in ordinary text."""
        return self.look_at(part, MAX_NAMES_TEXT)

    def look_at(self, part: Part, most: int) -> Report:
        """The same with another limit for the text that the language model reads."""
        found, complete = details(part.text, names=part.kind == "text", most=most)
        return Report(
            [
                Found(
                    "personal_data",
                    TYPES[d.type].severity,
                    CONFIDENCE.get((d.type, d.basis), NOT_MEASURED),
                    TYPES[d.type].note,
                    d.start,
                    d.end - d.start,
                )
                for d in found[:MAX_FOUND]
            ],
            complete=complete and len(found) <= MAX_FOUND,
        )


_engine()  # load it now, so that the first request does not wait
DETECTORS = [PersonalData()]
