import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { findByName } from "./filters.js";

describe("findByName", () => {
  it("finds item by exact name", () => {
    const items = [
      { id: "105", name: "Inter Faculty Games" },
      { id: "108", name: "Other Sports Activity" },
    ];
    const result = findByName(items, "Other Sports Activity");
    assert.equal(result.id, "108");
  });

  it("finds item by trimmed name", () => {
    const items = [
      { id: "267", name: "Badminton (Halls/RCs) " },
    ];
    const result = findByName(items, "Badminton (Halls/RCs)");
    assert.equal(result.id, "267");
  });

  it("throws when name not found", () => {
    const items = [{ id: "1", name: "A" }];
    assert.throws(
      () => findByName(items, "B"),
      /not found.*"B"/
    );
  });
});
