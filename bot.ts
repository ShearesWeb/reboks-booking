import "dotenv/config";
import { loadConfig } from "./src/config/loader.js";
import { authenticate } from "./src/auth/saml.js";
import { ReboksClient } from "./src/api/client.js";
import { resolveFilters, type ResolvedBooking } from "./src/api/filters.js";
import {
  search,
  addToCart,
  checkout,
  getCart,
  clearCart,
  formatDate,
  initExclusiveSession,
  type SearchParams,
  type SlotInfo,
  type CartItem,
} from "./src/api/booking.js";
import {
  calcTargetDate,
  buildFireTimestamp,
  waitUntil,
  startKeepalive,
} from "./src/scheduler/timer.js";
import { createTelegram, type Telegram } from "./src/notify/telegram.js";
import { createSupabaseWriter, aggregateContiguous } from "./src/db/supabase.js";
import type { Config } from "./src/config/schema.js";

function log(msg: string): void {
  const ts = new Date().toISOString();
  console.log(`[${ts}] ${msg}`);
}

function normalizeHour(timeStr: string): string {
  const m = timeStr.match(/(\d{1,2}):(\d{2})\s*(am|pm)?/i);
  if (!m) return timeStr;
  let hour = parseInt(m[1], 10);
  const min = m[2];
  const ampm = m[3]?.toLowerCase();
  if (ampm === "pm" && hour !== 12) hour += 12;
  if (ampm === "am" && hour === 12) hour = 0;
  return `${hour}:${min}`;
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

async function searchAndBook(
  client: ReboksClient,
  rb: ResolvedBooking,
  groupOneId: string,
  groupTwoId: string,
  dateStr: string,
): Promise<{ name: string; slotsFound: number; addedOk: boolean }> {
  const name = rb.originalName;

  for (let attempt = 1; attempt <= MAX_RETRIES; attempt++) {
    try {
      const { slots, params } = await search(client, {
        csrf: client.csrf,
        groupOneId,
        groupTwoId,
        activityId: rb.activityId,
        venueId: rb.venueId,
        subVenueId: rb.subVenueId,
        dateFrom: dateStr,
        dateTo: dateStr,
      });

      const desiredHours = new Set(rb.hours);
      const matched = slots.filter((s) =>
        desiredHours.has(normalizeHour(s.timeFrom))
      );

      log(`  ${name}: ${slots.length} total, ${matched.length} matching [${rb.hours.join(", ")}]`);

      if (matched.length === 0) {
        return { name, slotsFound: 0, addedOk: false };
      }

      const rowNums = matched.map((s) => s.rowNum).join("|");
      const ok = await addToCart(client, {
        csrf: client.csrf,
        result: rowNums,
        params,
      });

      if (!ok && attempt < MAX_RETRIES) {
        log(`  ${name}: add-to-cart failed, retrying (${attempt}/${MAX_RETRIES})...`);
        await sleep(1000 * 2 ** (attempt - 1));
        continue;
      }

      return { name, slotsFound: matched.length, addedOk: ok };
    } catch (err) {
      if (attempt < MAX_RETRIES) {
        log(`  ${name}: error on attempt ${attempt}/${MAX_RETRIES}, retrying...`);
        await sleep(1000 * 2 ** (attempt - 1));
        continue;
      }
      log(`  ${name}: failed after ${MAX_RETRIES} attempts: ${err}`);
      return { name, slotsFound: 0, addedOk: false };
    }
  }

  return { name, slotsFound: 0, addedOk: false };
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
    lines.push(`<b>${cartItems.length} slot${cartItems.length > 1 ? "s" : ""} booked:</b>`);
    for (const item of cartItems) {
      lines.push(`• ${item.subVenue} — ${formatTime(item.timeFrom)}–${formatTime(item.timeTo)}`);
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

  const allBookings = config.waves.flatMap((w) => w.bookings);
  log(`Resolving filters for ${allBookings.length} bookings...`);
  const resolved = await resolveFilters(client, config.settings, allBookings);
  log(`Filters resolved. Max date: ${resolved.maxDate}`);

  const targetDate = calcTargetDate(config.settings.booking_window_days);
  const dateStr = formatDate(targetDate);
  log(`Target date: ${dateStr}`);
  log("Pre-warm complete.");

  // --- WAIT FOR FIRE TIME ---
  let keepaliveTimer: NodeJS.Timeout | undefined;
  if (!options.now) {
    keepaliveTimer = startKeepalive(
      client,
      config.settings.keepalive_interval_seconds,
      log
    );
    const fireTime = process.env.FIRE_TIME ?? config.settings.fire_time;
    const fireAt = buildFireTimestamp(fireTime);
    await waitUntil(fireAt, log);
  }

  // --- CLEAR STALE CART ---
  const cleared = await clearCart(client);
  if (cleared > 0) log(`Cleared ${cleared} stale items from cart.`);

  // --- FIRE: search + book per wave ---
  log("=== FIRING ===");
  if (tg) await tg.send(`🔥 <b>FIRING</b>\n📅 ${dateStr}\nSearching & booking ${allBookings.length} venues across ${config.waves.length} waves...`);

  let bookingIdx = 0;
  for (const wave of config.waves) {
    log(`--- ${wave.name} ---`);

    const waveBookings = wave.bookings.map(() => resolved.bookings[bookingIdx++]);

    const results = await Promise.allSettled(
      waveBookings.map((rb) =>
        searchAndBook(client, rb, resolved.groupOneId, resolved.groupTwoId, dateStr)
      )
    );

    for (const r of results) {
      if (r.status === "rejected") {
        log(`  ERROR: ${r.reason}`);
      } else if (r.value.slotsFound === 0) {
        log(`  SKIP: ${r.value.name} — no matching slots`);
      } else {
        log(`  ${r.value.addedOk ? "ADDED" : "FAILED"}: ${r.value.name} (${r.value.slotsFound} slots)`);
      }
    }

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
      await tg.send(report);
      log("Telegram notification sent.");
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
