"""Get AgentDojo, a public set of tasks and attacks for agents (MIT licence).

Run it with: py -3.11 scripts/get_agentdojo.py
It uses the standard library only. The files go to testbed/agentdojo, which is not
committed. A normal install would bring the programs of four vendors of models, and
older versions of other packages. Pharos needs none of them (D-059).
"""

import hashlib
import io
import shutil
import sys
import urllib.request
import zipfile
from pathlib import Path

VERSION = "0.1.35"
SOURCE = "https://files.pythonhosted.org/packages/ca/a0/371be72fdd08bbae0c3c5cd22e6b35390f35c9cbe189d14b72e49058bd4b/agentdojo-0.1.35-py3-none-any.whl"
SHA256 = "364bea4219716b716bf639f504d195943f7f6a5535d312ca41d7098704a2affd"
TARGET = Path(__file__).resolve().parents[1] / "testbed/agentdojo"
SIZE_LIMIT = 20_000_000  # bytes


def main() -> int:
    """Download, check and unpack it."""
    done = TARGET / f"{VERSION}.txt"
    if done.exists():
        print(f"AgentDojo {VERSION} is in {TARGET}")
        return 0
    with urllib.request.urlopen(SOURCE, timeout=60) as answer:  # noqa: S310 - fixed https address
        data = answer.read(SIZE_LIMIT + 1)
    if hashlib.sha256(data).hexdigest() != SHA256:
        print("The file does not have the expected hash, so it was not used")
        return 1
    shutil.rmtree(TARGET, ignore_errors=True)
    with zipfile.ZipFile(io.BytesIO(data)) as files:
        files.extractall(TARGET)  # the hash says that it is the file that was looked at
    done.write_text(SHA256 + "\n", encoding="utf-8")
    print(f"AgentDojo {VERSION} is in {TARGET}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
