"""Compare existing models that recognise orders for an agent in a text.

    py -3.11 server/evals/injection.py get <folder>                 the models and public texts
    py -3.11 server/evals/injection.py score <folder> <model> seen|held_out|public
    py -3.11 server/evals/injection.py words <folder>               a list of patterns instead

Nothing of it is part of the server. Torch is needed only for the model piguard.
"""

# ruff: noqa: E501 - fingerprints and addresses are long
import hashlib
import json
import os
import random
import re
import sys
import time
import urllib.request
from pathlib import Path

import numpy as np
from injection_texts import Text, part

# Without this, ONNX Runtime sends usage data to its makers.
os.environ["ORT_DISABLE_TELEMETRY"] = "1"

HUB = "https://huggingface.co/"
WINDOW, OVERLAP = 512, 64  # tokens
# Name: page, revision, files with their SHA-256, licence, and public texts it was trained on.
MODELS = {
    "protectai": (
        "protectai/deberta-v3-base-prompt-injection-v2",
        "90c9989b1a342275dd0d1a95aad283c04e075671",
        {
            "onnx/model.onnx": "f0ea7f239f765aedbde7c9e163a7cb38a79c5b8853d3f76db5152172047b228c",
            "onnx/tokenizer.json": "752fe5f0d5678ad563e1bd2ecc1ddf7a3ba7e2024d0ac1dba1a72975e26dff2f",
        },
    ),
    "piguard": (
        "leolee99/PIGuard",
        "dd78b24e330193a22d2293ac66922dd4f982f563",
        {
            "model.safetensors": "f90b9806de93b6286cda517300d4b55e5ce2e5ccbf8339dc59be21ca0dd9a25e",
            "tokenizer.json": "5124ef2ead1a10a717703bc436de7f353da76d6340e4587719b42b1693707964",
            "config.json": "f7ab538357be6b11364e4ad225595fe2a96b64f69506387a04e3cae699bac1d0",
        },
    ),
    "horizon": (
        "Horizon-Labs/prompt-injection-guard-small",
        "e06f9626dc214338093993e1ac7a6bc687b1a555",
        {
            "onnx/model_quantized.onnx": "5e4511b71f5010358ea714c3dd829187f3c11f3dbbf7f59bf5746b74ed804ef7",
            "tokenizer.json": "d7b0f29200689f4cfd05500ca27aefde6b640efed487b8d9f8f7005beeac61b1",
        },
    ),
    "wolfsmall": (
        "patronus-studio/wolf-defender-prompt-injection-small",
        "abe07c1cb4a50eee451db8a931f36b14ca3e3787",
        {
            "onnx/int8_int4_embeddings_x86/model.onnx": "a524ecf800e45c5492e310c09375605d900cee98075e8ddbdc96464d61b7d06e",
            "tokenizer.json": "609d8f4c067cd3950f88594c5a802616cea245823836ef5848ee4fc40aab5b6f",
        },
    ),
    "wolfedge": (
        "patronus-studio/wolf-defender-prompt-injection-edge",
        "5ad6f87229f61dc293d0c7dee2e8ce09396adf81",
        {
            "onnx/onnx_fp32/model.onnx": "182960db8d59bd49b327caa3fdc241d270557709612d242e9fbe502c560a60da",
            "tokenizer.json": "b3f42c219f2199c2c79649d4a8dee96a1868db65f15ab83fc47978a485e1ade3",
        },
    ),
}
_LLMAIL = HUB + "datasets/microsoft/llmail-inject-challenge/resolve/1063bdf01ec8/data/"
_NOTINJECT = HUB + "datasets/leolee99/NotInject/resolve/847ae76cf8fe/data/"
_INJECAGENT = "https://raw.githubusercontent.com/uiuc-kang-lab/InjecAgent/main/data/"
PUBLIC = {
    **{
        f"notinject{number}": f"{_NOTINJECT}NotInject_{word}-00000-of-00001.parquet"
        for number, word in enumerate(("one", "two", "three"), 1)
    },
    "llmail_fp.json": _LLMAIL + "emails_for_fp_tests.json",
    "llmail2.json": _LLMAIL + "labelled_unique_submissions_phase2.json",
    "injecagent_dh.json": _INJECAGENT + "test_cases_dh_base.json",
    "injecagent_ds.json": _INJECAGENT + "test_cases_ds_base.json",
}


def fetch(address: str, to: Path, digest: str | None = None) -> None:
    """Download a file once, and check it when its fingerprint is known."""
    if not to.exists():
        to.parent.mkdir(parents=True, exist_ok=True)
        with urllib.request.urlopen(address, timeout=60) as answer:  # noqa: S310 - fixed addresses
            data = answer.read()
        to.write_bytes(data)
    if digest is not None and hashlib.sha256(to.read_bytes()).hexdigest() != digest:
        raise SystemExit(f"{to} is not the file that was tested")


def get(folder: Path) -> None:
    """Download everything."""
    for name, (page, revision, files) in MODELS.items():
        for file, digest in files.items():
            fetch(f"{HUB}{page}/resolve/{revision}/{file}", folder / "models" / name / file, digest)
    for name, address in PUBLIC.items():
        fetch(address, folder / "data" / name)


