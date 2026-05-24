import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildSearchUrl,
  buildAddToCartUrl,
  formatDate,
} from "./booking.js";

describe("formatDate", () => {
  it("formats date as 'Day, DD Mon YYYY'", () => {
    const d = new Date("2026-07-25T00:00:00+08:00");
    const formatted = formatDate(d);
    assert.equal(formatted, "Sat, 25 Jul 2026");
  });
});

describe("buildSearchUrl", () => {
  it("builds correct search URL", () => {
    const url = buildSearchUrl({
      csrf: "abc123",
      groupOneId: "94",
      groupTwoId: "108",
      activityId: "284",
      venueId: "9",
      subVenueId: "73",
      dateFrom: "Sat, 25 Jul 2026",
      dateTo: "Sat, 25 Jul 2026",
    });
    assert.ok(url.includes("csrf_test_name=abc123"));
    assert.ok(url.includes("group_filter_one=94"));
    assert.ok(url.includes("group_filter_two=108"));
    assert.ok(url.includes("group_activity_filter=284"));
    assert.ok(url.includes("group_venue_filter=9"));
    assert.ok(url.includes("group_subvenue_filter=73"));
    assert.ok(url.includes("search=Search"));
  });
});

describe("buildAddToCartUrl", () => {
  it("builds correct add-to-cart URL", () => {
    const url = buildAddToCartUrl({
      csrf: "abc123",
      result: "1|2",
      params: "732|284|9|2026-07-25|2026-07-25||5|73||",
    });
    assert.ok(url.includes("csrf_test_name=abc123"));
    assert.ok(url.includes("add_cart=Add+to+shopping+cart"));
    assert.ok(url.includes("result=1%7C2"));
    assert.ok(url.includes("params=732%7C284%7C9"));
  });
});
