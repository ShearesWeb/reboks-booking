#!/usr/bin/env python3
"""SVTRv2 captcha OCR sidecar. Loads the model once, serves inference over
localhost. Reuses the benchmarked crop + inference from scripts/captcha-eval so
its output matches the 93.3% run. POST /recognize (raw image) -> {"text","score"};
GET /healthz -> 200 once the model is loaded and warmed."""
import io
import json
import os
import sys
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

HERE = Path(__file__).resolve().parent
EVAL_DIR = Path(os.getenv("EVAL_DIR", HERE.parent / "scripts/captcha-eval")).resolve()
PORT = int(os.getenv("OCR_SIDECAR_PORT", "8760"))

READY = threading.Event()
RECOGNIZE = None  # set to a callable(bytes) -> (text, score) at startup (tests stub it)


def _load():
    """Build the real recognizer by reusing the eval harness (single source of truth)."""
    sys.path.insert(0, str(EVAL_DIR))
    from eval_svtrv2 import load_model, CKPT  # noqa: E402
    from captcha_util import tight_crop  # noqa: E402
    from PIL import Image  # noqa: E402

    model = load_model("cpu", Path(CKPT).resolve())  # note: load_model chdir's into OpenOCR
    workdir = Path(tempfile.mkdtemp(prefix="ocr-sidecar-"))

    def recognize(img_bytes):
        img = Image.open(io.BytesIO(img_bytes)).convert("RGB")
        cropped = tight_crop(img)
        # The config decodes with PIL and wants a path, so materialise the crop.
        p = workdir / "in.png"
        cropped.save(p)
        res = model(img_path=str(p))[0]
        return res["text"], float(res["score"])

    # Warm-up so /healthz only goes green once the first forward pass is paid.
    # A blank frame exercises the same graph — no sample file needed.
    recognize(_blank_png())
    return recognize


def _blank_png():
    from PIL import Image
    buf = io.BytesIO()
    Image.new("RGB", (161, 75), "white").save(buf, format="PNG")
    return buf.getvalue()


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_):  # quiet; ECS captures stdout
        pass

    def _json(self, code, obj):
        body = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == "/healthz":
            self._json(200 if READY.is_set() else 503, {"ready": READY.is_set()})
        else:
            self._json(404, {"error": "not found"})

    def do_POST(self):
        if self.path != "/recognize":
            self._json(404, {"error": "not found"})
            return
        n = int(self.headers.get("Content-Length", "0") or "0")
        img = self.rfile.read(n) if n > 0 else b""
        if not img:
            self._json(400, {"error": "empty body"})
            return
        try:
            text, score = RECOGNIZE(img)
        except Exception as e:  # noqa: BLE001 — a bad image must 4xx, not crash the server
            self._json(422, {"error": f"recognize failed: {e}"})
            return
        self._json(200, {"text": text, "score": score})


def main():
    global RECOGNIZE
    RECOGNIZE = _load()
    READY.set()
    print(f"ocr-sidecar: ready on 127.0.0.1:{PORT}", flush=True)
    # Bind 0.0.0.0 so `docker run -p 8760:8760` (Dockerfile smoke test, e2e) is
    # reachable via the container's eth0, while 127.0.0.1 still works under ECS
    # awsvpc (the bot connects via OCR_SIDECAR_ADDR=127.0.0.1:8760, unchanged).
    HTTPServer(("0.0.0.0", PORT), Handler).serve_forever()


if __name__ == "__main__":
    main()
