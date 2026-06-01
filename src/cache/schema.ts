import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { z } from "zod";

const __dirname = dirname(fileURLToPath(import.meta.url));

export const CachedBookingSchema = z.object({
  key: z.string().min(1),
  activityId: z.string().min(1),
  venueId: z.string().min(1),
  subVenueId: z.string().min(1),
  params: z.string().min(1),
  hourRows: z.record(z.string(), z.number().int()),
});

export const BookingCacheSchema = z.object({
  harvestedAt: z.string().min(1),
  bookings: z.array(CachedBookingSchema),
});

export type CachedBooking = z.infer<typeof CachedBookingSchema>;
export type BookingCache = z.infer<typeof BookingCacheSchema>;

export function bookingKey(b: {
  activity: string;
  venue: string;
  sub_venue: string;
}): string {
  return `${b.activity} @ ${b.venue} / ${b.sub_venue}`;
}

export const DEFAULT_CACHE_PATH = resolve(__dirname, "../config/booking-cache.json");

export function loadCache(path?: string): BookingCache {
  const p = path ?? DEFAULT_CACHE_PATH;
  const raw = readFileSync(p, "utf-8");
  const parsed = JSON.parse(raw);
  const result = BookingCacheSchema.safeParse(parsed);
  if (!result.success) {
    const errors = result.error.issues
      .map((i) => `  ${i.path.join(".")}: ${i.message}`)
      .join("\n");
    throw new Error(`Invalid booking cache:\n${errors}`);
  }
  return result.data;
}
