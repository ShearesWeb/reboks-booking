"""Captcha CNN trainer — runs as a Fargate task on a weekly schedule.

Flow: count labeled samples in S3 → skip unless TRAIN_THRESHOLD new ones have
accumulated since the last train → download → train a fixed-length per-position
classifier → export model.onnx → upload it + an updated marker back to S3.

The model and preprocessing here MUST match the inference side (ocr.ts /
onnxruntime-node): greyscale, resize to IMG_H x IMG_W, /255, output
[1, NUM_POS, NUM_CLASSES] (argmax per position, index 0 = blank/pad).

This is a working scaffold — tune architecture/epochs against real samples.
"""
import io
import json
import os
import string
import sys

import boto3
import numpy as np
from PIL import Image

import torch
import torch.nn as nn
from torch.utils.data import DataLoader, Dataset, random_split

# ── Config (env-overridable) ──────────────────────────────────────────────
BUCKET = os.environ["CAPTCHA_LOG_S3_BUCKET"]
PREFIX = os.environ.get("CAPTCHA_LOG_S3_PREFIX", "captcha")
MODEL_KEY = os.environ.get("MODEL_S3_KEY", "models/model.onnx")
MARKER_KEY = os.environ.get("MARKER_S3_KEY", "models/last_trained.json")
THRESHOLD = int(os.environ.get("TRAIN_THRESHOLD", "500"))
EPOCHS = int(os.environ.get("TRAIN_EPOCHS", "30"))
BATCH = int(os.environ.get("TRAIN_BATCH", "64"))
IMG_H = int(os.environ.get("TRAIN_IMG_H", "64"))
IMG_W = int(os.environ.get("TRAIN_IMG_W", "192"))
NUM_POS = int(os.environ.get("TRAIN_MAX_LEN", "6"))

CHARSET = string.ascii_uppercase + string.ascii_lowercase + string.digits  # 62
BLANK = 0                       # index 0 is the pad/blank class
CHAR_TO_IDX = {c: i + 1 for i, c in enumerate(CHARSET)}
IDX_TO_CHAR = {i + 1: c for i, c in enumerate(CHARSET)}
NUM_CLASSES = len(CHARSET) + 1  # 63

s3 = boto3.client("s3", region_name=os.environ.get("AWS_REGION"))


# ── S3 helpers ─────────────────────────────────────────────────────────────
def list_sample_keys() -> list[str]:
    keys: list[str] = []
    paginator = s3.get_paginator("list_objects_v2")
    for page in paginator.paginate(Bucket=BUCKET, Prefix=f"{PREFIX}/"):
        for obj in page.get("Contents", []):
            if obj["Key"].endswith(".png"):
                keys.append(obj["Key"])
    return keys


def read_marker_count() -> int:
    try:
        obj = s3.get_object(Bucket=BUCKET, Key=MARKER_KEY)
        return int(json.loads(obj["Body"].read()).get("count", 0))
    except Exception:
        return 0


def label_from_key(key: str) -> str | None:
    name = key.rsplit("/", 1)[-1]            # Ai2wL__cdf3cefe.png
    label = name.split("__", 1)[0]
    if not label or len(label) > NUM_POS:
        return None
    if any(c not in CHAR_TO_IDX for c in label):
        return None
    return label


# ── Dataset ─────────────────────────────────────────────────────────────────
def preprocess(png_bytes: bytes) -> np.ndarray:
    # BILINEAR matches the inference side (jimp default) — keep them in sync.
    img = Image.open(io.BytesIO(png_bytes)).convert("L").resize((IMG_W, IMG_H), Image.BILINEAR)
    arr = np.asarray(img, dtype=np.float32) / 255.0
    return arr[None, :, :]  # [1, H, W]


def encode_label(label: str) -> np.ndarray:
    out = np.full((NUM_POS,), BLANK, dtype=np.int64)
    for i, c in enumerate(label):
        out[i] = CHAR_TO_IDX[c]
    return out


class CaptchaSet(Dataset):
    def __init__(self, samples: list[tuple[np.ndarray, np.ndarray]]):
        self.samples = samples

    def __len__(self) -> int:
        return len(self.samples)

    def __getitem__(self, i: int):
        x, y = self.samples[i]
        return torch.from_numpy(x), torch.from_numpy(y)


