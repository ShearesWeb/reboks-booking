import "dotenv/config";
import { runBot } from "./bot.js";
import { syncCatalog } from "./src/sync/catalog.js";
import { authenticate } from "./src/auth/saml.js";
import { ReboksClient } from "./src/api/client.js";
import { resolveFilters } from "./src/api/filters.js";
import { initExclusiveSession, search, formatDate, type SearchParams } from "./src/api/booking.js";
import { calcTargetDate } from "./src/scheduler/timer.js";
import { loadConfig } from "./src/config/loader.js";
import { harvest } from "./src/cache/harvest.js";
import { createTelegram } from "./src/notify/telegram.js";

const command = process.argv[2];
const flags = process.argv.slice(3);

function log(msg: string): void {
  console.log(`[${new Date().toISOString()}] ${msg}`);
}

async function main(): Promise<void> {
  switch (command) {
    case "book": {
      const now = flags.includes("--now");
      const dryRun = flags.includes("--dry-run");
      const headful = flags.includes("--headful");
      await runBot({ now, dryRun, headful });
      break;
    }

    case "sync": {
      const username = process.env.NUS_USERNAME;
      const password = process.env.NUS_PASSWORD;
      if (!username || !password) {
        console.error("Set NUS_USERNAME and NUS_PASSWORD in .env");
        process.exit(1);
      }
      log("Authenticating...");
      const cookies = await authenticate(username, password);
      const client = new ReboksClient(cookies);
      await client.getHtml("/home");
      log("Syncing catalog...");
      const outPath = await syncCatalog(client);
      log(`Catalog written to ${outPath}`);
      break;
    }

    case "verify": {
      const username = process.env.NUS_USERNAME;
      const password = process.env.NUS_PASSWORD;
      if (!username || !password) {
        console.error("Set NUS_USERNAME and NUS_PASSWORD in .env");
        process.exit(1);
      }
      log("Authenticating...");
      const cookies = await authenticate(username, password);
      log(`Got ${Object.keys(cookies).length} cookies`);
      const client = new ReboksClient(cookies);
      await client.getHtml("/profile/supplementary");
      log(`CSRF: ${client.csrf.substring(0, 8)}...`);

      const config = loadConfig();
      log(`Selecting group: ${config.settings.group_sid}`);
      await client.post("/profile/supplementary", {
        csrf_test_name: client.csrf,
        sid: config.settings.group_sid,
      });

      log("Initializing exclusive booking session...");
      await initExclusiveSession(client);

      const allBookings = config.waves.flatMap((w) => w.bookings);
      log(`Resolving ${allBookings.length} bookings...`);
      const resolved = await resolveFilters(
        client,
        config.settings,
        allBookings
      );
      log("All filters resolved successfully:");
      for (const b of resolved.bookings) {
        log(
          `  ${b.originalName} → activity=${b.activityId} venue=${b.venueId} sub=${b.subVenueId}`
        );
      }
      log(`Max booking date: ${resolved.maxDate}`);

      const targetDate = calcTargetDate(config.settings.booking_window_days);
      const dateStr = formatDate(targetDate);
      log(`Target date: ${dateStr}`);
      log("Test searching for first booking...");
      const firstBooking = resolved.bookings[0];
      const searchParams: SearchParams = {
        csrf: client.csrf,
        groupOneId: resolved.groupOneId,
        groupTwoId: resolved.groupTwoId,
        activityId: firstBooking.activityId,
        venueId: firstBooking.venueId,
        subVenueId: firstBooking.subVenueId,
        dateFrom: dateStr,
        dateTo: dateStr,
      };
      const { slots, params: serverParams } = await search(
        client,
        searchParams
      );
      log(`Search returned ${slots.length} slots`);
      for (const s of slots.slice(0, 5)) {
        log(
          `  Row ${s.rowNum}: ${s.subVenue} ${s.date} ${s.timeFrom}-${s.timeTo}`
        );
      }
      if (slots.length > 5) log(`  ... and ${slots.length - 5} more`);
      log(`Server params: ${serverParams}`);
      log("Verification complete — all systems operational");
      break;
    }

    case "harvest": {
      const username = process.env.NUS_USERNAME;
      const password = process.env.NUS_PASSWORD;
      if (!username || !password) {
        console.error("Set NUS_USERNAME and NUS_PASSWORD in .env");
        process.exit(1);
      }
      log("Authenticating...");
      const cookies = await authenticate(username, password);
      const client = new ReboksClient(cookies);
      await client.getHtml("/profile/supplementary");
      const config = loadConfig();
      log(`Selecting group: ${config.settings.group_sid}`);
      await client.post("/profile/supplementary", {
        csrf_test_name: client.csrf,
        sid: config.settings.group_sid,
      });
      await initExclusiveSession(client);
      const allBookings = config.waves.flatMap((w) => w.bookings);
      const tg = createTelegram();
      if (!tg) log("WARN: Telegram not configured — captcha solving will fail if prompted");
      await harvest(client, config.settings, allBookings, tg, log);
      break;
    }

    default:
      console.log(`Usage:
  npm run book                     Full booking flow (waits for fire_time)
  npm run book -- --now            Book immediately (skip timer)
  npm run book -- --now --dry-run  Dry run (search only, no checkout)
  npm run sync                     Sync venue catalog to docs/catalog.md
  npm run verify                   Verify auth + filter resolution
  npm run harvest                  Harvest add-to-cart recipes into booking-cache.json`);
      process.exit(command ? 1 : 0);
  }
}

main().catch((err) => {
  console.error("Fatal:", err);
  process.exit(1);
});
