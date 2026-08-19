# ocr-sidecar/test_parity.py
# Skips unless the eval harness venv/model/samples exist (setup.sh done).
import sys
from pathlib import Path

import pytest

HERE = Path(__file__).resolve().parent
EVAL = (HERE.parent / "scripts/captcha-eval").resolve()
sys.path.insert(0, str(EVAL))

pytestmark = pytest.mark.skipif(
    not (EVAL / "ckpt/svtrv2_b_en/best.pth").exists() or not (EVAL / "data/raw").exists(),
    reason="model/samples not set up (run ocr-sidecar/setup.sh)",
)


def test_sidecar_reproduces_benchmark_9333():
    import server
    server.RECOGNIZE = server._load()  # the REAL recognizer

    from captcha_util import label_of, list_images, score_row, summarize
    rows = []
    for p in list_images(EVAL / "data/raw"):
        gt = label_of(p)
        text, score = server.RECOGNIZE(p.read_bytes())
        row = {"gt": gt, "pred": text, "score": score, "file": p.name}
        row.update(score_row(gt, text))
        rows.append(row)
    summary = summarize(rows)
    assert summary["exact_match"] == 93.33, summary  # the benchmarked figure
    assert summary["total_edit_distance"] == 1, summary  # the single 0/O miss
