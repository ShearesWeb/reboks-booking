import { tmpdir } from "node:os";
import Jimp from "jimp";
import { createWorker, PSM, type Worker } from "tesseract.js";
import type { CaptchaOcr } from "../api/booking.js";

// securimage codes are alphanumeric, mixed-case, ~5-6 chars.
const CHARSET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789";
// Pixels darker than this become black, lighter become white. Text is dark; the
// diagonal hatch noise is light grey, so a hard threshold erases it. Tune to the
// live captcha (env override) if reads are poor.
const THRESHOLD = Number(process.env.CAPTCHA_OCR_THRESHOLD ?? 110);

// Greyscale → upscale (tesseract likes more pixels per glyph) → hard B/W
// threshold to drop the noise lines, leaving clean black text on white.
async function preprocess(image: Uint8Array): Promise<Buffer> {
  const img = await Jimp.read(Buffer.from(image));
  img.greyscale().scale(3);
  const { data, width, height } = img.bitmap;
  for (let i = 0; i < width * height * 4; i += 4) {
    const bw = data[i] < THRESHOLD ? 0 : 255;
    data[i] = data[i + 1] = data[i + 2] = bw;
    data[i + 3] = 255;
  }
  return img.getBufferAsync(Jimp.MIME_PNG);
}

// One shared worker (loading the WASM + eng traineddata is slow; reuse it). The
// process is short-lived per fire run, so we never terminate it.
let workerPromise: Promise<Worker> | null = null;
function getWorker(): Promise<Worker> {
  if (!workerPromise) {
    workerPromise = (async () => {
      // Cache the downloaded eng traineddata in a writable temp dir (keeps it out
      // of cwd locally and works on the container's ephemeral fs).
      const w = await createWorker("eng", undefined, {
        cachePath: process.env.CAPTCHA_OCR_CACHE ?? tmpdir(),
      });
      await w.setParameters({
        tessedit_char_whitelist: CHARSET,
        tessedit_pageseg_mode: PSM.SINGLE_LINE,
      });
      return w;
    })();
  }
  return workerPromise;
}

// Local, free, no API key. Returns the sanitized code or null when the read is
// implausible. Used as the FALLBACK behind the CNN in the captcha pipeline; the
// pipeline owns the CAPTCHA_OCR=off gate.
export function createTesseractOcr(): CaptchaOcr {
  return {
    async read(image: Uint8Array): Promise<string | null> {
      try {
        const pre = await preprocess(image);
        const worker = await getWorker();
        const { data } = await worker.recognize(pre);
        const code = (data.text ?? "").replace(/[^A-Za-z0-9]/g, "");
        if (code.length < 4 || code.length > 8) return null;
        return code;
      } catch {
        return null;
      }
    },
  };
}
