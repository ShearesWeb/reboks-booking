import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { extractCaptchaImageUrl } from "./harvest.js";

describe("extractCaptchaImageUrl", () => {
  it("extracts the captcha_setup image path", () => {
    const html = '<img style="width:100%" src="https://reboks.nus.edu.sg/nus_public_web/public/index.php/facilities/captcha_setup?t=0.123+456" alt="CAPTCHA security code" />';
    assert.equal(
      extractCaptchaImageUrl(html),
      "https://reboks.nus.edu.sg/nus_public_web/public/index.php/facilities/captcha_setup?t=0.123+456",
    );
  });
  it("returns null when no captcha image present", () => {
    assert.equal(extractCaptchaImageUrl("<div>no captcha</div>"), null);
  });
});
