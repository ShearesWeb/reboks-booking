import "dotenv/config";
import { runBot } from "./bot.js";
import { syncCatalog } from "./sync/catalog.js";
import { authenticate } from "./auth/saml.js";
import { ReboksClient } from "./api/client.js";
import { resolveFilters } from "./api/filters.js";
import { loadConfig } from "./config/loader.js";

const command = process.argv[2];
const flags = process.argv.slice(3);

function log(msg: string): void {
  console.log(`[${new Date().toISOString()}] ${msg}`);
}

async function main(): Promise<void> {
  switch (command) {
    case "book": {
      const now = flags.includes("--now");
      await runBot({ now });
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
      await client.getHtml("/home");
      log(`CSRF: ${client.csrf.substring(0, 8)}...`);

      const config = loadConfig();
      log(`Selecting group: ${config.settings.group_sid}`);
      await client.post("/profile/supplementary", {
        sid: config.settings.group_sid,
      });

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
      log("Verification complete — all filters valid");
      break;
    }

    default:
      console.log(`Usage:
  npm run book              Full booking flow (waits for fire_time)
  npm run book -- --now     Book immediately (ad-hoc)
  npm run sync              Sync venue catalog to docs/catalog.md
  npm run verify            Dry-run: auth + resolve filters only`);
      process.exit(command ? 1 : 0);
  }
}

main().catch((err) => {
  console.error("Fatal:", err);
  process.exit(1);
});
