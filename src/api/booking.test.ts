import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildSearchUrl,
  buildAddToCartUrl,
  parseSearchResults,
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

describe("parseSearchResults", () => {
  it("parses slots from table HTML", () => {
    const html = `
      <table id="table_exclusive">
        <thead><tr><th>No</th><th>Venue</th><th>Sub</th><th>Date</th><th>From</th><th>To</th></tr></thead>
        <tbody>
          <tr>
            <td>1</td>
            <td>Swimming Pool</td>
            <td>Lane 5</td>
            <td>2026-07-25</td>
            <td>9:00 am</td>
            <td>10:00 am</td>
          </tr>
          <tr>
            <td>2</td>
            <td>Swimming Pool</td>
            <td>Lane 5</td>
            <td>2026-07-25</td>
            <td>10:00 am</td>
            <td>11:00 am</td>
          </tr>
        </tbody>
      </table>
      <input id="params" name="params" value="732|284|9|2026-07-25|2026-07-25||5|73||" />
    `;
    const { slots, params } = parseSearchResults(html);
    assert.equal(slots.length, 2);
    assert.equal(slots[0].rowNum, "1");
    assert.equal(slots[0].subVenue, "Lane 5");
    assert.equal(slots[0].timeFrom, "9:00 am");
    assert.equal(slots[1].rowNum, "2");
    assert.equal(slots[1].timeTo, "11:00 am");
    assert.equal(params, "732|284|9|2026-07-25|2026-07-25||5|73||");
  });

  it("returns empty slots when no table", () => {
    const html = "<div>No facility found</div>";
    const { slots, params } = parseSearchResults(html);
    assert.equal(slots.length, 0);
    assert.equal(params, "");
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
