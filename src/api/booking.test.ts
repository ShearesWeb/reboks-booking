import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildSearchUrl,
  buildAddToCartUrl,
  parseSearchResults,
  formatDate,
  normalizeHour,
  isCaptchaPage,
  swapParamsDate,
  buildResult,
  extractHourRows,
  parseCartDeletions,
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

describe("normalizeHour", () => {
  it("normalizes 12-hour am/pm to 24-hour H:MM", () => {
    assert.equal(normalizeHour("9:00 am"), "9:00");
    assert.equal(normalizeHour("10:00 PM"), "22:00");
    assert.equal(normalizeHour("12:00 am"), "0:00");
    assert.equal(normalizeHour("12:00 pm"), "12:00");
  });
  it("passes through 24-hour values unchanged in H:MM form", () => {
    assert.equal(normalizeHour("18:00"), "18:00");
    assert.equal(normalizeHour("21:00"), "21:00");
  });
});

describe("isCaptchaPage", () => {
  it("detects the securimage captcha challenge page", () => {
    assert.equal(isCaptchaPage("<h1>Solving Captcha</h1>"), true);
    assert.equal(isCaptchaPage('<img src="x/captcha_setup?t=1">'), true);
    assert.equal(isCaptchaPage('<input name="captcha_response">'), true);
  });
  it("returns false for a normal results page", () => {
    assert.equal(isCaptchaPage('<table id="table_exclusive"></table>'), false);
  });
});

describe("swapParamsDate", () => {
  it("replaces the from/to date fields (positions 3 and 4)", () => {
    const out = swapParamsDate(
      "732|284|9|2026-07-25|2026-07-25||5|73||",
      "2026-08-01",
      "2026-08-01",
    );
    assert.equal(out, "732|284|9|2026-08-01|2026-08-01||5|73||");
  });
  it("replaces asymmetric from/to dates independently", () => {
    const out = swapParamsDate(
      "732|284|9|2026-07-25|2026-07-26||5|73||",
      "2026-08-01",
      "2026-08-02",
    );
    assert.equal(out, "732|284|9|2026-08-01|2026-08-02||5|73||");
  });
  it("throws on a malformed params token", () => {
    assert.throws(
      () => swapParamsDate("bad", "2026-08-01", "2026-08-01"),
      /malformed params/,
    );
  });
});

describe("buildResult", () => {
  const hourRows = { "9:00": 1, "10:00": 2, "16:00": 8 };
  it("maps desired hours to row indices joined by |", () => {
    const { result, missing } = buildResult(hourRows, ["9:00", "10:00"]);
    assert.equal(result, "1|2");
    assert.deepEqual(missing, []);
  });
  it("normalizes the requested hours before lookup", () => {
    const { result } = buildResult(hourRows, ["09:00"]);
    assert.equal(result, "1");
  });
  it("reports hours missing from the mapping", () => {
    const { result, missing } = buildResult(hourRows, ["9:00", "23:00"]);
    assert.equal(result, "1");
    assert.deepEqual(missing, ["23:00"]);
  });
});

describe("extractHourRows", () => {
  it("maps normalized start hour to its row number", () => {
    const slots = [
      { rowNum: "1", venue: "v", subVenue: "s", date: "2026-07-25", timeFrom: "9:00 am", timeTo: "10:00 am" },
      { rowNum: "2", venue: "v", subVenue: "s", date: "2026-07-25", timeFrom: "10:00 am", timeTo: "11:00 am" },
    ];
    assert.deepEqual(extractHourRows(slots), { "9:00": 1, "10:00": 2 });
  });
});

describe("parseCartDeletions", () => {
  it("extracts shopping-cart item id and booking id per row", () => {
    const html = `
      <a class="deleteFacility" data-id="2538244" data-booking-id="1659202" data-options='{"subvenueName":"Swimming Lane 5","bookingAt":"2026-07-26","timeFrom":"09:00:00","timeTo":"10:00:00"}'></a>
      <a class="deleteFacility" data-id="2538245" data-booking-id="1659203" data-options='{"subvenueName":"Swimming Lane 5","bookingAt":"2026-07-26","timeFrom":"10:00:00","timeTo":"11:00:00"}'></a>
    `;
    const dels = parseCartDeletions(html);
    assert.equal(dels.length, 2);
    assert.equal(dels[0].itemId, "2538244");
    assert.equal(dels[0].bookingId, "1659202");
    assert.equal(dels[1].itemId, "2538245");
  });
  it("returns empty array when cart is empty", () => {
    assert.deepEqual(parseCartDeletions("<div>empty</div>"), []);
  });
});

describe("in-window slot filtering (fire-time guard)", () => {
  // Reproduces the USC after-hours bug: site offered 7am/8am rows for an
  // "after hours" activity. Wanting 21:00 must select NOTHING from those rows —
  // never positionally grab row 1/2.
  const slots = [
    { rowNum: "1", venue: "v", subVenue: "s", date: "d", timeFrom: "07:00 AM", timeTo: "08:00 AM" },
    { rowNum: "2", venue: "v", subVenue: "s", date: "d", timeFrom: "08:00 AM", timeTo: "09:00 AM" },
    { rowNum: "8", venue: "v", subVenue: "s", date: "d", timeFrom: "04:00 PM", timeTo: "05:00 PM" },
    { rowNum: "9", venue: "v", subVenue: "s", date: "d", timeFrom: "05:00 PM", timeTo: "06:00 PM" },
    { rowNum: "13", venue: "v", subVenue: "s", date: "d", timeFrom: "09:00 PM", timeTo: "10:00 PM" },
    { rowNum: "14", venue: "v", subVenue: "s", date: "d", timeFrom: "10:00 PM", timeTo: "11:00 PM" },
  ];
  const inWindow = (hours: string[]) => {
    const wanted = new Set(hours.map(normalizeHour));
    const kept = slots.filter((s) => wanted.has(normalizeHour(s.timeFrom)));
    return buildResult(extractHourRows(kept), hours);
  };

  it("books only real evening rows for [21:00,22:00], never 7/8am", () => {
    assert.deepEqual(inWindow(["21:00", "22:00"]), { result: "13|14", missing: [] });
  });
  it("books only the real 4-6pm rows for swimming", () => {
    assert.deepEqual(inWindow(["16:00", "17:00"]), { result: "8|9", missing: [] });
  });
  it("books nothing (not row 1/2) when the window has no matching slot", () => {
    assert.deepEqual(inWindow(["19:00"]), { result: "", missing: ["19:00"] });
  });
});
