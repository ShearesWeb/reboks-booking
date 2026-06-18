import type { CaptchaOcr } from "../api/booking.js";
import { createOnnxOcr } from "./onnx.js";

// The captcha read pipeline: trained CNN (onnx) only — it exists once a
// model.onnx has been trained from the S3 dataset of confirmed solves. Until
// then (or on a null/empty read) the solver falls back to a human via
// Telegram, so a miss never costs a booking. CAPTCHA_OCR=off disables the
// machine read entirely (human-only).
export function createCaptchaOcr(): CaptchaOcr | null {
  if (process.env.CAPTCHA_OCR === "off") return null;
  return createOnnxOcr();
}
