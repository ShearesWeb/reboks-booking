import { mkdirSync, writeFileSync } from "node:fs";
import { createHash } from "node:crypto";
import { join } from "node:path";
import { S3Client, PutObjectCommand } from "@aws-sdk/client-s3";
import type { CaptchaLogger } from "../api/booking.js";

// Filename / S3 key for a sample: <code>__<sha8>.png. The label is the part
// before "__"; the sha8 of the bytes keeps names unique. Returns null if the
// code has no usable characters.
function sampleName(image: Uint8Array, code: string): string | null {
  const label = code.replace(/[^A-Za-z0-9]/g, "");
  if (!label) return null;
  const sha8 = createHash("sha256").update(image).digest("hex").slice(0, 8);
  return `${label}__${sha8}.png`;
}

// Save each human-solved captcha as a labeled training sample to a local dir
// and/or an S3 bucket, bootstrapping a dataset of THIS site's real captchas for
// a future local CNN. Sinks:
//   CAPTCHA_LOG_DIR        — local directory (dev / pulling samples off disk)
//   CAPTCHA_LOG_S3_BUCKET  — S3 bucket (prod; the ECS task writes here)
//   CAPTCHA_LOG_S3_PREFIX  — key prefix, default "captcha"
// Off (returns null) when neither sink is configured. Best-effort: never throws
// into the booking path, and S3 puts are fire-and-forget so they don't add
// latency to the 9am captcha solve.
export function createCaptchaLogger(): CaptchaLogger | null {
  const dir = process.env.CAPTCHA_LOG_DIR;
  const bucket = process.env.CAPTCHA_LOG_S3_BUCKET;
  if (!dir && !bucket) return null;

  const prefix = process.env.CAPTCHA_LOG_S3_PREFIX ?? "captcha";
  const s3 = bucket
    ? new S3Client({ region: process.env.AWS_REGION ?? process.env.CAPTCHA_LOG_S3_REGION })
    : null;
  let dirReady = false;

  return {
    log(image: Uint8Array, code: string): void {
      const name = sampleName(image, code);
      if (!name) return;
      const body = Buffer.from(image);

      if (dir) {
        try {
          if (!dirReady) {
            mkdirSync(dir, { recursive: true });
            dirReady = true;
          }
          writeFileSync(join(dir, name), body);
        } catch {
          // best-effort
        }
      }

      if (s3 && bucket) {
        // Fire-and-forget: don't block returning the captcha code on an S3 PUT.
        void s3
          .send(
            new PutObjectCommand({
              Bucket: bucket,
              Key: `${prefix}/${name}`,
              Body: body,
              ContentType: "image/png",
            }),
          )
          .catch(() => {
            // best-effort
          });
      }
    },
  };
}
