import { chromium, type Cookie } from "playwright";
import type { Cookies } from "../api/client.js";

export async function authenticate(
  username: string,
  password: string,
  options?: { headless?: boolean }
): Promise<Cookies> {
  const browser = await chromium.launch({ headless: options?.headless ?? true });
  const context = await browser.newContext();
  const page = await context.newPage();

  try {
    await page.goto(
      "https://reboks.nus.edu.sg/nus_public_web/public/index.php",
      { waitUntil: "domcontentloaded", timeout: 60000 }
    ).catch(() => {});

    await page.waitForSelector('a:has-text("Sign in as NUS Student")', { timeout: 30000 });
    await page.click('a:has-text("Sign in as NUS Student")');

    await page.waitForURL("**/vafs.u.nus.edu/**", { timeout: 30000 });
    await page.waitForSelector('input[name="UserName"]', { timeout: 15000 });
    await page.fill('input[name="UserName"]', username);
    await page.fill('input[name="Password"]', password);
    await page.click('#submitButton');

    await page.waitForURL("**/reboks.nus.edu.sg/**/home**", {
      timeout: 60000,
    });

    const browserCookies = await context.cookies(
      "https://reboks.nus.edu.sg"
    );
    return cookiesToRecord(browserCookies);
  } catch (err) {
    const screenshotPath = `auth-failure-${Date.now()}.png`;
    await page.screenshot({ path: screenshotPath, fullPage: true }).catch(() => {});
    console.error(`Auth failed. Screenshot: ${screenshotPath}`);
    console.error(`Current URL: ${page.url()}`);
    throw err;
  } finally {
    await browser.close();
  }
}

function cookiesToRecord(cookies: Cookie[]): Cookies {
  const record: Cookies = {};
  for (const c of cookies) {
    record[c.name] = c.value;
  }
  return record;
}
