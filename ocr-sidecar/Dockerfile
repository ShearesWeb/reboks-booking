# ocr-sidecar/Dockerfile — build context = repo root (needs scripts/captcha-eval).
FROM python:3.12-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    git curl unzip libgl1 libglib2.0-0 && rm -rf /var/lib/apt/lists/*

WORKDIR /app
# Bring in the eval harness (inference source of truth) + the sidecar server.
COPY scripts/captcha-eval /app/scripts/captcha-eval
COPY ocr-sidecar /app/ocr-sidecar

# Reuse the eval harness's pinned setup: venv + OpenOCR clone + checkpoint + samples.
# gdown pulls the checkpoint from Google Drive at build time.
RUN cd /app/scripts/captcha-eval && ./setup.sh

ENV EVAL_DIR=/app/scripts/captcha-eval \
    OCR_SIDECAR_PORT=8760
EXPOSE 8760
# Use the venv the setup built.
CMD ["/app/scripts/captcha-eval/.venv/bin/python", "/app/ocr-sidecar/server.py"]
