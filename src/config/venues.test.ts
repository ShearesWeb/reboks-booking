import { test } from "node:test";
import assert from "node:assert/strict";
import {
  buildResultFromStart,
  buildParams,
  loadVenues,
  VENUE_DEFAULT_SLOT_START,
} from "./venues.js";

test("buildResultFromStart: 09:00 grid maps hours to time-ordered rows", () => {
  // 09:00 = row 1, so 16:00 = row 8, 17:00 = row 9, 18:00 = row 10.
  assert.deepEqual(buildResultFromStart(["16:00", "17:00"], "09:00"), {
    result: "8|9",
    missing: [],
  });
  assert.deepEqual(
    buildResultFromStart(["18:00", "19:00", "20:00", "21:00", "22:00"], "09:00"),
    { result: "10|11|12|13|14", missing: [] },
  );
});

test("buildResultFromStart: after-hours grid starts at row 1", () => {
  assert.deepEqual(buildResultFromStart(["21:00", "22:00"], "21:00"), {
    result: "1|2",
    missing: [],
  });
});

test("buildResultFromStart: hour earlier than slotStart is missing", () => {
  assert.deepEqual(buildResultFromStart(["08:00", "10:00"], "09:00"), {
    result: "2",
    missing: ["08:00"],
  });
});

test("buildResultFromStart: off-grid (half-hour) hour is missing", () => {
  assert.deepEqual(buildResultFromStart(["09:30"], "09:00"), {
    result: "",
    missing: ["09:30"],
  });
});

test("buildParams: 732 and 5 constants, IDs and ISO dates in place", () => {
  const params = buildParams(
    { activityId: "284", venueId: "9", subVenueId: "72" },
    "2026-08-02",
    "2026-08-02",
  );
  assert.equal(params, "732|284|9|2026-08-02|2026-08-02||5|72||");
});

test("venues.json loads, is non-empty, and uses known default", () => {
  const venues = loadVenues();
  assert.ok(venues.length > 0);
  // Daytime venues omit slotStart and fall back to the 09:00 default.
  const daytime = venues.find((v) => v.slotStart === undefined);
  assert.ok(daytime);
  assert.equal(VENUE_DEFAULT_SLOT_START, "09:00");
});
