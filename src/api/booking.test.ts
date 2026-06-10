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
  searchWithCaptcha,
  createCaptchaSolver,
  type SearchParams,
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

describe("captcha solver (dedup + concurrency coordination)", () => {
  // Mirrors the live page: a POST form with a fresh hidden csrf + the code field.
  const CAPTCHA_HTML =
    '<h1>Solving Captcha</h1>' +
    '<form method="post" action="https://x/facilities/group_booking?search=Search">' +
    '<input type="hidden" name="csrf_test_name" value="fresh-csrf-token">' +
    '<img src="https://x/facilities/captcha_setup?t=1"><input name="captcha_response"></form>';
  const CLEAN_HTML =
    '<table id="table_exclusive"><tbody>' +
    "<tr><td>1</td><td>V</td><td>S</td><td>2026-07-25</td><td>9:00 am</td><td>10:00 am</td></tr>" +
    '</tbody></table><input id="params" value="732|284|9|2026-07-25|2026-07-25||5|73||">';
  const noop = () => {};
  const PARAMS: SearchParams = {
    csrf: "c", groupOneId: "1", groupTwoId: "2", activityId: "284",
    venueId: "9", subVenueId: "73", dateFrom: "Sat, 25 Jul 2026", dateTo: "Sat, 25 Jul 2026",
  };

  // GET always hits the captcha gate; only a POST whose BODY carries
  // captcha_response clears it (mirrors the live securimage form, which is
  // method=post — query-string codes are ignored by the server).
  function makeClient(imgBytes: () => Uint8Array) {
    let imgCalls = 0;
    const posts: { path: string; body: Record<string, string> }[] = [];
    return {
      imgCalls: () => imgCalls,
      posts,
      async getHtml(_path: string): Promise<string> {
        return CAPTCHA_HTML;
      },
      async postHtml(path: string, body: Record<string, string>): Promise<string> {
        posts.push({ path, body });
        return body.captcha_response ? CLEAN_HTML : CAPTCHA_HTML;
      },
      async getFullUrl(_url: string): Promise<Response> {
        imgCalls++;
        const b = imgBytes();
        return { arrayBuffer: async () => b.buffer } as unknown as Response;
      },
    };
  }

  function makeTg(reply: string | null = "1234") {
    let photos = 0;
    const sent: string[] = [];
    return {
      photoCount: () => photos,
      sent: () => sent,
      async sendPhoto(_img: Uint8Array, _caption: string): Promise<boolean> {
        photos++;
        return true;
      },
      async send(text: string): Promise<boolean> {
        sent.push(text);
        return true;
      },
      async awaitReply(_ms: number): Promise<string | null> {
        await new Promise((r) => setTimeout(r, 15));
        return reply;
      },
    };
  }

  it("resubmits the code as a POST form body with the page's fresh csrf", async () => {
    // The live captcha form is method=post: csrf_test_name + captcha_response
    // travel in the BODY. A GET with captcha_response in the query string is
    // silently ignored → every code (even correct) looked "rejected".
    const client = makeClient(() => Uint8Array.from([1]));
    const tg = makeTg("ai2wL");
    const res = await searchWithCaptcha(client, PARAMS, tg, noop, createCaptchaSolver());
    assert.equal(client.posts.length, 1);
    assert.equal(client.posts[0].body.captcha_response, "ai2wL");
    assert.equal(client.posts[0].body.csrf_test_name, "fresh-csrf-token");
    assert.ok(client.posts[0].path.includes("group_booking"));
    assert.equal(res.slots.length, 1);
  });

  it("sends ONE photo when concurrent searches share a solver and hit captcha", async () => {
    const client = makeClient(() => Uint8Array.from([1, 2, 3]));
    const tg = makeTg();
    const solver = createCaptchaSolver();
    const [a, b] = await Promise.all([
      searchWithCaptcha(client, PARAMS, tg, noop, solver),
      searchWithCaptcha(client, PARAMS, tg, noop, solver),
    ]);
    assert.equal(tg.photoCount(), 1);
    assert.equal(client.imgCalls(), 1);
    assert.equal(a.slots.length, 1);
    assert.equal(b.slots.length, 1);
  });

  it("sends ONE photo across many searches even when the image changes (prime-then-burst)", async () => {
    // Real securimage serves a NEW random image each fetch, so a per-round
    // hash guard can't dedup. The solver must remember it already has a code
    // and reuse it — one photo for the whole run, not one per search.
    let n = 0;
    const client = makeClient(() => Uint8Array.from([++n]));
    const tg = makeTg();
    const solver = createCaptchaSolver();
    for (let i = 0; i < 10; i++) {
      await searchWithCaptcha(client, PARAMS, tg, noop, solver);
    }
    assert.equal(tg.photoCount(), 1);
    assert.equal(client.imgCalls(), 1);
  });

  it("re-arms after invalidate (rejected code) and sends a fresh photo", async () => {
    const client = makeClient(() => Uint8Array.from([1]));
    const tg = makeTg();
    const solver = createCaptchaSolver();
    const c1 = await solver.solve(client, CAPTCHA_HTML, tg, noop);
    assert.equal(tg.photoCount(), 1);
    const c2 = await solver.solve(client, CAPTCHA_HTML, tg, noop); // sticky reuse
    assert.equal(c2, c1);
    assert.equal(tg.photoCount(), 1); // no new photo while the code is good
    solver.invalidate(c1); // resubmit still showed captcha -> code is stale
    await solver.solve(client, CAPTCHA_HTML, tg, noop); // fresh solve
    assert.equal(tg.photoCount(), 2);
  });

  function makeOcr(reply: string | null) {
    let calls = 0;
    return {
      calls: () => calls,
      async read(_img: Uint8Array): Promise<string | null> {
        calls++;
        return reply;
      },
    };
  }

  it("uses an OCR read and sends no photo", async () => {
    const client = makeClient(() => Uint8Array.from([5]));
    const tg = makeTg();
    const ocr = makeOcr("AbCdE");
    const solver = createCaptchaSolver(ocr);
    const code = await solver.solve(client, CAPTCHA_HTML, tg, noop);
    assert.equal(code, "AbCdE");
    assert.equal(tg.photoCount(), 0); // machine solved it — no human tap
    assert.equal(ocr.calls(), 1);
  });

  it("falls back to Telegram when OCR returns null", async () => {
    const client = makeClient(() => Uint8Array.from([5]));
    const tg = makeTg();
    const solver = createCaptchaSolver(makeOcr(null));
    const code = await solver.solve(client, CAPTCHA_HTML, tg, noop);
    assert.equal(code, "1234"); // the human reply
    assert.equal(tg.photoCount(), 1);
  });

  it("tries OCR once; a rejected read falls back to a human photo", async () => {
    const client = makeClient(() => Uint8Array.from([5]));
    const tg = makeTg();
    const ocr = makeOcr("WRONG");
    const solver = createCaptchaSolver(ocr);
    const c1 = await solver.solve(client, CAPTCHA_HTML, tg, noop);
    assert.equal(c1, "WRONG");
    assert.equal(tg.photoCount(), 0);
    solver.invalidate(c1); // OCR guess was rejected on resubmit
    const c2 = await solver.solve(client, CAPTCHA_HTML, tg, noop);
    assert.equal(c2, "1234"); // human, not OCR again
    assert.equal(tg.photoCount(), 1);
    assert.equal(ocr.calls(), 1); // OCR not retried
  });

  function makeLogger() {
    const calls: { code: string }[] = [];
    return {
      calls,
      log(_img: Uint8Array, code: string): void {
        calls.push({ code });
      },
    };
  }

  it("banks a sample only after confirm (verified label)", async () => {
    const client = makeClient(() => Uint8Array.from([5]));
    const logger = makeLogger();
    const solver = createCaptchaSolver(null, logger);
    const code = await solver.solve(client, CAPTCHA_HTML, makeTg(), noop);
    assert.equal(logger.calls.length, 0); // not logged until confirmed
    solver.confirm(code);
    assert.equal(logger.calls.length, 1);
    assert.equal(logger.calls[0].code, "1234");
  });

  it("does NOT log a typo: invalidate discards the sample", async () => {
    const client = makeClient(() => Uint8Array.from([5]));
    const logger = makeLogger();
    const solver = createCaptchaSolver(null, logger);
    const code = await solver.solve(client, CAPTCHA_HTML, makeTg(), noop);
    solver.invalidate(code); // resubmit still showed captcha → wrong code
    solver.confirm(code); // a stale confirm must not resurrect it
    assert.equal(logger.calls.length, 0);
  });

  it("logs a verified OCR read too", async () => {
    const client = makeClient(() => Uint8Array.from([5]));
    const logger = makeLogger();
    const solver = createCaptchaSolver(makeOcr("AbCdE"), logger);
    const code = await solver.solve(client, CAPTCHA_HTML, makeTg(), noop);
    assert.equal(code, "AbCdE");
    solver.confirm(code);
    assert.equal(logger.calls.length, 1);
    assert.equal(logger.calls[0].code, "AbCdE");
  });

  it("logs once across a confirmed burst", async () => {
    const client = makeClient(() => Uint8Array.from([5]));
    const logger = makeLogger();
    const solver = createCaptchaSolver(null, logger);
    const code = await solver.solve(client, CAPTCHA_HTML, makeTg(), noop);
    solver.confirm(code);
    solver.confirm(code); // duplicate confirms from other burst callers
    solver.confirm(code);
    assert.equal(logger.calls.length, 1);
  });

  it("echoes the human's code on read, then confirms it worked", async () => {
    const client = makeClient(() => Uint8Array.from([5]));
    const tg = makeTg("ai2wL");
    const solver = createCaptchaSolver();
    const code = await solver.solve(client, CAPTCHA_HTML, tg, noop);
    assert.equal(code, "ai2wL");
    assert.equal(tg.sent().length, 1);
    assert.match(tg.sent()[0], /Got captcha code/);
    assert.match(tg.sent()[0], /ai2wL/);
    solver.confirm(code);
    assert.equal(tg.sent().length, 2);
    assert.match(tg.sent()[1], /accepted/i);
  });

  it("tells the human their code was rejected on invalidate", async () => {
    const client = makeClient(() => Uint8Array.from([5]));
    const tg = makeTg("WR0NG");
    const solver = createCaptchaSolver();
    const code = await solver.solve(client, CAPTCHA_HTML, tg, noop);
    solver.invalidate(code);
    assert.equal(tg.sent().length, 2);
    assert.match(tg.sent()[1], /rejected/i);
    assert.match(tg.sent()[1], /WR0NG/);
  });

  it("fires the accept/reject echo at most once (burst-safe)", async () => {
    const client = makeClient(() => Uint8Array.from([5]));
    const tg = makeTg("ai2wL");
    const solver = createCaptchaSolver();
    const code = await solver.solve(client, CAPTCHA_HTML, tg, noop);
    solver.confirm(code);
    solver.confirm(code); // duplicate confirms from other burst callers
    // 1 ack + 1 accepted, no second accepted
    assert.equal(tg.sent().filter((m) => /accepted/i.test(m)).length, 1);
  });

  it("stays silent for an OCR solve (no human reply to confirm)", async () => {
    const client = makeClient(() => Uint8Array.from([5]));
    const tg = makeTg();
    const solver = createCaptchaSolver(makeOcr("AbCdE"));
    const code = await solver.solve(client, CAPTCHA_HTML, tg, noop);
    assert.equal(code, "AbCdE");
    solver.confirm(code);
    assert.equal(tg.sent().length, 0); // machine path never echoes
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
