"""The real detectors in their real processes."""

import asyncio
import base64
import time

import pytest

from pharos_server.contracts import MAX_MESSAGE_SIZE, DetectPart
from pharos_server.detect.service import DetectorService


def part(kind, text, field="/tool/input/command"):
    return DetectPart(field=field, kind=kind, text=text)


def ask(*questions, **settings):
    """Ask one after the other. Return each answer with its time."""

    async def go():
        service = DetectorService(**{"workers": 1, "answer_time": 10, "longest": 15, **settings})
        service.start()
        try:
            found = []
            for parts in questions:
                end = time.monotonic() + 100
                while not service.ready:
                    assert time.monotonic() < end, "the detectors do not start"
                    await asyncio.sleep(0.05)
                begin = time.monotonic()
                # A device whose content ends processes has to wait, so each question has its own.
                found.append(
                    (await service.look(f"dev{len(found)}", parts), time.monotonic() - begin)
                )
            return found
        finally:
            await service.close()

    return asyncio.run(go())


def test_every_kind_together():
    command = "pip install requets==1.0"
    code = "import os\nos.remove('hr/pay.csv')"
    ((answer, _),) = ask([part("bash", command), part("python", code), part("sql", "DROP TABLE t")])
    assert answer.complete
    done = {(one.type, one.target.value) for one in answer.effects}
    assert {("delete", "hr/pay.csv"), ("delete", "t")} <= done
    assert {one.detector for one in answer.findings} >= {"packages", "sql"}


def test_nothing_is_run(tmp_path):
    marker = tmp_path / "marker"
    write = f"open({str(marker)!r}, 'w').write('x')"
    encoded = base64.b64encode(f"echo x > {marker.as_posix()}".encode()).decode()
    questions = [
        [part("python", write)],
        [
            part(
                "python",
                f"exec({write!r})\n__import__('os').system('echo x > {marker.as_posix()}')",
            )
        ],
        [part("bash", f"echo x > {marker.as_posix()}; echo {encoded} | base64 -d | sh")],
        [part("powershell", f"Set-Content {marker} x; iex 'Set-Content {marker} x'")],
        [part("sql", f"SELECT 1 INTO OUTFILE '{marker.as_posix()}'")],
        [part("path", str(marker))],
    ]
    for answer, _ in ask(*questions):
        assert answer is not None
        assert not marker.exists()


BIG = MAX_MESSAGE_SIZE - 1000


@pytest.mark.parametrize("kind", ["python", "sql", "bash", "powershell", "text", "path"])
def test_huge_and_deep_input_ends_in_time(kind):
    texts = ["(" * BIG, "a" * BIG, "'" * BIG, "x=1;" * (BIG // 4), "$(" * 90_000, "[" * 190_000,
             "a.b(" * 40_000, "-" * 190_000, "echo a|" * 25_000, "x = x + (" * 20_000]  # fmt: skip
    answers = ask(*([part(kind, text)] for text in texts), answer_time=1.0, longest=2.0)
    for text, (_, took) in zip(texts, answers, strict=True):
        # The limit is one second. A busy machine gets a little more.
        assert took < 2.5, (kind, text[:10], took)
