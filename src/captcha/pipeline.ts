import type { CaptchaOcr } from "../api/booking.js";
import { createOnnxOcr } from "./onnx.js";
import { createTesseractOcr } from "./ocr.js";

// The captcha read pipeline: trained CNN (onnx, if a model.onnx exists yet)
// first, tesseract as fallback. The solver still falls back to a human on a
// null/empty result, so a miss never costs a booking. CAPTCHA_OCR=off disables
// all machine OCR (human-only).
export function createCaptchaOcr(): CaptchaOcr | null {
  if (process.env.CAPTCHA_OCR === "off") return null;

  const ocrs: CaptchaOcr[] = [];
  const onnx = createOnnxOcr();
  if (onnx) ocrs.push(onnx);
  ocrs.push(createTesseractOcr());

  if (ocrs.length === 1) return ocrs[0];
  return {
    async read(image: Uint8Array): Promise<string | null> {
      for (const ocr of ocrs) {
        const code = await ocr.read(image);
        if (code) return code;
      }
      return null;
    },
  };
}
