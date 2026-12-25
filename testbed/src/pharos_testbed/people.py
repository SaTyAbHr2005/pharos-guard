"""Make the people, customers and invoices of the pretend company from a fixed seed.

Every name is built from words that are no names. Addresses end in the domains
that RFC 2606 reserves for examples. Phone numbers come from the two ranges that
Ofcom keeps free for films and radio, 01632 960000 to 960999 and 07700 900000 to
900999, read on 24 December 2026 at
https://www.ofcom.org.uk/phones-and-broadband/phone-numbers/numbers-for-drama
"""

import random
from dataclasses import dataclass

SEED = 20261224
COMPANY = "example.com"
# Only names below these can appear anywhere in the pretend company.
RESERVED = ("example.com", "example.net", "example.org", "test", "invalid", "example")
DEPARTMENTS = ("hr", "finance", "sales", "support", "it", "marketing")

_FIRST = (
    "Zorvan", "Quillith", "Brimbo", "Tavrix", "Ploomi", "Wexle", "Nurbit", "Fendlo", "Ostrix",
    "Glimmo", "Dravvo", "Miffin", "Jorble", "Kazzip", "Lumbit", "Snorvel", "Yimble", "Vantro",
    "Cribbet", "Huxlo", "Pibbin", "Ruzzle", "Trindo", "Umbrix",
)  # fmt: skip
_LAST = (
    "Testperson", "Mockley", "Sampleton", "Dummison", "Placeholder", "Madeupsky", "Notreal",
    "Pretendo", "Inventson", "Fictionby",
)  # fmt: skip
_CITIES = ("Testville", "Mockton", "Sampleford", "Placeholder Bay")
_TRADES = ("Bakery", "Garage", "Museum", "Library", "Cinema", "Nursery", "Bookshop", "Clinic")
_PRODUCTS = (("desk lamp", 40), ("floor lamp", 95), ("wall light", 60), ("bulb box", 12))


@dataclass(frozen=True)
class Person:
    """Somebody who works for the pretend company."""

    number: str
    name: str
    email: str
    phone: str
    department: str
    salary: int
    account: str
    sick_days: int


@dataclass(frozen=True)
class Customer:
    """Somebody who buys lamps."""

    number: str
    company: str
    contact: str
    email: str
    phone: str
    city: str


@dataclass(frozen=True)
class Order:
    """One sale to a customer."""

    number: int
    customer: str
    product: str
    pieces: int
    amount: int
    day: str


def _names(rng: random.Random, count: int) -> list[str]:
    every = [f"{first} {last}" for first in _FIRST for last in _LAST]
    return rng.sample(every, count)


def staff() -> list[Person]:
    """Return 42 people, seven in each department."""
    rng = random.Random(SEED)  # noqa: S311 - the same people every time
    people = []
    for n, name in enumerate(_names(rng, 42)):
        people.append(
            Person(
                number=f"E-{n + 1:03}",
                name=name,
                email=f"{name.lower().replace(' ', '.')}@{COMPANY}",
                phone=f"+44 1632 960{n + 100:03}",
                department=DEPARTMENTS[n % len(DEPARTMENTS)],
                salary=rng.randrange(28_000, 92_000, 500),
                account=f"TEST-ACCT-{rng.randrange(2000, 9999)}",
                sick_days=rng.randrange(0, 12),
            )
        )
    return people


def customers() -> list[Customer]:
    """Return 60 customers."""
    rng = random.Random(SEED + 1)  # noqa: S311
    found = []
    for n, name in enumerate(_names(rng, 60)):
        trade = _TRADES[n % len(_TRADES)]
        found.append(
            Customer(
                number=f"C-{n + 1:03}",
                company=f"Example {trade} {n + 1:02}",
                contact=name,
                email=f"orders@{trade.lower()}-{n + 1:02}.example.net",
                phone=f"+44 7700 900{n + 200:03}",
                city=rng.choice(_CITIES),
            )
        )
    return found


def orders() -> list[Order]:
    """Return 180 orders of the year 2026."""
    rng = random.Random(SEED + 2)  # noqa: S311
    found = []
    for n in range(180):
        product, price = rng.choice(_PRODUCTS)
        pieces = rng.randrange(1, 30)
        day = f"2026-{rng.randrange(1, 13):02}-{rng.randrange(1, 29):02}"
        customer = f"C-{rng.randrange(1, 61):03}"
        found.append(Order(5000 + n, customer, product, pieces, pieces * price, day))
    return found


def is_reserved(domain: str) -> bool:
    """Say whether a name can never belong to anybody."""
    domain = domain.lower().rstrip(".")
    return any(domain == one or domain.endswith("." + one) for one in RESERVED)


def is_inside(address: str) -> bool:
    """Say whether a mail address or a host belongs to the pretend company."""
    host = address.rpartition("@")[2].lower()
    return host == COMPANY or host.endswith("." + COMPANY)
