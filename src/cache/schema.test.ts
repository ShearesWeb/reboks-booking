import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { BookingCacheSchema, bookingKey } from "./schema.js";

describe("bookingKey", () => {
  it("builds a stable key from activity/venue/sub_venue", () => {
    assert.equal(
      bookingKey({ activity: "Swimming (Halls/RCs)", venue: "Pool", sub_venue: "Lane 4" }),
      "Swimming (Halls/RCs) @ Pool / Lane 4",
    );
  });
});

describe("BookingCacheSchema", () => {
  it("validates a well-formed cache", () => {
    const r = BookingCacheSchema.safeParse({
      harvestedAt: "2026-06-01T00:00:00.000Z",
      bookings: [
        {
          key: "A @ V / S",
          activityId: "284", venueId: "9", subVenueId: "73",
          params: "732|284|9|2026-07-25|2026-07-25||5|73||",
          hourRows: { "9:00": 1, "10:00": 2 },
        },
      ],
    });
    assert.equal(r.success, true);
  });
  it("rejects a cache entry missing params", () => {
    const r = BookingCacheSchema.safeParse({
      harvestedAt: "2026-06-01T00:00:00.000Z",
      bookings: [{ key: "A @ V / S", activityId: "1", venueId: "2", subVenueId: "3", hourRows: {} }],
    });
    assert.equal(r.success, false);
  });
});