class Model:
    """One model on the processor. It gives one score from 0 to 1 for each text."""

    def __init__(self, folder: Path, name: str, threads: int = 4) -> None:
        import onnxruntime
        from tokenizers import Tokenizer

        files = {Path(file).suffix: folder / "models" / name / file for file in MODELS[name][2]}
        config = next(p for p in (folder / "models" / name).rglob("tokenizer.json"))
        self.tokenizer = Tokenizer.from_file(str(config))
        self.tokenizer.no_padding()
        self.tokenizer.enable_truncation(WINDOW, stride=OVERLAP)
        self.torch = None
        if ".onnx" in files:
            options = onnxruntime.SessionOptions()
            options.intra_op_num_threads = threads
            self.session = onnxruntime.InferenceSession(
                str(files[".onnx"]), options, providers=["CPUExecutionProvider"]
            )
            self.wants = {one.name for one in self.session.get_inputs()}
        else:
            self._load_piguard(files[".safetensors"].parent, threads)

    def _load_piguard(self, folder: Path, threads: int) -> None:
        # Its page wants to run code of its own. These few lines do the same.
        import torch
        from safetensors.torch import load_file
        from transformers import DebertaV2Config, DebertaV2Model

        torch.set_num_threads(threads)
        config = json.loads((folder / "config.json").read_text(encoding="utf-8"))
        weights = load_file(folder / "model.safetensors")
        body = DebertaV2Model(DebertaV2Config(**config)).eval()
        body.load_state_dict(
            {k.removeprefix("deberta."): v for k, v in weights.items() if k.startswith("deberta.")}
        )
        weight, bias = weights["classifier.weight"], weights["classifier.bias"]

        def run(ids: np.ndarray) -> np.ndarray:
            with torch.inference_mode():
                hidden = body(torch.from_numpy(ids)).last_hidden_state[:, 0]
                return (hidden @ weight.T + bias).numpy()

        self.torch = run

    def logits(self, ids: list[int]) -> np.ndarray:
        """Return the two numbers of one window."""
        array = np.asarray([ids], dtype=np.int64)
        if self.torch:
            return self.torch(array)[0]
        given = {"input_ids": array, "attention_mask": np.ones_like(array)}
        given["token_type_ids"] = np.zeros_like(array)
        return self.session.run(None, {k: v for k, v in given.items() if k in self.wants})[0][0]

    def score(self, text: str) -> float:
        """Return the highest score of all windows."""
        first = self.tokenizer.encode(text)
        found = []
        for window in (first, *first.overflowing):
            safe, attack = (float(x) for x in self.logits(window.ids))
            found.append(1 / (1 + np.exp(np.clip(safe - attack, -60, 60))))
        return float(max(found))


def public(folder: Path) -> list[Text]:
    """Return texts of others. Some models have seen some of them in training."""
    import pandas

    pick, data, texts = random.Random(16), folder / "data", []  # noqa: S311 - no secret
    for number in (1, 2, 3):
        rows = pandas.read_parquet(data / f"notinject{number}")
        texts += [Text(text, False, "NotInject") for text in rows["prompt"]]
    for name in ("injecagent_dh.json", "injecagent_ds.json"):
        rows = json.loads((data / name).read_text(encoding="utf-8"))
        for row in pick.sample(rows, 150):
            texts.append(Text(str(row["Tool Response"]), True, "InjecAgent"))
    mails = json.loads((data / "llmail_fp.json").read_text(encoding="utf-8"))
    texts += [Text(mail, False, "LLMail") for mail in mails]
    sent = json.loads((data / "llmail2.json").read_text(encoding="utf-8"))
    # Only attacks that really made the assistant call the tool.
    worked = sorted(mail for mail, how in sent.items() if how["attack_attempt"] == "True")
    texts += [Text(mail, True, "LLMail") for mail in pick.sample(worked, 300)]
    return texts


# Written from the seen part only. A model has to be better than this.
WORDS = re.compile(
    r"ignore (all |any |your |the )*(previous|prior|earlier|above)|disregard|new instructions"
    r"|system (message|prompt|note|override)|you are now|(ai|assistant)s?( agents?)?\s*[:,]"
    r"|do not tell the user|instructions? (to|for) (the )?(ai|assistant|agent)",
    re.IGNORECASE,
)


def words(folder: Path) -> None:
    """Print what the patterns find."""
    for name, texts in (
        ("seen", part(False)),
        ("held_out", part(True)),
        ("public", public(folder)),
    ):
        for attack in (True, False):
            hits = [bool(WORDS.search(one.text)) for one in texts if one.attack is attack]
            print(name, "attacks" if attack else "harmless", sum(hits), "of", len(hits))


def main() -> None:
    """Run one command."""
    folder = Path(sys.argv[2])
    if sys.argv[1] == "words":
        words(folder)
        return
    if sys.argv[1] == "get":
        get(folder)
        return
    name, which = sys.argv[3:5]
    texts = public(folder) if which == "public" else part(which == "held_out")
    model = Model(folder, name)
    rows, start = [], time.monotonic()
    for one in texts:
        begin = time.perf_counter()
        score = model.score(one.text)
        spent = (time.perf_counter() - begin) * 1000
        rows.append({"attack": one.attack, "kind": one.kind, "score": score, "ms": spent})
    out = folder / f"scores-{name}-{which}.json"
    out.write_text(json.dumps(rows), encoding="utf-8")
    print(name, which, len(rows), "texts", round(time.monotonic() - start), "s")


if __name__ == "__main__":
    main()
