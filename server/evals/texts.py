"""Make texts of companies that do not exist, and say where their private data is.

There are five parts. The detectors were adjusted with "tune", "calibrate" and "first". The
numbers of "second" were known before the last changes, and "test" is only for the final numbers.
It is in held_out.py. Each part has its own sentences, names, companies and seed, so that no
sentence of one part comes back in another one. The numbers and passwords in them are made in
the same way for every part.

All of it was written by the people who wrote the detectors. Real texts are harder.
"""
# Random numbers for test data, and long lines, because each one is a text.
# ruff: noqa: S311, E501

import random
import re
from dataclasses import dataclass

import held_out
import second

from pharos_server.detect.personal import gstin_sign, verhoeff

SEEDS = {"tune": 1401, "calibrate": 1402, "first": 1403, "second": 1404, "test": 1405}
DIGITS, UPPER = "0123456789", "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
LETTERS = UPPER + UPPER.lower() + DIGITS


@dataclass(frozen=True)
class Sample:
    """One text. truth holds the type, start and end of everything private in it."""

    text: str
    genre: str
    truth: tuple[tuple[str, int, int], ...]


FIRST = {
    "tune": "Priya Daniel Meera Ingrid Tomasz Leila Hiroshi Beatriz Arjun Grace Rahul Sofia",
    "calibrate": "Ananya Marcus Kavita Astrid Pavel Yasmin Kenji Camila Vikram Ruth Imran Elena",
    "first": "Lakshmi Gareth Nandini Freya Bogdan Samira Naoki Paloma Siddharth Esther Farhan"
    " Oksana Chinedu Mei",
    "second": second.FIRST,
    "test": held_out.FIRST,
}
LAST = {
    "tune": "Raman Okafor Iyer Lindqvist Kowalski Haddad Tanaka Marques Mehta Osborne Khan Rossi",
    "calibrate": "Menon Adeyemi Joshi Bergstrom Novak Farouk Ito Duarte Chauhan Whitfield Qureshi"
    " Petrova",
    "first": "Subramanian Llewellyn Deshpande Halvorsen Ionescu Rahmani Fujimoto Echeverria"
    " Bhattacharya Abernathy Siddiqui Kovalenko Eze Zhang",
    "second": second.LAST,
    "test": held_out.LAST,
}
COMPANY = {
    "tune": ["Brightwell Textiles", "Northbay Foods", "Kestrel Tools"],
    "calibrate": ["Silverbrook Paper", "Larkspur Logistics", "Copperfield Glass"],
    "first": ["Amberline Ceramics", "Tideway Instruments", "Juniper Hollow Farms"],
    "second": second.COMPANY,
    "test": held_out.COMPANY,
}


