import "dotenv/config";
import { loadConfig } from "./src/config/loader.js";
import { authenticate } from "./src/auth/saml.js";
import { ReboksClient } from "./src/api/client.js";
import {
  addToCart,
  searchWithCaptcha,
  extractHourRows,
  buildResult,
  normalizeHour,
  checkout,
  getCart,
  clearCart,
  formatDate,
  initExclusiveSession,
  createCaptchaSolver,
  type CaptchaSolver,
  type CartItem,
} from "./src/api/booking.js";
import { createCaptchaOcr } from "./src/captcha/pipeline.js";
import { createCaptchaLogger } from "./src/captcha/logger.js";
import { resolveGroups } from "./src/api/filters.js";
import {
  calcTargetDate,
  buildFireTimestamp,
  waitUntil,
  startKeepalive,
  toIsoDate,
  enumerateDateWindow,
} from "./src/scheduler/timer.js";
import {
  loadVenues,
  bookingKey,
  buildParams,
  type VenueRecord,
} from "./src/config/venues.js";
import { createTelegram, type Telegram } from "./src/notify/telegram.js";
import { createSupabaseWriter, aggregateContiguous } from "./src/db/supabase.js";
import type { Config } from "./src/config/schema.js";

function log(msg: string): void {
  const ts = new Date().toISOString();
  console.log(`[${ts}] ${msg}`);
}

function formatTime(t: string): string {
  const [h, m] = t.split(":");
  const hour = parseInt(h, 10);
  const suffix = hour >= 12 ? "PM" : "AM";
  const h12 = hour === 0 ? 12 : hour > 12 ? hour - 12 : hour;
  return `${h12}:${m} ${suffix}`;
}

const MAX_RETRIES = 3;
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

// Run `fn` over `items` with at most `limit` in flight — a counting semaphore
// (Go: N goroutines draining one channel). `next++` needs no lock: Node is
// single-threaded, so nothing preempts between reading `next` and incrementing
// it. Never rejects; mirrors Promise.allSettled's result shape.
async function mapWithConcurrency<T, R>(
  items: T[],
  limit: number,
  fn: (item: T) => Promise<R>,
): Promise<PromiseSettledResult<R>[]> {
  const results = new Array<PromiseSettledResult<R>>(items.length);
  let next = 0;
  async function worker(): Promise<void> {
    while (next < items.length) {
      const i = next++;
      try {
        results[i] = { status: "fulfilled", value: await fn(items[i]) };
      } catch (reason) {
        results[i] = { status: "rejected", reason };
      }
    }
  }
  const n = Math.max(1, Math.min(limit, items.length));
  await Promise.all(Array.from({ length: n }, () => worker()));
  return results;
}

async function bookVenue(
  client: ReboksClient,
  groups: { groupOneId: string; groupTwoId: string },
  rec: VenueRecord,
  hours: string[],
  date: Date,
  tg: Telegram | null,
  dryRun: boolean,
  solver: CaptchaSolver,
): Promise<{ name: string; requested: number; addedOk: boolean; missing: string[] }> {
  const name = rec.key;
  const isoDate = toIsoDate(date);
  const wanted = new Set(hours.map(normalizeHour));
  // Search the REAL date and read each slot's ACTUAL time. Book ONLY rows whose
  // time is in the configured window — never a positional guess. A slot outside
  // the window (e.g. a 7am after-hours row) is simply never selected.
  const { slots, params: serverParams } = await searchWithCaptcha(
    client,
    {
      csrf: client.csrf,
      groupOneId: groups.groupOneId,
      groupTwoId: groups.groupTwoId,
      activityId: rec.activityId,
      venueId: rec.venueId,
      subVenueId: rec.subVenueId,
      dateFrom: formatDate(date),
      dateTo: formatDate(date),
    },
    tg,
    log,
    solver,
  );

  // Guard: only keep slots whose real start time is in the window, then map to
  // rows. extractHourRows + buildResult both key on the slot's real timeFrom.
  const inWindow = slots.filter((s) => wanted.has(normalizeHour(s.timeFrom)));
  const hourRows = extractHourRows(inWindow);
  const { result, missing } = buildResult(hourRows, hours);
  const rows = result ? result.split("|") : [];
  if (rows.length === 0) {
    log(`  ${name} ${isoDate}: no available slots in window [${hours.join(",")}] (${slots.length} total slots) — skipping`);
    return { name, requested: 0, addedOk: false, missing };
  }
  const params = serverParams || buildParams(rec, isoDate, isoDate);
  if (dryRun) {
    const times = inWindow.map((s) => s.timeFrom).join(",");
    log(`  [dry-run] would add ${name} ${isoDate}: rows=${result} times=[${times}] params=${params}`);
    return { name, requested: rows.length, addedOk: false, missing };
  }

  for (let attempt = 1; attempt <= MAX_RETRIES; attempt++) {
    try {
      const ok = await addToCart(client, { csrf: client.csrf, result, params });
      if (!ok && attempt < MAX_RETRIES) {
        await sleep(1000 * 2 ** (attempt - 1));
        continue;
      }
      return { name, requested: rows.length, addedOk: ok, missing };
    } catch (err) {
      if (attempt < MAX_RETRIES) {
        await sleep(1000 * 2 ** (attempt - 1));
        continue;
      }
      log(`  ${name}: failed after ${MAX_RETRIES} attempts: ${err}`);
      return { name, requested: 0, addedOk: false, missing: [] };
    }
  }
  return { name, requested: 0, addedOk: false, missing: [] };
}

