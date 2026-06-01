import { writeFileSync } from "node:fs";
import type { ReboksClient } from "../api/client.js";
import type { Booking, Settings } from "../config/schema.js";
import { resolveFilters } from "../api/filters.js";
import {
  buildSearchUrl,
  parseSearchResults,
  isCaptchaPage,
  extractHourRows,
  formatDate,
} from "../api/booking.js";
import { calcTargetDate, toIsoDate } from "../scheduler/timer.js";
import type { Telegram } from "../notify/telegram.js";
import {
  bookingKey,
  DEFAULT_CACHE_PATH,
  type BookingCache,
  type CachedBooking,
} from "./schema.js";

const CAPTCHA_RETRIES = 4;

export function extractCaptchaImageUrl(html: string): string | null {
  const m = html.match(/src="([^"]*captcha_setup[^"]*)"/);
  return m ? m[1] : null;
}

// Searches one date; if a captcha page is returned, solves it via Telegram and
// resubmits with captcha_response. Returns the final results HTML.
async function searchWithCaptcha(
  client: ReboksClient,
  searchPath: string,
  tg: Telegram | null,
  log: (m: string) => void,
): Promise<string> {
  let html = await client.getHtml(searchPath);
  for (let attempt = 1; attempt <= CAPTCHA_RETRIES && isCaptchaPage(html); attempt++) {
    if (!tg) throw new Error("Captcha encountered during harvest but Telegram is not configured");
    const imgUrl = extractCaptchaImageUrl(html);
    if (!imgUrl) throw new Error("Captcha page without a captcha_setup image");
    log(`Captcha encountered (attempt ${attempt}/${CAPTCHA_RETRIES}) — sending to Telegram`);
    const imgRes = await client.getFullUrl(imgUrl);
    const img = new Uint8Array(await imgRes.arrayBuffer());
    await tg.sendPhoto(img, "REBOKS captcha — reply with the code");
    const code = await tg.awaitReply(120000);
    if (!code) throw new Error("No captcha code received from Telegram within timeout");
    // Resubmit the same search with captcha_response appended.
    const sep = searchPath.includes("?") ? "&" : "?";
    html = await client.getHtml(
      `${searchPath}${sep}captcha_response=${encodeURIComponent(code)}`,
    );
  }
  if (isCaptchaPage(html)) throw new Error("Captcha still present after retries");
  return html;
}

export async function harvest(
  client: ReboksClient,
  settings: Settings,
  bookings: Booking[],
  tg: Telegram | null,
  log: (m: string) => void,
  outputPath?: string,
): Promise<BookingCache> {
  const resolved = await resolveFilters(client, settings, bookings);
  log(`Filters resolved for ${bookings.length} bookings`);

  // Probe the just-opened edge date to capture any visible rows. The date in
  // params is a placeholder — swapParamsDate overwrites it at fire time.
  const harvestDate = calcTargetDate(settings.booking_window_days);
  const dateStr = formatDate(harvestDate);
  const isoPlaceholder = toIsoDate(harvestDate);

  const cached: CachedBooking[] = [];
  for (let i = 0; i < bookings.length; i++) {
    const b = bookings[i];
    const rb = resolved.bookings[i];

    // The params token is reconstructable purely from the IDs: 732 and 5 are
    // universal constants (confirmed across all venues), so we don't need any
    // slots to build it — that's the whole point of the cache.
    const params = [
      "732", rb.activityId, rb.venueId,
      isoPlaceholder, isoPlaceholder, "",
      "5", rb.subVenueId, "", "",
    ].join("|");

    // Best-effort: also capture the available row numbers if the venue has any
    // slots on the probe date (bonus; harvest does not depend on this).
    let hourRows: Record<string, number> = {};
    try {
      const searchPath = buildSearchUrl({
        csrf: client.csrf,
        groupOneId: resolved.groupOneId,
        groupTwoId: resolved.groupTwoId,
        activityId: rb.activityId,
        venueId: rb.venueId,
        subVenueId: rb.subVenueId,
        dateFrom: dateStr,
        dateTo: dateStr,
      });
      const html = await searchWithCaptcha(client, searchPath, tg, log);
      hourRows = extractHourRows(parseSearchResults(html).slots);
    } catch (err) {
      log(`  WARN: probe search failed for ${bookingKey(b)}: ${err}`);
    }

    cached.push({
      key: bookingKey(b),
      activityId: rb.activityId,
      venueId: rb.venueId,
      subVenueId: rb.subVenueId,
      params,
      hourRows,
    });
    log(`  cached ${bookingKey(b)} (ids ok, ${Object.keys(hourRows).length} rows seen)`);
  }

  log(`Harvested ${cached.length}/${bookings.length} bookings successfully`);
  const cache: BookingCache = {
    harvestedAt: new Date().toISOString(),
    bookings: cached,
  };
  const out = outputPath ?? DEFAULT_CACHE_PATH;
  writeFileSync(out, JSON.stringify(cache, null, 2), "utf-8");
  log(`Wrote cache (${cached.length} bookings) to ${out}`);
  return cache;
}
