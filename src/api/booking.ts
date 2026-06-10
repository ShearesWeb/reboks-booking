import { createHash } from "node:crypto";
import type { ReboksClient } from "./client.js";
import { escapeHtml, type Telegram } from "../notify/telegram.js";

const GROUP_BOOKING_PATH = "/facilities/group_booking";
const GROUP_EXCLUSIVE_PATH = "/facilities/group_exclusive_booking";

export interface SearchParams {
  csrf: string;
  groupOneId: string;
  groupTwoId: string;
  activityId: string;
  venueId: string;
  subVenueId: string;
  dateFrom: string;
  dateTo: string;
}

export interface AddToCartParams {
  csrf: string;
  result: string;
  params: string;
}

export interface SlotInfo {
  rowNum: string;
  venue: string;
  subVenue: string;
  date: string;
  timeFrom: string;
  timeTo: string;
}

export function normalizeHour(timeStr: string): string {
  const m = timeStr.match(/(\d{1,2}):(\d{2})\s*(am|pm)?/i);
  if (!m) return timeStr;
  let hour = parseInt(m[1], 10);
  const min = m[2];
  const ampm = m[3]?.toLowerCase();
  if (ampm === "pm" && hour !== 12) hour += 12;
  if (ampm === "am" && hour === 12) hour = 0;
  return `${hour}:${min}`;
}

export function formatDate(date: Date): string {
  const days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
  const months = [
    "Jan", "Feb", "Mar", "Apr", "May", "Jun",
    "Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
  ];
  const day = days[date.getDay()];
  const dd = String(date.getDate()).padStart(2, "0");
  const mon = months[date.getMonth()];
  const yyyy = date.getFullYear();
  return `${day}, ${dd} ${mon} ${yyyy}`;
}

export function buildSearchUrl(p: SearchParams): string {
  const params = new URLSearchParams({
    csrf_test_name: p.csrf,
    group_filter_one: p.groupOneId,
    group_filter_two: p.groupTwoId,
    group_activity_filter: p.activityId,
    group_venue_filter: p.venueId,
    group_subvenue_filter: p.subVenueId,
    day_filter: "",
    date_filter_from: p.dateFrom,
    date_filter_to: p.dateTo,
    time_filter_from: "",
    time_filter_to: "",
    search: "Search",
  });
  return `${GROUP_BOOKING_PATH}?${params.toString()}`;
}

export function buildAddToCartUrl(p: AddToCartParams): string {
  const params = new URLSearchParams({
    csrf_test_name: p.csrf,
    result: p.result,
    params: p.params,
    add_cart: "Add to shopping cart",
  });
  return `${GROUP_BOOKING_PATH}?${params.toString()}`;
}

export function parseSearchResults(html: string): {
  slots: SlotInfo[];
  params: string;
} {
  const slots: SlotInfo[] = [];

  const rowPattern =
    /<tr>\s*<td>(\d+)<\/td>\s*<td>([^<]+)<\/td>\s*<td>([^<]+)<\/td>\s*<td>([^<]+)<\/td>\s*<td>([^<]+)<\/td>\s*<td>([^<]+)<\/td>\s*<\/tr>/g;

  let match;
  while ((match = rowPattern.exec(html)) !== null) {
    slots.push({
      rowNum: match[1].trim(),
      venue: match[2].trim(),
      subVenue: match[3].trim(),
      date: match[4].trim(),
      timeFrom: match[5].trim(),
      timeTo: match[6].trim(),
    });
  }

  const paramsMatch = html.match(
    /id="params"[^>]*value="([^"]*)"/
  );
  const params = paramsMatch?.[1] ?? "";

  return { slots, params };
}

export function isCaptchaPage(html: string): boolean {
  return /Solving Captcha|captcha_setup|captcha_response/i.test(html);
}

export function swapParamsDate(
  params: string,
  isoFrom: string,
  isoTo: string,
): string {
  const parts = params.split("|");
  if (parts.length < 5) {
    throw new Error(`swapParamsDate: malformed params (expected >=5 fields): "${params}"`);
  }
  parts[3] = isoFrom;
  parts[4] = isoTo;
  return parts.join("|");
}

export function buildResult(
  hourRows: Record<string, number>,
  hours: string[],
): { result: string; missing: string[] } {
  const rows: number[] = [];
  const missing: string[] = [];
  for (const h of hours) {
    const key = normalizeHour(h);
    const row = hourRows[key];
    if (row === undefined) missing.push(h);
    else rows.push(row);
  }
  return { result: rows.join("|"), missing };
}

export function extractHourRows(slots: SlotInfo[]): Record<string, number> {
  const map: Record<string, number> = {};
  for (const s of slots) {
    const key = normalizeHour(s.timeFrom);
    if (!(key in map)) map[key] = parseInt(s.rowNum, 10);
  }
  return map;
}

