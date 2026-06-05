import { writeFileSync, readFileSync, existsSync } from "node:fs";
import type { ReboksClient } from "../api/client.js";
import type { Booking, Settings } from "./schema.js";
import { resolveFilters } from "../api/filters.js";
import { bookingKey, DEFAULT_VENUES_PATH, type VenueRecord } from "./venues.js";

// After-hours activities are separate activities whose available-slot list
// starts at their evening slot, so row 1 is the first evening hour, not 09:00.
const AFTER_HOURS_RE = /After Hours|Aft Hrs/i;
const AFTER_HOURS_SLOT_START = "21:00";

// Resolve every booking's activity/venue/subvenue IDs from its config names
// (login + AJAX only — never the captcha-gated search) and write them to
// venues.json. This is the ONLY thing that needs the live site; rows are then
// computed offline from the fixed config hours. Re-run whenever bookings.yaml
// names change. Existing manual slotStart overrides are preserved.
export async function syncVenues(
  client: ReboksClient,
  settings: Settings,
  bookings: Booking[],
  log: (m: string) => void,
  outPath?: string,
): Promise<{ path: string; count: number }> {
  const resolved = await resolveFilters(client, settings, bookings);
  const out = outPath ?? DEFAULT_VENUES_PATH;

  // Preserve any hand-set slotStart overrides from the existing file.
  const existing = new Map<string, string>();
  if (existsSync(out)) {
    try {
      const parsed = JSON.parse(readFileSync(out, "utf-8"));
      for (const v of parsed.venues ?? []) {
        if (v.slotStart) existing.set(v.key, v.slotStart);
      }
    } catch {
      // Ignore a malformed existing file — we overwrite it anyway.
    }
  }

  const venues: VenueRecord[] = bookings.map((b, i) => {
    const key = bookingKey(b);
    const rb = resolved.bookings[i];
    const rec: VenueRecord = {
      key,
      activityId: rb.activityId,
      venueId: rb.venueId,
      subVenueId: rb.subVenueId,
    };
    const slotStart =
      existing.get(key) ??
      (AFTER_HOURS_RE.test(key) ? AFTER_HOURS_SLOT_START : undefined);
    if (slotStart) rec.slotStart = slotStart;
    return rec;
  });

  writeFileSync(out, JSON.stringify({ venues }, null, 2) + "\n", "utf-8");
  log(`Wrote ${venues.length} venue records to ${out}`);
  return { path: out, count: venues.length };
}
