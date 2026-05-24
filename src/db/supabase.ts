import type { CartItem } from "../api/booking.js";
import type { Booking } from "../config/schema.js";

export interface AggregatedBooking {
  booked_date: string;
  venue: string;
  sub_venue: string;
  activity: string;
  time_from: string;
  time_to: string;
  remark: string | null;
}

function timeToMinutes(t: string): number {
  const [h, m] = t.split(":").map(Number);
  return h * 60 + m;
}

function minutesToTime(mins: number): string {
  const h = String(Math.floor(mins / 60)).padStart(2, "0");
  const m = String(mins % 60).padStart(2, "0");
  return `${h}:${m}:00`;
}

export function aggregateContiguous(
  items: CartItem[],
  configBookings: Booking[],
): AggregatedBooking[] {
  const bookingBySubVenue = new Map<string, Booking>();
  for (const b of configBookings) {
    bookingBySubVenue.set(b.sub_venue, b);
  }

  const groups = new Map<string, CartItem[]>();
  for (const item of items) {
    const key = `${item.date}|${item.subVenue}`;
    const list = groups.get(key) ?? [];
    list.push(item);
    groups.set(key, list);
  }

  const results: AggregatedBooking[] = [];

  for (const [, group] of groups) {
    const sorted = group.sort(
      (a, b) => timeToMinutes(a.timeFrom) - timeToMinutes(b.timeFrom)
    );

    const config = bookingBySubVenue.get(sorted[0].subVenue);

    let startMins = timeToMinutes(sorted[0].timeFrom);
    let endMins = timeToMinutes(sorted[0].timeTo);

    for (let i = 1; i < sorted.length; i++) {
      const curStart = timeToMinutes(sorted[i].timeFrom);
      const curEnd = timeToMinutes(sorted[i].timeTo);

      if (curStart <= endMins) {
        endMins = Math.max(endMins, curEnd);
      } else {
        results.push({
          booked_date: sorted[0].date,
          venue: config?.venue ?? sorted[0].subVenue,
          sub_venue: sorted[0].subVenue,
          activity: config?.activity ?? "",
          time_from: minutesToTime(startMins),
          time_to: minutesToTime(endMins),
          remark: config?.remark ?? null,
        });
        startMins = curStart;
        endMins = curEnd;
      }
    }

    results.push({
      booked_date: sorted[0].date,
      venue: config?.venue ?? sorted[0].subVenue,
      sub_venue: sorted[0].subVenue,
      activity: config?.activity ?? "",
      time_from: minutesToTime(startMins),
      time_to: minutesToTime(endMins),
      remark: config?.remark ?? null,
    });
  }

  return results;
}

export class SupabaseWriter {
  private url: string;
  private serviceKey: string;

  constructor(url: string, serviceKey: string) {
    this.url = url.replace(/\/$/, "");
    this.serviceKey = serviceKey;
  }

  async writeBookings(bookings: AggregatedBooking[]): Promise<boolean> {
    if (bookings.length === 0) return true;

    const res = await fetch(`${this.url}/rest/v1/facility_bookings`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        apikey: this.serviceKey,
        Authorization: `Bearer ${this.serviceKey}`,
        Prefer: "resolution=merge-duplicates",
      },
      body: JSON.stringify(bookings),
    });

    if (!res.ok) {
      const body = await res.text();
      console.error(`Supabase write failed: ${res.status} ${body}`);
    }

    return res.ok;
  }
}

export function createSupabaseWriter(): SupabaseWriter | null {
  const url = process.env.SUPABASE_URL;
  const key = process.env.SUPABASE_SERVICE_KEY;
  if (!url || !key) return null;
  return new SupabaseWriter(url, key);
}