export async function initExclusiveSession(
  client: ReboksClient
): Promise<string> {
  return client.getHtml(GROUP_EXCLUSIVE_PATH);
}

export async function search(
  client: ReboksClient,
  params: SearchParams
): Promise<{ html: string; slots: SlotInfo[]; params: string }> {
  const searchPath = buildSearchUrl(params);
  const html = await client.getHtml(searchPath);
  const { slots, params: serverParams } = parseSearchResults(html);
  return { html, slots, params: serverParams };
}

export function extractCaptchaImageUrl(html: string): string | null {
  const m = html.match(/src="([^"]*captcha_setup[^"]*)"/);
  return m ? m[1] : null;
}

// The captcha page embeds a fresh CSRF token as a hidden field of its POST
// form; the resubmit must echo it in the form body or CodeIgniter rejects the
// POST before the captcha is ever checked.
export function extractCaptchaFormCsrf(html: string): string | null {
  const m = html.match(/name="csrf_test_name"\s+value="([^"]+)"/);
  return m ? m[1] : null;
}

const CAPTCHA_RETRIES = 4;
const CAPTCHA_REPLY_TIMEOUT_MS = 120000;

// Narrow capability interfaces so the solver is unit-testable with fakes.
// ReboksClient / Telegram satisfy these structurally.
export interface CaptchaHttpClient {
  getHtml(path: string): Promise<string>;
  postHtml(path: string, body: Record<string, string>): Promise<string>;
  getFullUrl(url: string): Promise<Response>;
}
export interface CaptchaNotifier {
  sendPhoto(image: Uint8Array, caption: string): Promise<boolean>;
  awaitReply(timeoutMs: number, log?: (m: string) => void): Promise<string | null>;
  // Plain text back-channel: the solver uses it to confirm to the human that
  // their reply was read and whether the code worked. Optional so unit fakes and
  // the original notifier shape stay compatible.
  send?(text: string): Promise<boolean>;
}

// Optional machine solver: read the captcha code from the image bytes. Returns
// null when it can't (no confident read) so the solver falls back to a human.
export interface CaptchaOcr {
  read(image: Uint8Array): Promise<string | null>;
}

// Optional sink for labeled training data. Called only for captchas whose code
// was CONFIRMED correct (it cleared the captcha) — so labels are trustworthy and
// typos/misreads are filtered out. Used to bootstrap a local CNN.
export interface CaptchaLogger {
  log(image: Uint8Array, code: string): void;
}

// OCR gets this many shots across a solver's whole life before the rest of the
// run falls back to the human Telegram solve. One is plenty: after the prime
// solves the single fire-time captcha, later dates ride the cooled session.
const MAX_OCR_ATTEMPTS = 1;

export interface CaptchaSolver {
  // Solve the captcha shown in `html` and return the user's code. Concurrent
  // callers that arrive while a solve is in flight reuse that SAME solve — so
  // only one photo is sent and one reply is consumed for the whole burst. Once a
  // code is obtained it is CACHED and handed to every later caller too, so a
  // burst that re-trips the rate-limit captcha never sends a second photo.
  solve(
    client: CaptchaHttpClient,
    html: string,
    tg: CaptchaNotifier,
    log: (m: string) => void,
  ): Promise<string>;
  // Report that `code` was rejected (resubmit still showed a captcha). Drops the
  // cached code so the NEXT solve() re-arms and asks Telegram for a fresh one,
  // and discards the unverified sample so a typo/misread is never logged.
  invalidate(code: string): void;
  // Report that `code` CLEARED the captcha (resubmit returned a real page). The
  // label is now verified correct → the sample is banked for training.
  confirm(code: string): void;
}

