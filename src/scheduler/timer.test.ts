import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  calcTargetDate,
  parseFireTime,
  msUntil,
  toIsoDate,
  enumerateDateWindow,
} from "./timer.js";

describe("calcTargetDate", () => {
  it("adds booking_window_days to today", () => {
    const base = new Date("2026-05-24T00:00:00+08:00");
    const target = calcTargetDate(62, base);
    assert.equal(target.getFullYear(), 2026);
    assert.equal(target.getMonth(), 6); // July = 6
    assert.equal(target.getDate(), 25);
  });
});

describe("parseFireTime", () => {
  it("parses HH:MM:SS into components", () => {
    const { hours, minutes, seconds } = parseFireTime("09:00:00");
    assert.equal(hours, 9);
    assert.equal(minutes, 0);
    assert.equal(seconds, 0);
  });
});

describe("msUntil", () => {
  it("returns positive ms when target is in future", () => {
    const now = new Date("2026-05-24T08:55:00");
    const target = new Date("2026-05-24T09:00:00");
    assert.ok(msUntil(target, now) > 0);
    assert.equal(msUntil(target, now), 5 * 60 * 1000);
  });

  it("returns 0 when target is in past", () => {
    const now = new Date("2026-05-24T09:01:00");
    const target = new Date("2026-05-24T09:00:00");
    assert.equal(msUntil(target, now), 0);
  });
});

describe("toIsoDate", () => {
  it("formats a date as YYYY-MM-DD in local time", () => {
    const d = new Date(2026, 6, 5); // 5 Jul 2026, local
    assert.equal(toIsoDate(d), "2026-07-05");
  });

  it("zero-pads single-digit month and day", () => {
    assert.equal(toIsoDate(new Date(2026, 0, 5)), "2026-01-05");
  });
});

describe("enumerateDateWindow", () => {
  it("returns rangeDays dates ending at the target (inclusive)", () => {
    const target = new Date(2026, 6, 10); // 10 Jul 2026
    const dates = enumerateDateWindow(target, 7);
    assert.equal(dates.length, 7);
    assert.equal(toIsoDate(dates[0]), "2026-07-04");
    assert.equal(toIsoDate(dates[6]), "2026-07-10");
  });

  it("returns just the target when rangeDays is 1", () => {
    const target = new Date(2026, 6, 10);
    const dates = enumerateDateWindow(target, 1);
    assert.equal(dates.length, 1);
    assert.equal(toIsoDate(dates[0]), "2026-07-10");
  });
});
