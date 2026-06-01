import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { ConfigSchema } from "./schema.js";

const baseSettings = {
  booking_window_days: 62,
  booking_range_days: 7,
  fire_time: "09:00:00",
  pre_warm_minutes: 5,
  keepalive_interval_seconds: 30,
  group_sid: "5456-104358",
  group_one: "NUS Halls & Residential Colleges",
  group_two: "Other Sports Activity",
};
const baseWaves = [
  { name: "W", bookings: [{ activity: "A", venue: "V", sub_venue: "S", hours: ["18:00"], remark: "r" }] },
];

describe("ConfigSchema", () => {
  it("validates a correct config", () => {
    const valid = {
      settings: {
        booking_window_days: 62,
        booking_range_days: 7,
        fire_time: "09:00:00",
        pre_warm_minutes: 5,
        keepalive_interval_seconds: 30,
        group_sid: "5456-104358",
        group_one: "NUS Halls & Residential Colleges",
        group_two: "Other Sports Activity",
      },
      waves: [
        {
          name: "Wave 1",
          bookings: [
            {
              activity: "Swimming (Halls/RCs)",
              venue: "Kent Ridge - Indoor Olympic-size Swimming Pool",
              sub_venue: "Swimming Lane 5",
              hours: ["7:00", "8:00"],
              remark: "training",
            },
          ],
        },
      ],
    };
    const result = ConfigSchema.safeParse(valid);
    assert.equal(result.success, true);
  });

  it("rejects config with missing settings fields", () => {
    const invalid = {
      settings: { booking_window_days: 62 },
      waves: [],
    };
    const result = ConfigSchema.safeParse(invalid);
    assert.equal(result.success, false);
  });

  it("rejects booking with empty hours array", () => {
    const invalid = {
      settings: {
        booking_window_days: 62,
        booking_range_days: 7,
        fire_time: "09:00:00",
        pre_warm_minutes: 5,
        keepalive_interval_seconds: 30,
        group_sid: "123",
        group_one: "G1",
        group_two: "G2",
      },
      waves: [
        {
          name: "W1",
          bookings: [
            {
              activity: "A",
              venue: "V",
              sub_venue: "SV",
              hours: [],
              remark: "r",
            },
          ],
        },
      ],
    };
    const result = ConfigSchema.safeParse(invalid);
    assert.equal(result.success, false);
  });
});

describe("ConfigSchema booking_range_days", () => {
  it("accepts a positive integer booking_range_days", () => {
    const r = ConfigSchema.safeParse({ settings: baseSettings, waves: baseWaves });
    assert.equal(r.success, true);
  });
  it("rejects config missing booking_range_days", () => {
    const { booking_range_days, ...without } = baseSettings;
    const r = ConfigSchema.safeParse({ settings: without, waves: baseWaves });
    assert.equal(r.success, false);
  });
});