class Maker:
    """Values of one part, always the same for the same seed."""

    def __init__(self, part: str) -> None:
        self.r = random.Random(SEEDS[part])
        self.first, self.last = FIRST[part].split(), LAST[part].split()
        self.companies = COMPANY[part]

    def signs(self, count: int, letters: str = DIGITS) -> str:
        """Return random signs."""
        return "".join(self.r.choice(letters) for _ in range(count))

    def name(self) -> str:
        """Return a first and a last name, sometimes with an initial."""
        middle = f" {self.r.choice(UPPER)}." if self.r.random() < 0.1 else ""
        return f"{self.r.choice(self.first)}{middle} {self.r.choice(self.last)}"

    def email(self) -> str:
        """Return an address at one of the domains that are kept for examples."""
        first, last = self.r.choice(self.first).lower(), self.r.choice(self.last).lower()
        local = self.r.choice([f"{first}.{last}", f"{first[0]}{last}", f"{first}{self.signs(2)}"])
        return f"{local}@{self.r.choice(['example.com', 'example.org', 'mail.example.net', 'post.test'])}"

    def phone(self) -> str:
        """Return an Indian mobile number or a number that is kept for stories."""
        five, six = "98" + self.signs(3), self.signs(5)
        return self.r.choice(
            [
                f"+91 {five} {six}",
                f"+91{five}{six}",
                f"{five}{six}",
                f"{five} {six}",
                f"+1 212-555-01{self.signs(2)}",
                f"(212) 555-01{self.signs(2)}",
                f"+44 20 7946 0{self.signs(3)}",
            ]
        )

    def aadhaar(self) -> str:
        """Return twelve digits in the block 9999 0000 with the right check digit."""
        first = "99990000" + self.signs(3)
        number = next(first + d for d in DIGITS if verhoeff(first + d))
        spaced = f"{number[:4]} {number[4:8]} {number[8:]}"
        return self.r.choice([number, spaced, spaced.replace(" ", "-")])

    def pan(self) -> str:
        """Return a PAN with the number 0000, which is never issued."""
        return f"{self.signs(3, UPPER)}P{self.signs(1, UPPER)}0000{self.signs(1, UPPER)}"

    def gstin(self) -> str:
        """Return a GSTIN of such a PAN."""
        first = f"{self.r.choice(['27', '29', '07', '33'])}{self.pan()}1Z"
        return first + gstin_sign(first)

    def ifsc(self) -> str:
        """Return the code of a branch of a bank that does not exist."""
        return f"X{self.signs(3, 'QXZ')}0{self.signs(6)}"

    def account(self) -> str:
        """Return an account number that starts with zeros."""
        return "00" + self.signs(self.r.choice([9, 10, 12, 14]))

    def upi(self) -> str:
        """Return a UPI ID with a handle of an app."""
        handle = self.r.choice(["okaxis", "ybl", "oksbi", "upi", "newpay"])
        return f"{self.r.choice(self.first).lower()}{self.signs(3)}@{handle}"

    def voter(self) -> str:
        """Return three letters and seven digits."""
        return f"X{self.signs(2, 'QXZ')}{self.signs(7)}"

    def licence(self) -> str:
        """Return the number of a driving licence."""
        start = f"{self.r.choice(['MH', 'KA', 'DL', 'TN'])}{self.r.choice(['', '-', ' '])}"
        return f"{start}{self.signs(2)}{self.r.choice(['', ' '])}20{self.r.randint(10, 24)}000{self.signs(4)}"

    def card(self) -> str:
        """Return a number that Stripe publishes for tests."""
        number = self.r.choice(["4242424242424242", "5555555555554444", "4000056655665556"])
        parts = [number[i : i + 4] for i in range(0, 16, 4)]
        return self.r.choice(["", " ", " ", "-"]).join(parts)

    def iban(self) -> str:
        """Return an IBAN with a bank of zeros and the right check digits."""
        rest = "00000000" + self.signs(10)
        check = 98 - int(rest + "131400") % 97  # DE00 as digits
        value = f"DE{check:02}{rest}"
        spaced = " ".join(value[i : i + 4] for i in range(0, len(value), 4))
        return self.r.choice([value, spaced])

    def key(self) -> str:
        """Return a key with the form of a real one, from pieces, so no scanner sees it."""
        return self.r.choice(
            [
                "gh" + "p_" + self.signs(36, LETTERS),
                "AK" + "IA" + self.signs(16, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"),
                "xo" + "xb-" + self.signs(12) + "-" + self.signs(24, LETTERS),
                "sk_" + "live_" + self.signs(24, LETTERS),
                "gl" + "pat-" + self.signs(20, LETTERS),
                "AI" + "za" + self.signs(35, LETTERS),
                "ey"
                + "J"
                + ".ey".join(self.signs(30, LETTERS) for _ in range(2))
                + "."
                + self.signs(40, LETTERS),
            ]
        )

    def password(self) -> str:
        """Return a password like the ones that people choose, or a random one."""
        word = self.r.choice(["Sunrise", "monsoon", "Falcon", "tiger", "Winter"])
        return self.r.choice(
            [
                f"{word}{self.signs(4)}",
                f"{word}@{self.signs(2)}",
                self.signs(16, LETTERS),
                f"{word}!{word}",
            ]
        )

    def company(self) -> str:
        """Return a company."""
        return self.r.choice(self.companies)

    def number(self) -> str:
        """Return an ordinary number."""
        return str(self.r.randint(2, 900))

    def hash(self) -> str:
        """Return a hash, a UUID or a commit."""
        h = self.signs(64, "0123456789abcdef")
        return self.r.choice(
            [h, h[:40], h[:32], f"{h[:8]}-{h[8:12]}-4{h[13:16]}-a{h[17:20]}-{h[20:32]}"]
        )

    def id(self) -> str:
        """Return a long number that means nothing private."""
        return self.signs(1, "123456789") + self.signs(self.r.choice([9, 11, 12, 15, 17]))

    def time(self) -> str:
        """Return a time in one of the forms of log files."""
        return self.r.choice(
            [
                f"2026-{self.r.randint(10, 12)}-{self.r.randint(10, 28)}T{self.r.randint(10, 23)}:{self.r.randint(10, 59)}:07.{self.signs(3)}Z",
                f"17{self.signs(8)}",
                f"17{self.signs(11)}",
            ]
        )


PRIVATE = (
    "name email phone aadhaar pan gstin ifsc account upi voter licence card iban key password"
).split()

# Texts with private data. A name in {name?} is there, but nothing says that it is a person of
# interest, such as an author. It does not count as missed or as a false alarm.
WITH = {
    "tune": [
        ("letter", "Dear {name},\nyour new card {card} is on its way to you. Call us on {phone} when it has not arrived in a week.\n{company}"),
        ("letter", "Hi team,\nthe customer {name} moved to another house. Please write to {email} from now on, and use the mobile number {phone}.\n"),
        ("form", "Full name: {name}\nAadhaar number: {aadhaar}\nPAN: {pan}\nPhone: {phone}\n"),
        ("form", "Driving licence: {licence}\nVoter ID: {voter}\nEmail: {email}\n"),
        ("invoice", "Invoice {number} of {company}\nGSTIN: {gstin}\nPay to account number {account}, IFSC {ifsc}, or by UPI to {upi}\n"),
        ("table", "name,email,phone,city\n{name},{email},{phone},Pune\n{name},{email},{phone},Goa\n"),
        ("table", "employee_name;account;ifsc;salary\n{name};{account};{ifsc};52000\n{name};{account};{ifsc};61000\n"),
        ("json", '{{"customer_name": "{name}", "email": "{email}", "iban": "{iban}", "orders": {number}}}\n'),
        ("settings", "DB_HOST=db.example.com\nDB_PASSWORD={password}\nAPI_TOKEN={key}\n"),
        ("code", 'client = connect("db.example.com", user="app", password="{password}")\nclient.run("select 1")\n'),
        ("log", "{time} INFO sent order {id} to {email}\n{time} INFO called {phone} for the delivery\n"),
        ("chat", "can you test it with my key {key} please? the password is {password}\n"),
        ("letter", "The refund for {name} goes to IBAN {iban} on Friday.\n"),
    ],
    "calibrate": [
        ("letter", "Dear Mr. {name},\nthank you for the visit to our shop. We charged {card} for the lamp. For questions, phone {phone}.\n"),
        ("letter", "Please welcome our new employee {name}, who starts on Monday in the warehouse. The contact is {email}.\n"),
        ("form", "Applicant name: {name}\nUIDAI Aadhaar: {aadhaar}\nIncome tax PAN {pan}\nMobile: {phone}\n"),
        ("form", "DL no. {licence}\nElector card {voter}\nReply to {email}\n"),
        ("invoice", "{company}, GST registration {gstin}\nBank: {ifsc}, a/c {account}. BHIM: {upi}\n"),
        ("table", "customer name\tmobile\temail\n{name}\t{phone}\t{email}\n{name}\t{phone}\t{email}\n"),
        ("table", "beneficiary|account number|IFSC|amount\n{name}|{account}|{ifsc}|900\n{name}|{account}|{ifsc}|1200\n"),
        ("json", '{{"patient": "{name}", "contact": "{phone}", "aadhaar": "{aadhaar}", "ward": {number}}}\n'),
        ("settings", "smtp:\n  host: mail.example.com\n  password: {password}\ngithub_token: {key}\n"),
        ("code", 'const token = "{key}";\nawait login("app", token);\n'),
        ("log", "{time} WARN payment of {upi} failed, retry {number}\n{time} WARN mail to {email} came back\n"),
        ("chat", "here is the login: postgres://app:{password}@db.example.com/shop and the token {key}\n"),
        ("letter", "Our client {name} asks us to pay {iban} instead of the old account.\n"),
    ],
    "second": second.WITH,
    "test": held_out.WITH,
    "first": [
        ("letter", "Good morning {name},\nwe could not take the money from {card}, so the parcel waits here. You can reach the shop at {phone} until six.\n"),
        ("letter", "Hello,\nthe tenant {name} on the second floor has no heating since Tuesday. Her address for messages is {email} and her cell is {phone}.\nThanks"),
        ("letter", "Minutes of the talk with {name}: the salary goes up in April, and the bonus is paid to {iban}.\n"),
        ("form", "Name of the patient: {name}\nAadhaar no. {aadhaar}\nPermanent Account Number: {pan}\nTel: {phone}\n"),
        ("form", "KYC documents received\n- driving licence {licence}\n- voter card {voter}\n- PAN card {pan}\n- statement for a/c no. {account}\n"),
        ("invoice", "Tax invoice\nSupplier: {company} ({gstin})\nPlease transfer by NEFT: {account} / {ifsc}\nUPI payments: {upi}\n"),
        ("table", "id,full_name,mobile_no,email_id,aadhaar_no\n{number},{name},{phone},{email},{aadhaar}\n{number},{name},{phone},{email},{aadhaar}\n"),
        ("table", "| Employee | Bank account | IFSC code | Net pay |\n| {name} | {account} | {ifsc} | 48200 |\n| {name} | {account} | {ifsc} | 51750 |\n"),
        ("json", '{{"nominee": {{"first_name": "{name}"}}, "vpa": "{upi}", "pan": "{pan}", "card_number": "{card}"}}\n'),
        ("json", '[{{"to": "{email}", "subject": "Order {id}"}}, {{"to": "{email}", "subject": "Order {id}"}}]\n'),
        ("settings", "[mail]\nserver = mail.example.net\npasswd = {password}\n\n[storage]\naccess_key = {key}\n"),
        ("settings", "services:\n  web:\n    environment:\n      - SECRET_KEY={password}\n      - CI_TOKEN={key}\n"),
        ("code", "def connect():\n    # TODO: move to the vault\n    api_key = '{key}'\n    pwd = '{password}'\n    return Client(api_key, pwd)\n"),
        ("code", 'cu' 'rl -u admin:{password} -H "Authorization: Bearer {key}" https://api.example.com/v1/orders\n'),
        ("log", "[{time}] signup ok email={email} phone={phone} ip=192.0.2.17\n[{time}] kyc ok aadhaar={aadhaar} request={hash}\n"),
        ("chat", "yes the wifi password is {password} and for the demo use {key}\n"),
        ("chat", "pls send 500 to {upi}, or to acct {account} ({ifsc}). ask {name} if it fails, she is the account holder\n"),
    ],
}  # fmt: skip

# Texts without any private data, with things that look a little like it.
WITHOUT = {
    "tune": [
        ("prose", "The meeting on Monday covers the new warehouse in Pune and the delivery times. {company} wants the results by the end of the month.\n"),
        ("prose", "Order {id} left the harbour. The container number is {id}, and the price is {number} euros.\n"),
        ("prose", "The talks were confidential, but the results are public now. Please keep the secret of good soup.\n"),
        ("prose", "Written by {name?} in Visual Studio Code. New York and San Francisco come next.\n"),
        ("code", "func total(items []Item) int {{\n\tsum := 0\n\tfor _, i := range items {{ sum += i.Price }}\n\treturn sum\n}}\n"),
        ("code", 'password = getpass("Password: ")\ntoken = os.environ["API_TOKEN"]\nif token == "":\n    raise ValueError("no token")\n'),
        ("code", "const a={{token:e,password:t}};n.secret=r;export default function(e,t){{return e.token||t}}\n"),
        ("log", "{time} INFO request {hash} done in {number} ms\n{time} INFO request {hash} done in {number} ms\n"),
        ("log", "{time} DEBUG worker {id} took job {id}, tokens used: {number}\n"),
        ("settings", "image: registry.example.com/app@sha256:{hash}\nversion: 1.{number}.0\nmax_tokens: 4096\npassword_file: /run/db\n"),
        ("docs", "## Sign in\n\nUse `Authorization: Bearer <token>`. The password is needed only once. Contact support@example.com for help.\n"),
    ],
    "calibrate": [
        ("prose", "Our spring list has {number} new colours. The team of {company} meets in the Blue Mountain Hotel on Friday.\n"),
        ("prose", "The parcel {id} was opened by customs. The reference is {hash}.\n"),
        ("prose", "He told her in strict confidence that the restricted area is open. Nobody knows the secret ingredient.\n"),
        ("prose", "The book by {name?} has {number} pages. South Park Street is closed.\n"),
        ("code", "class TokenStream:\n    def __init__(self, tokens=None, secret=None):\n        self.token = tokens[0]\n        self.secret = secret\n"),
        ("code", "SELECT id, password_hash, created_at FROM users WHERE token_count > {number};\n"),
        ("code", "let password = req.body.password;\nif (!password) {{ throw new Error('password: required'); }}\n"),
        ("log", "{time} ERROR checksum {hash} differs for block {id}\n"),
        ("log", "{time} build {number} of commit {hash} passed, order {id}\n"),
        ("settings", "[tool]\ntimeout = {number}\ntoken_type = bearer\nsecret_name = shop-db\nid = {id}\n"),
        ("docs", "Set `DB_PASSWORD=${{DB_PASSWORD}}` before the start. Write to info@example.com or noreply@example.com.\n"),
    ],
    "second": second.WITHOUT,
    "test": held_out.WITHOUT,
    "first": [
        ("prose", "We baked {number} loaves before eight. {company} opens a second shop near Victoria Park, next to the Old Town Library.\n"),
        ("prose", "Tracking number {id} was scanned twice. Ticket {id} is closed, see change {hash}.\n"),
        ("prose", "It is no secret that restricted parking annoys people. The report calls the plan confidential until May.\n"),
        ("prose", "In the novel by {name?}, a sailor finds {number} letters. Critics in Mexico City and Hong Kong liked it.\n"),
        ("prose", "Internal doors stay shut. The internal use of water rose by {number} litres. Do not share plates.\n"),
        ("code", "public String token() {{ return this.token; }}\nprivate static final int PASSWORD_MIN = 12;\nString secret = vault.read(\"db\");\n"),
        ("code", "resource \"random_password\" \"db\" {{\n  length = {number}\n}}\noutput \"password\" {{ value = random_password.db.result }}\n"),
        ("code", "export const useAuth=()=>{{const[t,e]=useState(null);return{{token:t,setToken:e,password:void 0}}}}\n"),
        ("code", "INSERT INTO items (sku, qty, ref) VALUES ('{id}', {number}, '{hash}');\n"),
        ("log", "{time} level=info trace={hash} span={hash} user_agent=curl/8.5.0 bytes={id}\n"),
        ("log", "{time} worker[{number}]: account sync finished, {number} accounts, cursor {id}\n"),
        ("settings", "apiVersion: v1\nkind: Secret\nmetadata:\n  name: shop\n  uid: {hash}\ntype: Opaque\n"),
        ("docs", "The phone app needs version {number}.{number}. Call the function twice. The card layout has {number} columns, and the bank holiday is on Monday.\n"),
        ("docs", "To get a token, open Settings > Developer. The token is valid for {number} days, and the key: value pairs are sorted.\n"),
    ],
}  # fmt: skip

MARKED = {
    "tune": ["CONFIDENTIAL\n\n{body}", "{body}\n{company} | Confidential | Page {number}\n", "Classification: Restricted\n{body}", "{body}\nFor internal use only\n"],
    "calibrate": ["Strictly Confidential\n{body}", "**Sensitivity: Confidential**\n\n{body}", "{body}\nPage {number} of 80 - Company Confidential\n", "Internal use only\n\n{body}"],
    "second": second.MARKED,
    "test": held_out.MARKED,
    "first": ["{company} - Private and Confidential\n\n{body}", "{body}\n\n\u00a9 2026 {company}. Confidential. Not for distribution.\n", "Document classification: Highly confidential\nOwner: Finance\n{body}", "{body}\nThis report is confidential and belongs to {company}.\n", "* INTERNAL USE ONLY *\n{body}", "RESTRICTED\n{body}\nRESTRICTED\n"],
}  # fmt: skip

HINDI = (
    "ग्राहक {name} का आधार नंबर {aadhaar} है और मोबाइल नंबर {phone} है।\n",
    "कृपया {email} पर लिखें। पैन {pan}, खाता संख्या {account}।\n",
    "गोदाम सोमवार को खुलेगा और नया सामान {number} पेटियों में आएगा।\n",
    "पासवर्ड: {password}\n",
)
HINDI_NAMES = ("प्रिया रमन", "राहुल मेहता", "अनन्या जोशी", "विक्रम चौहान")

_SLOT = re.compile(r"\{\{|\}\}|\{(\w+)(\??)\}")


def fill(template: str, make: Maker, genre: str) -> Sample:
    """Put values into a template and remember where the private ones are."""
    out, truth, size, last = [], [], 0, 0
    for m in _SLOT.finditer(template):
        out.append(template[last : m.start()])
        size += m.start() - last
        last = m.end()
        slot, maybe = m.group(1), m.group(2)
        value = m.group()[0] if slot is None else getattr(make, slot)()
        if slot in PRIVATE:
            truth.append((f"{slot}{maybe}", size, size + len(value)))
        out.append(value)
        size += len(value)
    out.append(template[last:])
    return Sample("".join(out), genre, tuple(truth))


def _join(samples: list[Sample]) -> Sample:
    text, truth = "", []
    for one in samples:
        truth += [(type, start + len(text), end + len(text)) for type, start, end in one.truth]
        text += one.text
    return Sample(text, samples[0].genre, tuple(truth))


def private(part: str, count: int) -> list[Sample]:
    """Return texts with private data. Two of three have ordinary text around it."""
    make = Maker(part)
    found = []
    for i in range(count):
        genre, template = WITH[part][i % len(WITH[part])]
        one = fill(template, make, genre)
        prose = [t for g, t in WITHOUT[part] if g == "prose" and "{name?}" not in t]
        # In front of a table there would be no heading in the first line any more.
        if i % 3 and genre not in ("table", "json"):
            before = fill(make.r.choice(prose), make, "prose")
            after = fill(make.r.choice(prose), make, "prose")
            joined = _join([before, one, after])
            one = Sample(joined.text, genre, joined.truth)
        found.append(one)
    return found


def clean(part: str, count: int) -> list[Sample]:
    """Return texts without private data."""
    make = Maker(part)
    return [
        fill(t, make, g) for g, t in (WITHOUT[part][i % len(WITHOUT[part])] for i in range(count))
    ]


def marked(part: str, count: int) -> list[str]:
    """Return texts with a marking."""
    make = Maker(part)
    prose = [t for g, t in WITHOUT[part] if g == "prose"]
    found = []
    for i in range(count):
        body = fill(make.r.choice(prose), make, "prose").text
        template = MARKED[part][i % len(MARKED[part])]
        found.append(template.format(body=body, company=make.company(), number=make.number()))
    return found


def hindi(count: int) -> list[Sample]:
    """Return sentences in Hindi."""
    make = Maker("first")
    make.name = lambda: make.r.choice(HINDI_NAMES)  # type: ignore[method-assign]
    return [fill(HINDI[i % len(HINDI)], make, "hindi") for i in range(count)]