function formatDateHeader(iso: string): string {
  const days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
  const [y, m, d] = iso.split("-").map(Number);
  const dow = days[new Date(y, m - 1, d).getDay()];
  return `${dow}, ${iso}`;
}

function buildReport(
  dateStr: string,
  cartItems: CartItem[],
  checkoutSuccess: boolean | null,
): string {
  const lines: string[] = [];

  if (checkoutSuccess === null) {
    lines.push("🏟 <b>REBOKS Daily Report</b>");
    lines.push(`📅 ${dateStr}`);
    lines.push("");
    lines.push("❌ Cart is empty — nothing booked.");
    return lines.join("\n");
  }

  lines.push(checkoutSuccess
    ? "🏟 <b>REBOKS Booking Success!</b>"
    : "🏟 <b>REBOKS Booking Failed</b>");
  lines.push(`📅 ${dateStr}`);
  lines.push("");

  if (cartItems.length > 0) {
    // Merge contiguous slots per (date, sub-venue), then group by date so the
    // report stays compact (well under Telegram's 4096-char limit).
    const agg = aggregateContiguous(cartItems, []);
    const byDate = new Map<string, typeof agg>();
    for (const a of agg) {
      const list = byDate.get(a.booked_date) ?? [];
      list.push(a);
      byDate.set(a.booked_date, list);
    }
    lines.push(`<b>${cartItems.length} slot${cartItems.length > 1 ? "s" : ""} booked (${agg.length} bookings):</b>`);
    for (const date of [...byDate.keys()].sort()) {
      lines.push("");
      lines.push(`<b>${formatDateHeader(date)}</b>`);
      for (const a of byDate.get(date)!) {
        lines.push(`• ${a.sub_venue} — ${formatTime(a.time_from)}–${formatTime(a.time_to)}`);
      }
    }
  }

  lines.push("");
  lines.push(checkoutSuccess ? "✅ Checkout confirmed" : "⚠️ Checkout failed");

  return lines.join("\n");
}