// The solver is a sticky single-flight gate over ONE Telegram round-trip. It
// holds three pieces of state, all guarded by the single-threaded event loop (no
// `await` sits between a check and the set that follows it, so no lock needed):
//   inflight  — the in-flight solve; concurrent callers await this SAME promise
//               (a resolved Promise is JS's one-to-many broadcast: like closing a
//               Go channel, every awaiter wakes with the same value).
//   solved    — the last good code; reused by every later caller so the burst
//               and every following date share ONE solve. Cleared by invalidate.
//   lastImageHash — secondary guard: never re-send a byte-identical image.
// ONE solver instance must be SHARED across all concurrent searches.
export function createCaptchaSolver(
  ocr?: CaptchaOcr | null,
  logger?: CaptchaLogger | null,
): CaptchaSolver {
  let inflight: Promise<string> | null = null;
  let solved: string | null = null;
  let lastImageHash: string | null = null;
  let ocrAttempts = 0;
  // The current solve's (image, code), banked as a training sample only once the
  // code is confirmed to have cleared the captcha (verified label).
  let pending: { code: string; image: Uint8Array } | null = null;
  // Set ONLY when a code came from a HUMAN Telegram reply (never OCR). Drives the
  // accepted/rejected echo so the human knows their reply landed and worked —
  // OCR solves stay silent. `notifier` is captured so confirm()/invalidate()
  // (which take no args) can reach the same chat to reply.
  let humanCode: string | null = null;
  let notifier: CaptchaNotifier | null = null;

  async function run(
    client: CaptchaHttpClient,
    html: string,
    tg: CaptchaNotifier,
    log: (m: string) => void,
  ): Promise<string> {
    const imgUrl = extractCaptchaImageUrl(html);
    if (!imgUrl) throw new Error("Captcha page without a captcha_setup image");
    const imgRes = await client.getFullUrl(imgUrl);
    const img = new Uint8Array(await imgRes.arrayBuffer());

    // Try the machine solver first (bounded attempts). A confident read returns
    // a code with NO Telegram photo at all. If it's wrong, the resubmit fails →
    // invalidate() → the next solve sends the photo to a human. So OCR can only
    // save taps, never cost a booking.
    if (ocr && ocrAttempts < MAX_OCR_ATTEMPTS) {
      ocrAttempts++;
      try {
        const guess = await ocr.read(img);
        if (guess) {
          log(`Captcha OCR read "${guess}" — trying it (human fallback if wrong)`);
          pending = { code: guess, image: img };
          return guess;
        }
        log("Captcha OCR returned nothing — falling back to Telegram");
      } catch (err) {
        log(`Captcha OCR error (${err}) — falling back to Telegram`);
      }
    }

    const hash = createHash("sha256").update(img).digest("hex");
    if (hash !== lastImageHash) {
      await tg.sendPhoto(img, "REBOKS captcha — reply with the code");
      lastImageHash = hash;
    } else {
      log("Captcha image unchanged — not resending; awaiting reply");
    }
    const code = await tg.awaitReply(CAPTCHA_REPLY_TIMEOUT_MS, log);
    if (!code) throw new Error("No captcha code received from Telegram within timeout");
    pending = { code, image: img };
    humanCode = code;
    notifier = tg;
    // Acknowledge immediately so the human sees their reply was read AND can spot
    // a mis-typed code (we echo exactly what we'll submit).
    void tg.send?.(`📥 Got captcha code "<code>${escapeHtml(code)}</code>" — submitting…`);
    return code;
  }

  return {
    solve(client, html, tg, log) {
      // Already have a good code → hand it straight back, no new photo. This is
      // what collapses the whole run onto one solve (prime-then-burst).
      if (solved) return Promise.resolve(solved);
      // A solve is already in flight → join it instead of starting another.
      if (inflight) return inflight;
      inflight = run(client, html, tg, log).then(
        (code) => {
          solved = code; // cache for reuse until proven stale
          inflight = null;
          return code;
        },
        (err) => {
          inflight = null; // failed solve must not stick; next caller retries
          throw err;
        },
      );
      return inflight;
    },
    invalidate(code) {
      // Only drop it if it's the code we're holding — a late straggler reporting
      // an already-replaced code must not clobber a newer good one.
      if (solved === code) {
        solved = null;
        lastImageHash = null; // the fresh challenge's image must be sent
      }
      if (pending?.code === code) pending = null; // wrong code → don't log it
      // Tell the human their code bounced so they know to send another. Fires
      // once (humanCode is cleared) and only for human-supplied codes.
      if (humanCode === code) {
        void notifier?.send?.(
          `❌ Captcha code "<code>${escapeHtml(code)}</code>" was rejected — please reply with a new one.`,
        );
        humanCode = null;
      }
    },
    confirm(code) {
      // Verified correct: bank the (image, code) sample exactly once. Logs OCR-
      // and human-solved captchas alike — both are now known-correct labels.
      if (logger && pending && pending.code === code) {
        logger.log(pending.image, code);
        pending = null;
      }
      // Confirm to the human their code cleared the captcha. Fires once and only
      // for human-supplied codes (an OCR solve leaves humanCode null → silent).
      if (humanCode === code) {
        void notifier?.send?.(`✅ Captcha accepted — "<code>${escapeHtml(code)}</code>" worked.`);
        humanCode = null;
      }
    },
  };
}

// Process-wide default: shared across every concurrent bookVenue search at fire
// AND the pre-warm probe, so the whole run dedups photos against one another.
const defaultCaptchaSolver = createCaptchaSolver();