# ── Model: CNN → per-position softmax over NUM_CLASSES ───────────────────────
class CaptchaNet(nn.Module):
    def __init__(self):
        super().__init__()
        self.features = nn.Sequential(
            nn.Conv2d(1, 32, 3, padding=1), nn.BatchNorm2d(32), nn.ReLU(), nn.MaxPool2d(2),
            nn.Conv2d(32, 64, 3, padding=1), nn.BatchNorm2d(64), nn.ReLU(), nn.MaxPool2d(2),
            nn.Conv2d(64, 128, 3, padding=1), nn.BatchNorm2d(128), nn.ReLU(), nn.MaxPool2d(2),
        )
        feat = 128 * (IMG_H // 8) * (IMG_W // 8)
        self.head = nn.Sequential(
            nn.Flatten(), nn.Linear(feat, 512), nn.ReLU(), nn.Dropout(0.3),
            nn.Linear(512, NUM_POS * NUM_CLASSES),
        )

    def forward(self, x):
        x = self.head(self.features(x))
        return x.view(-1, NUM_POS, NUM_CLASSES)


def train(samples: list[tuple[np.ndarray, np.ndarray]]) -> CaptchaNet:
    ds = CaptchaSet(samples)
    n_val = max(1, len(ds) // 10)
    tr, va = random_split(ds, [len(ds) - n_val, n_val])
    tl = DataLoader(tr, batch_size=BATCH, shuffle=True)
    vl = DataLoader(va, batch_size=BATCH)

    model = CaptchaNet()
    opt = torch.optim.Adam(model.parameters(), lr=1e-3)
    loss_fn = nn.CrossEntropyLoss()

    for epoch in range(EPOCHS):
        model.train()
        for x, y in tl:
            opt.zero_grad()
            out = model(x)  # [B, POS, CLS]
            loss = loss_fn(out.reshape(-1, NUM_CLASSES), y.reshape(-1))
            loss.backward()
            opt.step()

        model.eval()
        exact = total = 0
        with torch.no_grad():
            for x, y in vl:
                pred = model(x).argmax(-1)
                exact += (pred == y).all(dim=1).sum().item()
                total += x.size(0)
        print(f"epoch {epoch + 1}/{EPOCHS}  val_exact={exact}/{total}", flush=True)
    return model


def export_onnx(model: CaptchaNet, path: str) -> None:
    model.eval()
    dummy = torch.zeros(1, 1, IMG_H, IMG_W)
    torch.onnx.export(
        model, dummy, path,
        input_names=["image"], output_names=["logits"],
        dynamic_axes={"image": {0: "batch"}, "logits": {0: "batch"}},
        opset_version=17,
    )


def main() -> int:
    keys = list_sample_keys()
    total, last = len(keys), read_marker_count()
    new = total - last
    print(f"samples total={total} last_trained={last} new={new} threshold={THRESHOLD}", flush=True)
    if new < THRESHOLD:
        print("below threshold — skipping training", flush=True)
        return 0

    samples: list[tuple[np.ndarray, np.ndarray]] = []
    for key in keys:
        label = label_from_key(key)
        if label is None:
            continue
        body = s3.get_object(Bucket=BUCKET, Key=key)["Body"].read()
        try:
            samples.append((preprocess(body), encode_label(label)))
        except Exception:
            continue
    print(f"usable samples: {len(samples)}", flush=True)
    if len(samples) < THRESHOLD:
        print("too few usable samples after filtering — skipping", flush=True)
        return 0

    model = train(samples)

    out_path = "/tmp/model.onnx"
    export_onnx(model, out_path)
    with open(out_path, "rb") as f:
        s3.put_object(Bucket=BUCKET, Key=MODEL_KEY, Body=f.read(), ContentType="application/octet-stream")
    s3.put_object(
        Bucket=BUCKET, Key=MARKER_KEY,
        Body=json.dumps({"count": total, "samples": len(samples)}).encode(),
        ContentType="application/json",
    )
    print(f"uploaded {MODEL_KEY} and {MARKER_KEY} (trained on {len(samples)} samples)", flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
