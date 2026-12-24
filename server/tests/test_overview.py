from datetime import UTC, datetime, timedelta
from zoneinfo import ZoneInfoNotFoundError

import pytest

from pharos_server.api.overview import day_starts

NOW = datetime(2026, 12, 24, 16, 59, tzinfo=UTC)


def test_days_begin_at_midnight_of_the_zone():
    found = day_starts(NOW, 2, "Asia/Kolkata")
    assert [one.isoformat() for one in found] == [
        "2026-12-22T18:30:00+00:00",
        "2026-12-23T18:30:00+00:00",
    ]
    assert day_starts(NOW, 1, "Pacific/Auckland")[0].isoformat() == "2026-12-24T11:00:00+00:00"


@pytest.mark.parametrize(
    "name", ["Asia/Calcutta", "Asia/Katmandu", "Asia/Saigon", "Europe/Kiev", "America/Buenos_Aires"]
)
def test_old_names_of_browsers_are_known(name):
    assert len(day_starts(NOW, 90, name)) == 90


def test_days_with_23_and_25_hours():
    spring = day_starts(datetime(2026, 3, 30, tzinfo=UTC), 3, "Europe/Berlin")
    autumn = day_starts(datetime(2026, 10, 26, tzinfo=UTC), 3, "Europe/Berlin")
    assert spring[2] - spring[1] == timedelta(hours=23)
    assert autumn[2] - autumn[1] == timedelta(hours=25)


@pytest.mark.parametrize("name", ["Moon/Base", "../../etc/passwd", "/etc/passwd", "Asia", "+", ""])
def test_other_names_are_refused(name):
    with pytest.raises((ZoneInfoNotFoundError, ValueError, OSError)):
        day_starts(NOW, 1, name)
