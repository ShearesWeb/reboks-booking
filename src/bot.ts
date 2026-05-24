import "dotenv/config";
import { loadConfig } from "./config/loader.js";
import { authenticate } from "./auth/saml.js";
import { ReboksClient } from "./api/client.js";
import { resolveFilters, type ResolvedBooking } from "./api/filters.js";
import {
  search,
  addToCart,
  checkout,
  formatDate,
  type SearchParams,
  type SlotInfo,
} from "./api/booking.js";
import {
  calcTargetDate,
  buildFireTimestamp,
  waitUntil,
  startKeepalive,
} from "./scheduler/timer.js";
import type { Config, Wave } from "./config/schema.js";

interface PreparedSlot {
  booking: ResolvedBooking;
  slot: SlotInfo;
  waveName: string;
}

interface BookingResult {
  waveName: string;
  booking: string;
  hour: string;
  success: boolean;
  error?: string;
}

function log(msg: string): void {
  const ts = new Date().toISOString();
  console.log(`[${ts}] ${msg}`);
}

export async function runBot(options: {
  now?: boolean;
  dryRun?: boolean;
  configPath?: string;
}): Promise<BookingResult[]> {
  const config = loadConfig(options.configPath);
  log("Config loaded");

  const username = process.env.NUS_USERNAME;
  const password = process.env.NUS_PASSWORD;
  if (!username || !password) {
    throw new Error("Set NUS_USERNAME and NUS_PASSWORD in .env");
  }

  log("Authenticating via SAML...");
  const cookies = await authenticate(username, password);
  log(`Authenticated — got ${Object.keys(cookies).length} cookies`);

  const client = new ReboksClient(cookies);

  log("Fetching CSRF token...");
  await client.getHtml("/home");
  log(`CSRF: ${client.csrf.substring(0, 8)}...`);

  log(`Selecting group: ${config.settings.group_sid}`);
  await client.post("/profile/supplementary", {
    sid: config.settings.group_sid,
  });

  const allBookings = config.waves.flatMap((w) => w.bookings);
  log(`Resolving filters for ${allBookings.length} bookings...`);
  const resolved = await resolveFilters(
    client,
    config.settings,
    allBookings
  );
  log(`Filters resolved. Max date: ${resolved.maxDate}`);

  const targetDate = calcTargetDate(config.settings.booking_window_days);
  const dateStr = formatDate(targetDate);
  log(`Target date: ${dateStr}`);

  log("Searching for available slots...");
  const waveSlots = new Map<string, PreparedSlot[]>();

  let bookingIdx = 0;
  for (const wave of config.waves) {
    const prepared: PreparedSlot[] = [];

    for (const _booking of wave.bookings) {
      const rb = resolved.bookings[bookingIdx++];

      const searchParams: SearchParams = {
        csrf: client.csrf,
        groupOneId: resolved.groupOneId,
        groupTwoId: resolved.groupTwoId,
        activityId: rb.activityId,
        venueId: rb.venueId,
        subVenueId: rb.subVenueId,
        dateFrom: dateStr,
        dateTo: dateStr,
      };

      const { slots } = await search(client, searchParams);
      log(`  ${rb.originalName}: found ${slots.length} slots`);

      for (const slot of slots) {
        prepared.push({
          booking: rb,
          slot,
          waveName: wave.name,
        });
      }
    }

    waveSlots.set(wave.name, prepared);
  }

  if (options.dryRun) {
    log("DRY RUN — skipping fire phase");
    for (const [name, slots] of waveSlots) {
      log(`  ${name}: ${slots.length} prepared slots`);
    }
    return [];
  }

  let keepaliveTimer: NodeJS.Timeout | undefined;
  if (!options.now) {
    keepaliveTimer = startKeepalive(
      client,
      config.settings.keepalive_interval_seconds,
      log
    );
    const fireAt = buildFireTimestamp(config.settings.fire_time);
    await waitUntil(fireAt, log);
  }

  log("=== FIRING ===");
  const results: BookingResult[] = [];

  for (const wave of config.waves) {
    const prepared = waveSlots.get(wave.name) ?? [];
    log(`--- ${wave.name}: ${prepared.length} slots ---`);

    const waveResults = await Promise.allSettled(
      prepared.map(async (p) => {
        const ok = await addToCart(client, {
          csrf: client.csrf,
          result: p.slot.result,
          params: p.slot.params,
        });
        return { prepared: p, ok };
      })
    );

    for (const wr of waveResults) {
      if (wr.status === "fulfilled" && wr.value.ok) {
        results.push({
          waveName: wave.name,
          booking: wr.value.prepared.booking.originalName,
          hour: wr.value.prepared.slot.hour,
          success: true,
        });
      } else {
        const reason =
          wr.status === "rejected"
            ? String(wr.reason)
            : "slot taken or failed";
        results.push({
          waveName: wave.name,
          booking:
            wr.status === "fulfilled"
              ? wr.value.prepared.booking.originalName
              : "unknown",
          hour:
            wr.status === "fulfilled"
              ? wr.value.prepared.slot.hour
              : "unknown",
          success: false,
          error: reason,
        });
      }
    }

    const successes = results.filter(
      (r) => r.waveName === wave.name && r.success
    );
    if (successes.length > 0) {
      log(`  Checking out ${successes.length} items...`);
      const remark =
        prepared[0]?.booking.remark ?? "booking";
      const { success, url } = await checkout(client, remark);
      log(`  Checkout: ${success ? "SUCCESS" : "FAILED"} (${url})`);
    }
  }

  if (keepaliveTimer) clearInterval(keepaliveTimer);

  log("=== RESULTS ===");
  for (const r of results) {
    const status = r.success ? "OK" : `FAIL: ${r.error}`;
    log(`  [${r.waveName}] ${r.booking} @ ${r.hour}: ${status}`);
  }

  const successCount = results.filter((r) => r.success).length;
  log(`Done: ${successCount}/${results.length} slots booked`);

  return results;
}
