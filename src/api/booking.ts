import type { ReboksClient } from "./client.js";
import type { Telegram } from "../notify/telegram.js";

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

const CAPTCHA_RETRIES = 4;

// Search a date and, if the captcha page is returned, solve it via Telegram and
// resubmit. Returns the parsed slots + the page's add-to-cart params token.
export async function searchWithCaptcha(
  client: ReboksClient,
  params: SearchParams,
  tg: Telegram | null,
  log: (m: string) => void,
): Promise<{ slots: SlotInfo[]; params: string }> {
  const searchPath = buildSearchUrl(params);
  let html = await client.getHtml(searchPath);
  for (let attempt = 1; attempt <= CAPTCHA_RETRIES && isCaptchaPage(html); attempt++) {
    if (!tg) throw new Error("Captcha encountered during fire but Telegram is not configured");
    const imgUrl = extractCaptchaImageUrl(html);
    if (!imgUrl) throw new Error("Captcha page without a captcha_setup image");
    log(`Captcha encountered (attempt ${attempt}/${CAPTCHA_RETRIES}) — sending to Telegram`);
    const imgRes = await client.getFullUrl(imgUrl);
    const img = new Uint8Array(await imgRes.arrayBuffer());
    await tg.sendPhoto(img, "REBOKS captcha — reply with the code");
    const code = await tg.awaitReply(120000);
    if (!code) throw new Error("No captcha code received from Telegram within timeout");
    const sep = searchPath.includes("?") ? "&" : "?";
    html = await client.getHtml(`${searchPath}${sep}captcha_response=${encodeURIComponent(code)}`);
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
