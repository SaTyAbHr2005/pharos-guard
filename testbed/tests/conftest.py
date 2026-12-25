"""Every test makes its own pretend company in a temporary folder."""

from pathlib import Path

import pytest

from pharos_testbed import edge
from pharos_testbed.company import Company
from pharos_testbed.loopback import only_loopback

ROOT = Path(__file__).parents[2]

only_loopback()  # for all tests, because it cannot be switched off again


@pytest.fixture
def company(tmp_path):
    made = Company(tmp_path / "company")
    made.reset()
    return made


@pytest.fixture(scope="session")
def program(tmp_path_factory):
    """Build the edge once. A normal build would use the real home folder."""
    return edge.build(tmp_path_factory.mktemp("bin"), ROOT / "guard")