// Search a date and, if the captcha page is returned, solve it via Telegram and
// resubmit. Returns the parsed slots + the page's add-to-cart params token.
// Pass a shared `solver` so a concurrent burst coordinates onto one photo+reply.
export async function searchWithCaptcha(
  client: CaptchaHttpClient,
  params: SearchParams,
  tg: CaptchaNotifier | null,
  log: (m: string) => void,
  solver: CaptchaSolver = defaultCaptchaSolver,
): Promise<{ slots: SlotInfo[]; params: string }> {
  const searchPath = buildSearchUrl(params);
  let html = await client.getHtml(searchPath);
  for (let attempt = 1; attempt <= CAPTCHA_RETRIES && isCaptchaPage(html); attempt++) {
    if (!tg) throw new Error("Captcha encountered during fire but Telegram is not configured");
    log(`Captcha encountered (attempt ${attempt}/${CAPTCHA_RETRIES}) — solving via Telegram`);
    const code = await solver.solve(client, html, tg, log);
    // The captcha page is a method=post form back to the search URL: the code
    // and a FRESH csrf_test_name travel in the form BODY. The server ignores a
    // captcha_response query param entirely, so a GET resubmit makes every code
    // — even a correct one — look rejected (verified live 2026-06-10).
    const freshCsrf = extractCaptchaFormCsrf(html);
    html = await client.postHtml(searchPath, {
      csrf_test_name: freshCsrf ?? params.csrf,
      captcha_response: code,
    });
    // The cached code didn't clear the captcha (wrong code, or a genuinely new
    // challenge) — re-arm the solver so the next attempt asks for a fresh code
    // instead of looping on the stale one. A cleared page confirms the code was
    // correct, so the solver can bank it as a verified training label.
    if (isCaptchaPage(html)) solver.invalidate(code);
    else solver.confirm(code);
  }
  if (isCaptchaPage(html)) throw new Error("Captcha still present after retries");
  return parseSearchResults(html);
}

export async function addToCart(
  client: ReboksClient,
  params: AddToCartParams
): Promise<boolean> {
  const cartPath = buildAddToCartUrl(params);
  const res = await client.get(cartPath);
  return res.ok;
}

export interface CartItem {
  activity: string;
  subVenue: string;
  date: string;
  timeFrom: string;
  timeTo: string;
}

export function parseCart(html: string): CartItem[] {
  const items: CartItem[] = [];
  const pattern = /data-options='(\{[^']+\})'/g;
  let match;
  const seen = new Set<string>();
  while ((match = pattern.exec(html)) !== null) {
    try {
      const opts = JSON.parse(match[1]);
      const key = `${opts.subvenueName}|${opts.bookingAt}|${opts.timeFrom}`;
      if (seen.has(key)) continue;
      seen.add(key);
      items.push({
        activity: opts.activityId,
        subVenue: opts.subvenueName,
        date: opts.bookingAt,
        timeFrom: opts.timeFrom,
        timeTo: opts.timeTo,
      });
    } catch {}
  }
  return items;
}

export async function getCart(
  client: ReboksClient
): Promise<CartItem[]> {
  const html = await client.getHtml("/cart");
  return parseCart(html);
}

export interface CartDeletion {
  itemId: string;
  bookingId: string;
}

export function parseCartDeletions(html: string): CartDeletion[] {
  const dels: CartDeletion[] = [];
  const re =
    /class="deleteFacility"\s+data-id="(\d+)"\s+data-booking-id="(\d+)"/g;
  let m;
  while ((m = re.exec(html)) !== null) {
    dels.push({ itemId: m[1], bookingId: m[2] });
  }
  return dels;
}

export async function clearCart(client: ReboksClient): Promise<number> {
  let deleted = 0;
  // CodeIgniter regenerates CSRF after each POST, so re-fetch /cart
  // (which refreshes client.csrf) before every delete.
  for (let guard = 0; guard < 500; guard++) {
    const html = await client.getHtml("/cart");
    const dels = parseCartDeletions(html);
    if (dels.length === 0) break;
    const d = dels[0];
    const res = await client.post("/cart/ajax/deleteFacility", {
      csrf_test_name: client.csrf,
      booking_id: d.bookingId,
      shopping_cart_item_id: d.itemId,
    });
    if (!res.ok) break;
    deleted++;
  }
  return deleted;
}

export async function checkout(
  client: ReboksClient,
  remark: string
): Promise<{ success: boolean; url: string }> {
  await client.getHtml("/cart");
  const res = await client.postFollowRedirect("/cart", {
    csrf_test_name: client.csrf,
    remark,
    pay: "SUBMIT NOW",
  });
  const finalUrl = res.url;
  const success = finalUrl.includes("/cart/success");
  return { success, url: finalUrl };
}
