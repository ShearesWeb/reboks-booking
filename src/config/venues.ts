import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { z } from "zod";

const __dirname = dirname(fileURLToPath(import.meta.url));

// Default slot grid: every daytime venue opens at 09:00 with contiguous 1-hour
// slots, so on a freshly-opened date (every slot still available) the search
// table lists them in time order with row 1 = 09:00. After-hours activities are
// separate activities whose available list starts at their own evening slot —
// they set an explicit `slotStart` to override this.
export const VENUE_DEFAULT_SLOT_START = "09:00";

export const VenueRecordSchema = z.object({
  key: z.string().min(1),
  activityId: z.string().min(1),
  venueId: z.string().min(1),
  subVenueId: z.string().min(1),
  // Hour ("HH:MM") that maps to row 1 in this venue's canonical grid.
  // Omit to use VENUE_DEFAULT_SLOT_START.
  slotStart: z.string().regex(/^\d{1,2}:\d{2}$/).optional(),
});

export const VenueFileSchema = z.object({
  venues: z.array(VenueRecordSchema),
});

export type VenueRecord = z.infer<typeof VenueRecordSchema>;

// Stable identity for a booking, shared by bookings.yaml entries and venues.json
// records so the two can be matched by key.
export function bookingKey(b: {
  activity: string;
  venue: string;
  sub_venue: string;
}): string {
  return `${b.activity} @ ${b.venue} / ${b.sub_venue}`;
}

export const DEFAULT_VENUES_PATH = resolve(__dirname, "venues.json");

export function loadVenues(path?: string): VenueRecord[] {
  const p = path ?? DEFAULT_VENUES_PATH;
  const raw = readFileSync(p, "utf-8");
  const parsed = JSON.parse(raw);
  const result = VenueFileSchema.safeParse(parsed);
  if (!result.success) {
    const errors = result.error.issues
      .map((i) => `  ${i.path.join(".")}: ${i.message}`)
      .join("\n");
    throw new Error(`Invalid venues file:\n${errors}`);
  }
  return result.data.venues;
}

function hourToMinutes(hhmm: string): number {
  const [h, m] = hhmm.split(":").map(Number);
  return h * 60 + m;
}

// Compute add-to-cart `result` rows for the configured hours from the venue's
// canonical grid. row(hour) = (hour - slotStart) / 60 + 1. An hour earlier than
// slotStart, or not on an exact 1-hour boundary, has no row and is reported as
// missing.
export function buildResultFromStart(
  hours: string[],
  slotStart: string,
): { result: string; missing: string[] } {
  const startMin = hourToMinutes(slotStart);
  const rows: number[] = [];
  const missing: string[] = [];
  for (const h of hours) {
    const diff = hourToMinutes(h) - startMin;
    if (diff < 0 || diff % 60 !== 0) {
      missing.push(h);
      continue;
    }
    rows.push(diff / 60 + 1);
  }
  return { result: rows.join("|"), missing };
}

// params token: 732 and 5 are universal constants across all venues; the rest
// is reconstructable from the IDs alone, so no search is needed at fire time.
export function buildParams(
  rec: { activityId: string; venueId: string; subVenueId: string },
  isoFrom: string,
  isoTo: string,
): string {
  return [
    "732", rec.activityId, rec.venueId,
    isoFrom, isoTo, "",
    "5", rec.subVenueId, "", "",
  ].join("|");
}