export async function runBot(options: {
  now?: boolean;
  dryRun?: boolean;
  configPath?: string;
  headful?: boolean;
}): Promise<void> {
  const config = loadConfig(options.configPath);
  log("Config loaded");

  const tg = createTelegram();
  if (tg) log("Telegram notifications enabled");

  // One shared solver for the whole run: CNN-first (trained model.onnx, if one
  // exists yet), human Telegram fallback on miss. Shared so a concurrent burst
  // coordinates onto one solve and reuses the validated code (see createCaptchaSolver).
  const ocr = createCaptchaOcr();
  log(ocr ? "Captcha OCR enabled (CNN, human fallback)" : "Captcha OCR disabled — human Telegram solve only");
  const captchaLogger = createCaptchaLogger();
  if (captchaLogger) log(`Captcha solve-logging enabled → ${process.env.CAPTCHA_LOG_DIR} (building CNN dataset)`);
  const captchaSolver = createCaptchaSolver(ocr, captchaLogger);

  const db = createSupabaseWriter();
  if (db) log("Supabase DB writer enabled");

  const username = process.env.NUS_USERNAME;
  const password = process.env.NUS_PASSWORD;
  if (!username || !password) {
    throw new Error("Set NUS_USERNAME and NUS_PASSWORD in .env");
  }

  // --- PRE-WARM: auth, CSRF, filter IDs only ---
  if (tg) await tg.send("🚀 <b>REBOKS bot starting</b>\nPre-warming: auth, CSRF, filters...");

  log("Authenticating via SAML...");
  const cookies = await authenticate(username, password, {
    headless: !options.headful,
  });
  log(`Authenticated — got ${Object.keys(cookies).length} cookies`);

  const client = new ReboksClient(cookies);

  log("Fetching CSRF token...");
  await client.getHtml("/profile/supplementary");
  log(`CSRF: ${client.csrf.substring(0, 8)}...`);

  log(`Selecting group: ${config.settings.group_sid}`);
  await client.post("/profile/supplementary", {
    csrf_test_name: client.csrf,
    sid: config.settings.group_sid,
  });

  log("Initializing exclusive booking session...");
  await initExclusiveSession(client);

  log("Resolving group filters...");
  const groups = await resolveGroups(client, config.settings);
  log(`Groups: one=${groups.groupOneId} two=${groups.groupTwoId}`);

  // Waves are flattened and fired concurrently per date: in the 9am race we want
  // every add-to-cart request to go out as fast as possible, not serialized by wave.
  const allBookings = config.waves.flatMap((w) => w.bookings);
  log(`Loading venue IDs...`);
  const venues = loadVenues();
  log(`Loaded ${venues.length} venue records`);

  // Map config bookings -> venue ID records by key.
  const byKey = new Map(venues.map((v) => [v.key, v]));
  const plan = allBookings.map((b) => ({
    booking: b,
    venue: byKey.get(bookingKey(b)),
  }));
  const missingVenue = plan.filter((p) => !p.venue).map((p) => bookingKey(p.booking));
  if (missingVenue.length) {
    log(`WARN: ${missingVenue.length} bookings missing from venues.json: ${missingVenue.join("; ")}`);
  }

  const targetDate = calcTargetDate(config.settings.booking_window_days);
  const dateStr = formatDate(targetDate);
  const windowDates = enumerateDateWindow(targetDate, config.settings.booking_range_days);
  log(`Target: ${dateStr} | window: ${windowDates.map(toIsoDate).join(", ")}`);

  // Pre-solve captcha NOW (calm, before fire) so the 9am concurrent burst is
  // clean. add-to-cart is not captcha-gated; only search is — solving here
  // validates the session. If validation persists to fire (to be confirmed on a
  // live run), the burst skips the captcha entirely. The shared default solver
  // also means any identical challenge at fire is never re-sent to Telegram.
  if (tg) {
    const probe = plan.find((p) => p.venue);
    if (probe?.venue) {
      log("Pre-warming captcha (probe search before fire)...");
      try {
        await searchWithCaptcha(
          client,
          {
            csrf: client.csrf,
            groupOneId: groups.groupOneId,
            groupTwoId: groups.groupTwoId,
            activityId: probe.venue.activityId,
            venueId: probe.venue.venueId,
            subVenueId: probe.venue.subVenueId,
            dateFrom: formatDate(windowDates[0]),
            dateTo: formatDate(windowDates[0]),
          },
          tg,
          log,
          captchaSolver,
        );
        log("Captcha pre-warm complete.");
      } catch (err) {
        log(`Captcha pre-warm probe failed (continuing): ${err}`);
      }
    }
  }
  log("Pre-warm complete.");

  // --- WAIT FOR FIRE TIME ---
  let keepaliveTimer: NodeJS.Timeout | undefined;
  if (!options.now) {
    keepaliveTimer = startKeepalive(client, config.settings.keepalive_interval_seconds, log);
    const fireTime = process.env.FIRE_TIME ?? config.settings.fire_time;
    const fireAt = buildFireTimestamp(fireTime);
    await waitUntil(fireAt, log);
  }

  // --- CLEAR STALE CART ---
  const cleared = await clearCart(client);
  if (cleared > 0) log(`Cleared ${cleared} stale items from cart.`);

  // --- FIRE: per (booking, date), search the real date then add only in-window rows ---
  log("=== FIRING ===");
  if (tg) await tg.send(`🔥 <b>FIRING</b>\n📅 ${dateStr}\n${plan.length} bookings × ${windowDates.length} day window`);

  const venuePlan = plan.filter((p) => p.venue);
  const searchConcurrency = config.settings.search_concurrency;
  for (let di = 0; di < windowDates.length; di++) {
    const date = windowDates[di];
    const isoDate = toIsoDate(date);
    const fire = (p: (typeof venuePlan)[number]) =>
      bookVenue(client, groups, p.venue!, p.booking.hours, date, tg, options.dryRun ?? false, captchaSolver);
    // First date: PRIME the captcha with ONE solo search (single Telegram photo
    // via the shared solver) before unleashing the rest at `searchConcurrency`.
    // The shared solver hands the solved code to the burst and the rate-limit has
    // cooled, so the burst stays captcha-free. Later dates ride that same solved
    // session — they just throttle, no separate prime.
    const results =
      di === 0 && venuePlan.length > 1
        ? [
            ...(await mapWithConcurrency(venuePlan.slice(0, 1), 1, fire)),
            ...(await mapWithConcurrency(venuePlan.slice(1), searchConcurrency, fire)),
          ]
        : await mapWithConcurrency(venuePlan, searchConcurrency, fire);
    let added = 0;
    for (const r of results) {
      if (r.status === "rejected") log(`  ERROR: ${r.reason}`);
      else {
        if (r.value.missing.length) log(`  ${r.value.name}: hours not available on site: ${r.value.missing.join(", ")}`);
        if (r.value.addedOk && r.value.requested > 0) added++;
      }
    }
    log(`  ${isoDate}: ${added} bookings added`);
    if (options.dryRun) continue;
  }

  if (options.dryRun) {
    log("DRY RUN — skipping cart check and checkout");
    if (keepaliveTimer) clearInterval(keepaliveTimer);
    return;
  }

  // --- VERIFY CART ---
  log("Checking cart...");
  const cartItems = await getCart(client);
  log(`Cart contains ${cartItems.length} items:`);
  for (const item of cartItems) {
    log(`  ${item.subVenue} | ${item.date} | ${item.timeFrom}-${item.timeTo}`);
  }

  // --- CHECKOUT ---
  let checkoutSuccess: boolean | null = null;
  try {
    if (cartItems.length > 0) {
      const remark = allBookings[0]?.remark ?? "booking";
      log(`Checking out with remark: "${remark}"...`);
      const { success, url } = await checkout(client, remark);
      checkoutSuccess = success;
      log(`Checkout: ${success ? "SUCCESS" : "FAILED"} (${url})`);
    } else {
      log("Cart is empty — nothing to checkout.");
    }

    // --- WRITE TO DB ---
    if (db && checkoutSuccess && cartItems.length > 0) {
      const aggregated = aggregateContiguous(cartItems, allBookings);
      log(`Writing ${aggregated.length} bookings to DB (aggregated from ${cartItems.length} slots):`);
      for (const a of aggregated) {
        log(`  ${a.sub_venue} | ${a.booked_date} | ${a.time_from}–${a.time_to}`);
      }
      const ok = await db.writeBookings(aggregated);
      log(`DB write: ${ok ? "OK" : "FAILED"}`);
      if (!ok && tg) {
        await tg.send(`❌ <b>DB write failed</b>\n📅 ${dateStr}\nCheckout succeeded but failed to save to database.`);
      }
    }

    // --- FINAL REPORT ---
    if (tg) {
      const report = buildReport(dateStr, cartItems, checkoutSuccess);
      const sent = await tg.send(report);
      log(sent ? "Telegram notification sent." : "Telegram notification FAILED.");
    }
  } catch (err) {
    log(`Error during checkout/DB: ${err}`);
    if (tg) {
      await tg.send(`💥 <b>REBOKS Error</b>\n📅 ${dateStr}\n<pre>${String(err)}</pre>`);
    }
    throw err;
  }

  if (keepaliveTimer) clearInterval(keepaliveTimer);
  log("Done.");
}
