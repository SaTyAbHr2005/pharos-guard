"""The example from the README."""

import subprocess
import sys
from pathlib import Path

HERE = Path(__file__).parents[1]

CODE = """
import runpy, sys
from pathlib import Path
sys.path.insert(0, sys.argv[1])
import pharos_guard._edge
pharos_guard._edge._home = lambda: Path(sys.argv[2])  # never the real home folder
runpy.run_path(sys.argv[3], run_name="__main__")
"""


def test_example(machine):
    example = HERE / "examples/office_agent.py"
    done = subprocess.run(  # noqa: S603
        [sys.executable, "-c", CODE, str(HERE / "src"), str(machine.home), str(example)],
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert done.returncode == 0, done.stderr
    assert "send_email started for team@example.com" in done.stdout
    assert "find_customer started" in done.stdout
    assert "send_email started for someone@example.net" not in done.stdout
    assert "Answer (error)" in done.stdout
    print(done.stdout)
