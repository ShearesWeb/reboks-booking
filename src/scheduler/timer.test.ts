import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { calcTargetDate, parseFireTime, msUntil } from "./timer.js";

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
