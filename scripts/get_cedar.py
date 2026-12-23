"""Get Cedar's own command-line tool, which the policy tests compare Pharos with.

Run it with: py -3.11 scripts/get_cedar.py
It uses the standard library only. The program goes to guard/bin, which is not
committed. Pharos never ships or runs it.
"""

import hashlib
import io
import platform
import sys
import tarfile
import urllib.request
import zipfile
from pathlib import Path

VERSION = "4.16.0"
SOURCE = f"https://github.com/cedar-policy/cedar/releases/download/cedar-policy-cli-v{VERSION}/"
TARGET = Path(__file__).resolve().parents[1] / "guard/bin"
SIZE_LIMIT = 20_000_000  # bytes. The largest file has about 5 million

# The hashes are pinned here, so a changed file is refused.
FILES = {
    ("Windows", "AMD64"): (
        "cedar-policy-cli-x86_64-pc-windows-msvc.zip",
        "a955734410ec1a9202af8940ebdd16a83749d913fe8d68d05a24414163763223",
    ),
    ("Linux", "x86_64"): (
        "cedar-policy-cli-x86_64-unknown-linux-gnu.tar.xz",
        "2b059030fabe8c1580121fe112d5cef5751a4e46f78814fa24cebfd8b5250c59",
    ),
    ("Linux", "aarch64"): (
        "cedar-policy-cli-aarch64-unknown-linux-gnu.tar.xz",
        "1ee08a42b4be681650f6395175e235e9745e76cec33f3a99aa7b84edfdac0b83",
    ),
    ("Darwin", "x86_64"): (
        "cedar-policy-cli-x86_64-apple-darwin.tar.xz",
        "5ebcb4e371973ae16e86294bb49b396753a80b4961c3295381500ad9ea100045",
    ),
    ("Darwin", "arm64"): (
        "cedar-policy-cli-aarch64-apple-darwin.tar.xz",
        "737df97741cffecf6cdddca993ce1bd05eec270fad6d98ec19501b88ac531fd8",
    ),
}


def program(name: str, archive: bytes) -> bytes:
    """Return only the program from the archive. Nothing else is written to disk."""
    if name.endswith(".zip"):
        with zipfile.ZipFile(io.BytesIO(archive)) as files:
            return files.read("cedar.exe")
    with tarfile.open(fileobj=io.BytesIO(archive), mode="r:xz") as files:
        for member in files:
            if member.isfile() and Path(member.name).name == "cedar":
                return files.extractfile(member).read()
    raise ValueError(f"{name} holds no program named cedar")


def main() -> int:
    """Download, check and save the program for this machine."""
    machine = (platform.system(), platform.machine())
    if machine not in FILES:
        print(f"Cedar has no ready-made program for {machine}")
        return 1
    name, expected = FILES[machine]
    with urllib.request.urlopen(SOURCE + name, timeout=60) as answer:  # noqa: S310 - fixed https address
        archive = answer.read(SIZE_LIMIT + 1)
    if hashlib.sha256(archive).hexdigest() != expected:
        print(f"{name} does not have the expected hash, so it was not used")
        return 1
    TARGET.mkdir(exist_ok=True)
    path = TARGET / ("cedar.exe" if machine[0] == "Windows" else "cedar")
    path.write_bytes(program(name, archive))
    path.chmod(0o755)
    print(f"Saved Cedar {VERSION} as {path}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
