import { readFile } from "node:fs/promises";
import Jimp from "jimp";
import * as ort from "onnxruntime-node";
import { S3Client, GetObjectCommand } from "@aws-sdk/client-s3";
import type { CaptchaOcr } from "../api/booking.js";

// These MUST match train/train.py (preprocess + label encoding), or the model
// reads garbage. charset = 62 alnum; class 0 is the blank/pad position.
const CHARSET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789";
const IMG_H = 64;
const IMG_W = 192;
const NUM_POS = 6;
const NUM_CLASSES = CHARSET.length + 1; // 63

async function loadModelBytes(): Promise<Uint8Array | null> {
  const localPath = process.env.CAPTCHA_MODEL_PATH;
  if (localPath) {
    try {
      return new Uint8Array(await readFile(localPath));
    } catch {
      return null;
    }
  }
  const bucket = process.env.CAPTCHA_MODEL_S3_BUCKET ?? process.env.CAPTCHA_LOG_S3_BUCKET;
  if (!bucket) return null;
  const key = process.env.CAPTCHA_MODEL_S3_KEY ?? "models/model.onnx";
  try {
    const s3 = new S3Client({ region: process.env.AWS_REGION ?? process.env.CAPTCHA_LOG_S3_REGION });
    const res = await s3.send(new GetObjectCommand({ Bucket: bucket, Key: key }));
    return await res.Body!.transformToByteArray();
  } catch {
    return null; // model not trained yet → caller falls back to a human solve
  }
}

// Greyscale → resize to IMG_W×IMG_H (jimp default bilinear, matching PIL
// BILINEAR in train.py) → /255 → [1,1,H,W]. jimp's bitmap is row-major RGBA.
async function toTensor(image: Uint8Array): Promise<ort.Tensor> {
  const img = await Jimp.read(Buffer.from(image));
  img.greyscale().resize(IMG_W, IMG_H);
  const { data } = img.bitmap;
  const arr = new Float32Array(IMG_H * IMG_W);
  for (let p = 0, i = 0; p < arr.length; p++, i += 4) arr[p] = data[i] / 255;
  return new ort.Tensor("float32", arr, [1, 1, IMG_H, IMG_W]);
}

// Per-position argmax over the [1, NUM_POS, NUM_CLASSES] logits; class 0 = blank.
function decode(logits: Float32Array): string {
  let s = "";
  for (let pos = 0; pos < NUM_POS; pos++) {
    let best = 0;
    let bestVal = -Infinity;
    for (let c = 0; c < NUM_CLASSES; c++) {
      const v = logits[pos * NUM_CLASSES + c];
      if (v > bestVal) {
        bestVal = v;
        best = c;
      }
    }
    if (best !== 0) s += CHARSET[best - 1];
  }
  return s;
}

// CNN captcha reader: pulls model.onnx (S3 or CAPTCHA_MODEL_PATH) and runs it via
// onnxruntime-node. Returns null (→ human fallback) when no model exists yet.
// The session is created lazily once and cached; a failed load stays null for
// the run so it doesn't re-download every read.
export function createOnnxOcr(): CaptchaOcr | null {
  const configured =
    process.env.CAPTCHA_MODEL_PATH ||
    process.env.CAPTCHA_MODEL_S3_BUCKET ||
    process.env.CAPTCHA_LOG_S3_BUCKET;
  if (!configured) return null;

  let sessionPromise: Promise<ort.InferenceSession | null> | null = null;
  function getSession(): Promise<ort.InferenceSession | null> {
    if (!sessionPromise) {
      sessionPromise = (async () => {
        const bytes = await loadModelBytes();
        if (!bytes) return null;
        try {
          return await ort.InferenceSession.create(bytes);
        } catch {
          return null;
        }
      })();
    }
    return sessionPromise;
  }

  return {
    async read(image: Uint8Array): Promise<string | null> {
      try {
        const session = await getSession();
        if (!session) return null;
        const out = await session.run({ image: await toTensor(image) });
        const logits = (out.logits as ort.Tensor).data as Float32Array;
        const code = decode(logits).replace(/[^A-Za-z0-9]/g, "");
        if (code.length < 4 || code.length > 8) return null;
        return code;
      } catch {
        return null;
      }
    },
  };
}
