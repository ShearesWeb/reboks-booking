import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { ReboksClient } from "./client.js";

describe("ReboksClient", () => {
  it("constructs with cookies and formats cookie header", () => {
    const client = new ReboksClient({
      ci_session: "abc123",
      csrf_cookie_name: "token456",
    });
    const header = client.cookieHeader();
    assert.ok(header.includes("ci_session=abc123"));
    assert.ok(header.includes("csrf_cookie_name=token456"));
  });

  it("builds full URL from path", () => {
    const client = new ReboksClient({});
    const url = client.url("/facilities/group_booking");
    assert.equal(
      url,
      "https://reboks.nus.edu.sg/nus_public_web/public/index.php/facilities/group_booking"
    );
  });

  it("stores and returns CSRF token", () => {
    const client = new ReboksClient({});
    client.setCsrf("test-csrf-token");
    assert.equal(client.csrf, "test-csrf-token");
  });

  it("extracts CSRF from HTML", () => {
    const client = new ReboksClient({});
    const html = `<input type="hidden" name="csrf_test_name" value="abc123def456">`;
    client.extractCsrfFromHtml(html);
    assert.equal(client.csrf, "abc123def456");
  });
});
