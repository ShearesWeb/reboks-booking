import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { ConfigSchema } from "./schema.js";

describe("ConfigSchema", () => {
  it("validates a correct config", () => {
    const valid = {
      settings: {
        booking_window_days: 62,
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
