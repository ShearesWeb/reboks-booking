#!/usr/bin/env bash
# Prepare the sidecar to run locally by reusing the eval harness's setup
# (OpenOCR clone + checkpoint + venv + samples). Idempotent.
set -euo pipefail
cd "$(dirname "$0")"
( cd ../scripts/captcha-eval && ./setup.sh )   # builds .venv, ckpt, vendor, data
ln -sfn ../scripts/captcha-eval/.venv .venv     # reuse the same venv
echo "ocr-sidecar: ready. Run: ./.venv/bin/python -m pytest test_parity.py -v"
