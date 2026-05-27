import "dotenv/config";
import { authenticate } from "./src/auth/saml.js";
import { ReboksClient } from "./src/api/client.js";
import { resolveFilters } from "./src/api/filters.js";
import { search, formatDate, initExclusiveSession } from "./src/api/booking.js";
import { loadConfig } from "./src/config/loader.js";
import { calcTargetDate } from "./src/scheduler/timer.js";

async function main() {
  const config = loadConfig();
  const username = process.env.NUS_USERNAME!;
  const password = process.env.NUS_PASSWORD!;

  console.log("Authenticating...");
  const cookies = await authenticate(username, password, { headless: true });
  const client = new ReboksClient(cookies);

  await client.getHtml("/profile/supplementary");
  await client.post("/profile/supplementary", {
    csrf_test_name: client.csrf,
    sid: config.settings.group_sid,
  });
  await initExclusiveSession(client);

  const allBookings = config.waves.flatMap((w) => w.bookings);
  const resolved = await resolveFilters(client, config.settings, allBookings);

  const targetDate = calcTargetDate(config.settings.booking_window_days);
  const dateStr = formatDate(targetDate);
  console.log(`\nChecking ALL slots for: ${dateStr}\n`);

  for (const rb of resolved.bookings) {
    const { slots } = await search(client, {
      csrf: client.csrf,
      groupOneId: resolved.groupOneId,
      groupTwoId: resolved.groupTwoId,
      activityId: rb.activityId,
      venueId: rb.venueId,
      subVenueId: rb.subVenueId,
      dateFrom: dateStr,
      dateTo: dateStr,
    });

    if (slots.length > 0) {
      console.log(`✓ ${rb.originalName}:`);
      for (const s of slots) {
        console.log(`    ${s.timeFrom} - ${s.timeTo}`);
      }
    } else {
      console.log(`✗ ${rb.originalName}: NO SLOTS`);
    }
  }
}

main().catch(console.error);
