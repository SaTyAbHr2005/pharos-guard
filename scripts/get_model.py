"""Get the small model that says if a text seems to give orders to an agent.

Run it with: py -3.11 scripts/get_model.py
It uses the standard library only. The files go to server/models, which is not
committed. Without them the server works, but nobody looks for such orders.

The model is Horizon-Labs/prompt-injection-guard-small, Apache-2.0. Why this one:
docs/benchmarks/orders.md. The same addresses and hashes are in deploy/server.Dockerfile.
"""

import hashlib
import sys
import urllib.request
from pathlib import Path

REVISION = "e06f9626dc214338093993e1ac7a6bc687b1a555"
SOURCE = f"https://huggingface.co/Horizon-Labs/prompt-injection-guard-small/resolve/{REVISION}/"
TARGET = Path(__file__).resolve().parents[1] / "server/models/orders"
# The hashes are pinned here, so a changed file is refused.
FILES = {
    "model.onnx": (
        "onnx/model_quantized.onnx",
        "5e4511b71f5010358ea714c3dd829187f3c11f3dbbf7f59bf5746b74ed804ef7",
    ),
    "tokenizer.json": (
        "tokenizer.json",
        "d7b0f29200689f4cfd05500ca27aefde6b640efed487b8d9f8f7005beeac61b1",
    ),
    "LICENSE": ("LICENSE", "cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30"),
    "NOTICE": ("NOTICE", "5ffe2383027c7510933df2e7055440edde8c96b67b7a58fb477f9632c72b9c14"),
}


def fits(path: Path, expected: str) -> bool:
    """Say if this file is there and is the right one."""
    if not path.is_file():
        return False
    with path.open("rb") as file:
        return hashlib.file_digest(file, "sha256").hexdigest() == expected


def main() -> int:
    """Download what is missing, and check every file."""
    TARGET.mkdir(parents=True, exist_ok=True)
    for name, (source, expected) in FILES.items():
        path = TARGET / name
        if fits(path, expected):
            continue
        part = path.with_suffix(".part")
        with urllib.request.urlopen(SOURCE + source, timeout=60) as answer, part.open("wb") as file:  # noqa: S310 - fixed https address
            while block := answer.read(1 << 20):
                file.write(block)
        if not fits(part, expected):
            part.unlink()
            print(f"{name} does not have the expected hash, so it was not used")
            return 1
        part.replace(path)
    print(f"The model is in {TARGET}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
