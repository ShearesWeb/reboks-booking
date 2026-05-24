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
  initExclusiveSession,
  type SearchParams,
  type SlotInfo,
} from "./api/booking.js";
import {
  calcTargetDate,
  buildFireTimestamp,
  waitUntil,
  startKeepalive,
} from "./scheduler/timer.js";
import type { Config } from "./config/schema.js";

interface PreparedBooking {
  booking: ResolvedBooking;
  slots: SlotInfo[];
  serverParams: string;
  waveName: string;
}

interface BookingResult {
  waveName: string;
  booking: string;
  slotsAdded: number;
  success: boolean;
  error?: string;
}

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

async function searchAllWaves(
  client: ReboksClient,
  config: Config,
  resolved: { groupOneId: string; groupTwoId: string; bookings: ResolvedBooking[] },
  dateStr: string,
  log: (msg: string) => void
): Promise<Map<string, PreparedBooking[]>> {
  const waveBookings = new Map<string, PreparedBooking[]>();
  let bookingIdx = 0;

  for (const wave of config.waves) {
    const prepared: PreparedBooking[] = [];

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

      const { slots, params: serverParams } = await search(
        client,
        searchParams
      );

      const desiredHours = new Set(rb.hours);
      const matched = slots.filter((s) =>
        desiredHours.has(normalizeHour(s.timeFrom))
      );
      log(
        `  ${rb.originalName}: ${slots.length} total, ${matched.length} matching hours [${rb.hours.join(", ")}]`
      );

      prepared.push({
        booking: rb,
        slots: matched,
        serverParams,
        waveName: wave.name,
      });
    }

    waveBookings.set(wave.name, prepared);
  }

  return waveBookings;
}

export async function runBot(options: {
  now?: boolean;
  dryRun?: boolean;
  configPath?: string;
  headful?: boolean;
}): Promise<BookingResult[]> {
  const config = loadConfig(options.configPath);
  log("Config loaded");

  const username = process.env.NUS_USERNAME;
  const password = process.env.NUS_PASSWORD;
  if (!username || !password) {
    throw new Error("Set NUS_USERNAME and NUS_PASSWORD in .env");
  }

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
  const resolved = await resolveFilters(
    client,
    config.settings,
    allBookings
  );
  log(`Filters resolved. Max date: ${resolved.maxDate}`);

  const targetDate = calcTargetDate(config.settings.booking_window_days);
  const dateStr = formatDate(targetDate);
  log(`Target date: ${dateStr}`);

  if (options.dryRun) {
    log("DRY RUN — searching now to preview available slots...");
    const dryResults = await searchAllWaves(client, config, resolved, dateStr, log);
    for (const [name, bookings] of dryResults) {
      for (const b of bookings) {
        log(
          `  ${name}/${b.booking.originalName}: ${b.slots.length} slots`
        );
      }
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

  log("Searching for available slots...");
  const waveBookings = await searchAllWaves(client, config, resolved, dateStr, log);

  const results: BookingResult[] = [];

  for (const wave of config.waves) {
    const prepared = waveBookings.get(wave.name) ?? [];
    log(`--- ${wave.name}: ${prepared.length} bookings ---`);

    const nonEmpty = prepared.filter((p) => p.slots.length > 0);
    const waveResults = await Promise.allSettled(
      nonEmpty.map(async (p) => {
        const rowNums = p.slots.map((s) => s.rowNum).join("|");
        const ok = await addToCart(client, {
          csrf: client.csrf,
          result: rowNums,
          params: p.serverParams,
        });
        return { prepared: p, ok };
      })
    );

    for (const p of prepared.filter((p) => p.slots.length === 0)) {
      results.push({
        waveName: wave.name,
        booking: p.booking.originalName,
        slotsAdded: 0,
        success: false,
        error: "no matching slots available",
      });
    }

    for (const wr of waveResults) {
      if (wr.status === "fulfilled" && wr.value.ok) {
        results.push({
          waveName: wave.name,
          booking: wr.value.prepared.booking.originalName,
          slotsAdded: wr.value.prepared.slots.length,
          success: true,
        });
      } else {
        const reason =
          wr.status === "rejected"
            ? String(wr.reason)
            : "add-to-cart failed";
        results.push({
          waveName: wave.name,
          booking:
            wr.status === "fulfilled"
              ? wr.value.prepared.booking.originalName
              : "unknown",
          slotsAdded: 0,
          success: false,
          error: reason,
        });
      }
    }

  }

  const totalAdded = results.filter((r) => r.success).reduce(
    (sum, r) => sum + r.slotsAdded,
    0
  );
  if (totalAdded > 0) {
    log(`Checking out ${totalAdded} slots...`);
    const remark = config.waves
      .flatMap((w) => waveBookings.get(w.name) ?? [])
      .find((p) => p.slots.length > 0)?.booking.remark ?? "booking";
    const { success, url } = await checkout(client, remark);
    log(`Checkout: ${success ? "SUCCESS" : "FAILED"} (${url})`);
  }

  if (keepaliveTimer) clearInterval(keepaliveTimer);

  log("=== RESULTS ===");
  for (const r of results) {
    const status = r.success
      ? `OK (${r.slotsAdded} slots)`
      : `FAIL: ${r.error}`;
    log(`  [${r.waveName}] ${r.booking}: ${status}`);
  }

  const successCount = results.filter((r) => r.success).length;
  log(`Done: ${successCount}/${results.length} bookings`);

  return results;
}
