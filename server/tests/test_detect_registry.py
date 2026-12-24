import re

from pharos_server.detect.base import Report
from pharos_server.detect.registry import detectors


def test_every_detector_has_what_the_service_needs():
    for one in detectors():
        assert re.fullmatch(r"[a-z][a-z0-9_]*", one.name)
        assert re.fullmatch(r"\d+\.\d+\.\d+", one.version)
        assert one.kinds <= {"text", "bash", "powershell", "python", "sql", "path"}
    assert Report().complete is True
