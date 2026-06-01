# REBOKS Pre-Search Cache & Captcha Bypass Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the bot book reliably despite the new search-page captcha by harvesting each booking's add-to-cart recipe once (out of the 9am hot path) and firing date-swapped add-to-cart calls at fire time — plus fix `clearCart`, correct after-hours hours, and book a 1-week window.

**Architecture:** A new `harvest` command searches already-open dates (solving the captcha once via Telegram manual-assist), extracts each booking's `params` string + canonical hour→row mapping, and writes `src/config/booking-cache.json`. The daily `book` run loads that cache and, at fire time, builds add-to-cart requests by swapping the target date into the cached `params` and mapping desired hours to cached row indices — never touching the captcha-gated search. Booking spans the N-day window ending at the target date.

**Tech Stack:** TypeScript (ESM, `.js` import specifiers), Node.js built-in `node:test` + `node:assert/strict`, zod, js-yaml, Playwright (auth only), `fetch`.

**Spec:** `docs/superpowers/specs/2026-06-01-reboks-presearch-cache-design.md`

**Conventions (match existing code):**
- Tests use `import { describe, it } from "node:test"` and `import assert from "node:assert/strict"`.
- All intra-project imports use the `.js` extension.
- Run a single test file with `npx tsx --test src/path/to/file.test.ts`.
- Run all tests with `npm test`.
- Commit messages: no `Co-Authored-By` line (user global rule).

---

## Task 0: Branch

- [ ] **Step 1: Create a feature branch**

Run:
```bash
git checkout -b feat/presearch-cache
```
Expected: `Switched to a new branch 'feat/presearch-cache'`

- [ ] **Step 2: Commit the already-modified catalog + spec**

```bash
git add docs/catalog.md docs/superpowers/specs/2026-06-01-reboks-presearch-cache-design.md docs/superpowers/plans/2026-06-01-reboks-presearch-cache.md
git commit -m "docs: rescan catalog + add pre-search cache spec and plan"
```

---

## Task 1: Date helpers (ISO format + week window)

**Files:**
- Modify: `src/scheduler/timer.ts`
- Test: `src/scheduler/timer.test.ts`

- [ ] **Step 1: Write the failing tests**

Add to `src/scheduler/timer.test.ts` (create the file if it only has existing tests, otherwise append these `describe` blocks; keep existing imports and add the new names to the import from `./timer.js`):

```typescript
import { toIsoDate, enumerateDateWindow } from "./timer.js";

describe("toIsoDate", () => {
  it("formats a date as YYYY-MM-DD in local time", () => {
    const d = new Date(2026, 6, 5); // 5 Jul 2026, local
    assert.equal(toIsoDate(d), "2026-07-05");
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
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `npx tsx --test src/scheduler/timer.test.ts`
Expected: FAIL — `toIsoDate`/`enumerateDateWindow` are not exported.

- [ ] **Step 3: Implement the helpers**

Append to `src/scheduler/timer.ts`:

```typescript
export function toIsoDate(date: Date): string {
  const yyyy = date.getFullYear();
  const mm = String(date.getMonth() + 1).padStart(2, "0");
  const dd = String(date.getDate()).padStart(2, "0");
  return `${yyyy}-${mm}-${dd}`;
}

export function enumerateDateWindow(target: Date, rangeDays: number): Date[] {
  const dates: Date[] = [];
  for (let i = rangeDays - 1; i >= 0; i--) {
    const d = new Date(target);
    d.setDate(d.getDate() - i);
    dates.push(d);
  }
  return dates;
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `npx tsx --test src/scheduler/timer.test.ts`
Expected: PASS (existing tests + 3 new).

- [ ] **Step 5: Commit**

```bash
git add src/scheduler/timer.ts src/scheduler/timer.test.ts
git commit -m "feat: add toIsoDate + enumerateDateWindow date helpers"
```

---

## Task 2: Pure booking helpers — captcha detection, param date-swap, result builder, hour normalization

**Files:**
- Modify: `src/api/booking.ts`
- Test: `src/api/booking.test.ts`

Background: `params` is pipe-delimited as `732|<activityId>|<venueId>|<isoFrom>|<isoTo>||5|<subVenueId>||`. Positions (0-indexed) 3 and 4 are the dates. We swap those to retarget a cached recipe to a new date. `normalizeHour` currently lives in `bot.ts`; move it here so harvest and fire share one implementation.

- [ ] **Step 1: Write the failing tests**

Append to `src/api/booking.test.ts` (add the new names to the existing import from `./booking.js`):

```typescript
import {
  normalizeHour,
  isCaptchaPage,
  swapParamsDate,
  buildResult,
  extractHourRows,
} from "./booking.js";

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
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `npx tsx --test src/api/booking.test.ts`
Expected: FAIL — new functions not exported.

- [ ] **Step 3: Implement the helpers**

Add to `src/api/booking.ts` (place `normalizeHour` near the top, the rest after `parseSearchResults`):

```typescript
export function normalizeHour(timeStr: string): string {
  const m = timeStr.match(/(\d{1,2}):(\d{2})\s*(am|pm)?/i);
  if (!m) return timeStr;
  let hour = parseInt(m[1], 10);
  const min = m[2];
  const ampm = m[3]?.toLowerCase();
  if (ampm === "pm" && hour !== 12) hour += 12;
  if (ampm === "am" && hour === 12) hour = 0;
  return `${hour}:${min}`;
}

export function isCaptchaPage(html: string): boolean {
  return /Solving Captcha|captcha_setup|captcha_response/i.test(html);
}

export function swapParamsDate(
  params: string,
  isoFrom: string,
  isoTo: string,
): string {
  const parts = params.split("|");
  parts[3] = isoFrom;
  parts[4] = isoTo;
  return parts.join("|");
}

export function buildResult(
  hourRows: Record<string, number>,
  hours: string[],
): { result: string; missing: string[] } {
  const rows: number[] = [];
  const missing: string[] = [];
  for (const h of hours) {
    const key = normalizeHour(h);
    const row = hourRows[key];
    if (row === undefined) missing.push(h);
    else rows.push(row);
  }
  return { result: rows.join("|"), missing };
}

export function extractHourRows(slots: SlotInfo[]): Record<string, number> {
  const map: Record<string, number> = {};
  for (const s of slots) {
    const key = normalizeHour(s.timeFrom);
    if (!(key in map)) map[key] = parseInt(s.rowNum, 10);
  }
  return map;
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `npx tsx --test src/api/booking.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add src/api/booking.ts src/api/booking.test.ts
git commit -m "feat: add captcha detection, param date-swap, result/hour-row helpers"
```

---

## Task 3: Fix `clearCart` (CSRF + per-delete refresh) and add `parseCartDeletions`

**Files:**
- Modify: `src/api/booking.ts`
- Test: `src/api/booking.test.ts`

Background (verified live): the delete POST to `/cart/ajax/deleteFacility` must include `csrf_test_name`, and CodeIgniter regenerates the CSRF after every POST — so the cart must be re-fetched (which refreshes `client.csrf` via `getHtml`) before each delete. Field names are `booking_id` + `shopping_cart_item_id`.

- [ ] **Step 1: Write the failing test for the pure parser**

Append to `src/api/booking.test.ts` (add `parseCartDeletions` to the import):

```typescript
import { parseCartDeletions } from "./booking.js";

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
```

- [ ] **Step 2: Run test to verify it fails**

Run: `npx tsx --test src/api/booking.test.ts`
Expected: FAIL — `parseCartDeletions` not exported.

- [ ] **Step 3: Implement `parseCartDeletions` and rewrite `clearCart`**

In `src/api/booking.ts`, add the parser and replace the existing `clearCart` function body:

```typescript
export interface CartDeletion {
  itemId: string;
  bookingId: string;
}

export function parseCartDeletions(html: string): CartDeletion[] {
  const dels: CartDeletion[] = [];
  const re =
    /class="deleteFacility"\s+data-id="(\d+)"\s+data-booking-id="(\d+)"/g;
  let m;
  while ((m = re.exec(html)) !== null) {
    dels.push({ itemId: m[1], bookingId: m[2] });
  }
  return dels;
}

export async function clearCart(client: ReboksClient): Promise<number> {
  let deleted = 0;
  // CodeIgniter regenerates CSRF after each POST, so re-fetch /cart
  // (which refreshes client.csrf) before every delete.
  for (let guard = 0; guard < 50; guard++) {
    const html = await client.getHtml("/cart");
    const dels = parseCartDeletions(html);
    if (dels.length === 0) break;
    const d = dels[0];
    const res = await client.post("/cart/ajax/deleteFacility", {
      csrf_test_name: client.csrf,
      booking_id: d.bookingId,
      shopping_cart_item_id: d.itemId,
    });
    if (!res.ok) break;
    deleted++;
  }
  return deleted;
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `npx tsx --test src/api/booking.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add src/api/booking.ts src/api/booking.test.ts
git commit -m "fix: clearCart now sends CSRF and refreshes it per delete"
```

---

## Task 4: Add `booking_range_days` to config schema and fix `bookings.yaml`

**Files:**
- Modify: `src/config/schema.ts`
- Modify: `src/config/bookings.yaml`
- Test: `src/config/schema.test.ts`

- [ ] **Step 1: Write the failing test**

Append to `src/config/schema.test.ts` (reuse its existing imports of `ConfigSchema`; if it imports a helper to build settings, mirror that — otherwise inline a minimal valid settings object):

```typescript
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
```

- [ ] **Step 2: Run test to verify it fails**

Run: `npx tsx --test src/config/schema.test.ts`
Expected: FAIL — `booking_range_days` not in schema (the "accepts" case fails because the field is stripped/unknown is fine, but the "rejects missing" case fails because schema doesn't require it).

- [ ] **Step 3: Add the field to `SettingsSchema`**

In `src/config/schema.ts`, inside `SettingsSchema`, add after `booking_window_days`:

```typescript
  booking_range_days: z.number().int().positive(),
```

- [ ] **Step 4: Update `src/config/bookings.yaml`**

Under `settings:`, add below `booking_window_days: 62`:

```yaml
  booking_range_days: 7
```

Change every after-hours `hours: ["21:30", "22:30"]` to `hours: ["21:00", "22:00"]`. The five entries to change are: Stadium Field 1 after hours, USC Whole Hall after hours, MPSH6 Floorball after hours, MPSH6 Dodgeball after hours, MPSH6 Tchoukball after hours. (Search the file for `"21:30"` — there should be zero occurrences afterward.)

- [ ] **Step 5: Run tests + config load to verify**

Run: `npx tsx --test src/config/schema.test.ts`
Expected: PASS.

Run: `grep -c '"21:30"' src/config/bookings.yaml`
Expected: `0`

Run: `npx tsx -e "import('./src/config/loader.js').then(m => { m.loadConfig(); console.log('config OK'); })"`
Expected: `config OK`

- [ ] **Step 6: Commit**

```bash
git add src/config/schema.ts src/config/schema.test.ts src/config/bookings.yaml
git commit -m "feat: add booking_range_days; fix after-hours hours to on-the-hour"
```

---

## Task 5: Booking cache schema + loader

**Files:**
- Create: `src/cache/schema.ts`
- Create: `src/cache/schema.test.ts`

- [ ] **Step 1: Write the failing test**

Create `src/cache/schema.test.ts`:

```typescript
import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { BookingCacheSchema, bookingKey } from "./schema.js";

describe("bookingKey", () => {
  it("builds a stable key from activity/venue/sub_venue", () => {
    assert.equal(
      bookingKey({ activity: "Swimming (Halls/RCs)", venue: "Pool", sub_venue: "Lane 4" }),
      "Swimming (Halls/RCs) @ Pool / Lane 4",
    );
  });
});

describe("BookingCacheSchema", () => {
  it("validates a well-formed cache", () => {
    const r = BookingCacheSchema.safeParse({
      harvestedAt: "2026-06-01T00:00:00.000Z",
      bookings: [
        {
          key: "A @ V / S",
          activityId: "284", venueId: "9", subVenueId: "73",
          params: "732|284|9|2026-07-25|2026-07-25||5|73||",
          hourRows: { "9:00": 1, "10:00": 2 },
        },
      ],
    });
    assert.equal(r.success, true);
  });
  it("rejects a cache entry missing params", () => {
    const r = BookingCacheSchema.safeParse({
      harvestedAt: "2026-06-01T00:00:00.000Z",
      bookings: [{ key: "A @ V / S", activityId: "1", venueId: "2", subVenueId: "3", hourRows: {} }],
    });
    assert.equal(r.success, false);
  });
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `npx tsx --test src/cache/schema.test.ts`
Expected: FAIL — module does not exist.

- [ ] **Step 3: Implement the schema + loader**

Create `src/cache/schema.ts`:

```typescript
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { z } from "zod";

const __dirname = dirname(fileURLToPath(import.meta.url));

export const CachedBookingSchema = z.object({
  key: z.string().min(1),
  activityId: z.string().min(1),
  venueId: z.string().min(1),
  subVenueId: z.string().min(1),
  params: z.string().min(1),
  hourRows: z.record(z.string(), z.number().int()),
});

export const BookingCacheSchema = z.object({
  harvestedAt: z.string().min(1),
  bookings: z.array(CachedBookingSchema),
});

export type CachedBooking = z.infer<typeof CachedBookingSchema>;
export type BookingCache = z.infer<typeof BookingCacheSchema>;

export function bookingKey(b: {
  activity: string;
  venue: string;
  sub_venue: string;
}): string {
  return `${b.activity} @ ${b.venue} / ${b.sub_venue}`;
}

export const DEFAULT_CACHE_PATH = resolve(__dirname, "../config/booking-cache.json");

export function loadCache(path?: string): BookingCache {
  const p = path ?? DEFAULT_CACHE_PATH;
  const raw = readFileSync(p, "utf-8");
  const parsed = JSON.parse(raw);
  const result = BookingCacheSchema.safeParse(parsed);
  if (!result.success) {
    const errors = result.error.issues
      .map((i) => `  ${i.path.join(".")}: ${i.message}`)
      .join("\n");
    throw new Error(`Invalid booking cache:\n${errors}`);
  }
  return result.data;
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `npx tsx --test src/cache/schema.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add src/cache/schema.ts src/cache/schema.test.ts
git commit -m "feat: booking cache schema, loader, and bookingKey"
```

---

## Task 6: Telegram `sendPhoto` + `awaitReply` (with pure `extractReplyText`)

**Files:**
- Modify: `src/notify/telegram.ts`
- Test: `src/notify/telegram.test.ts`

- [ ] **Step 1: Write the failing test for the pure parser**

Create `src/notify/telegram.test.ts`:

```typescript
import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { extractReplyText } from "./telegram.js";

describe("extractReplyText", () => {
  const chatId = "555";
  it("returns the text of the latest message from the chat", () => {
    const updates = {
      result: [
        { update_id: 1, message: { chat: { id: 555 }, text: "ABCD" } },
        { update_id: 2, message: { chat: { id: 555 }, text: "WXYZ" } },
      ],
    };
    assert.equal(extractReplyText(updates, chatId), "WXYZ");
  });
  it("ignores messages from other chats", () => {
    const updates = { result: [{ update_id: 1, message: { chat: { id: 999 }, text: "nope" } }] };
    assert.equal(extractReplyText(updates, chatId), null);
  });
  it("returns null when there are no updates", () => {
    assert.equal(extractReplyText({ result: [] }, chatId), null);
  });
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `npx tsx --test src/notify/telegram.test.ts`
Expected: FAIL — `extractReplyText` not exported.

- [ ] **Step 3: Implement the methods + parser**

In `src/notify/telegram.ts`, add the pure helper (module scope) and two methods on the `Telegram` class. Add `import { Buffer } from "node:buffer";` if not present (it is global in Node, so optional).

```typescript
export function extractReplyText(updates: any, chatId: string): string | null {
  const results = updates?.result ?? [];
  for (let i = results.length - 1; i >= 0; i--) {
    const msg = results[i]?.message;
    if (msg && String(msg.chat?.id) === String(chatId) && typeof msg.text === "string") {
      return msg.text.trim();
    }
  }
  return null;
}
```

Add these methods inside the `Telegram` class:

```typescript
  async sendPhoto(image: Uint8Array, caption: string): Promise<boolean> {
    try {
      const form = new FormData();
      form.append("chat_id", this.chatId);
      form.append("caption", caption);
      form.append("photo", new Blob([image]), "captcha.png");
      const res = await fetch(`${BASE}/bot${this.botToken}/sendPhoto`, {
        method: "POST",
        body: form,
      });
      if (!res.ok) console.error(`Telegram sendPhoto failed: ${res.status} ${await res.text()}`);
      return res.ok;
    } catch (err) {
      console.error(`Telegram sendPhoto error: ${err}`);
      return false;
    }
  }

  // Long-polls getUpdates until a message from this chat arrives or timeout.
  async awaitReply(timeoutMs: number): Promise<string | null> {
    const deadline = Date.now() + timeoutMs;
    let offset = 0;
    // Skip backlog: take the current max update_id as the starting offset.
    try {
      const seed = await (await fetch(`${BASE}/bot${this.botToken}/getUpdates`)).json();
      const seen = seed?.result ?? [];
      if (seen.length) offset = seen[seen.length - 1].update_id + 1;
    } catch {}
    while (Date.now() < deadline) {
      try {
        const res = await fetch(
          `${BASE}/bot${this.botToken}/getUpdates?timeout=20&offset=${offset}`,
        );
        const updates = await res.json();
        const text = extractReplyText(updates, this.chatId);
        if (text) return text;
        const results = updates?.result ?? [];
        if (results.length) offset = results[results.length - 1].update_id + 1;
      } catch (err) {
        console.error(`Telegram awaitReply error: ${err}`);
      }
    }
    return null;
  }
```

- [ ] **Step 4: Run test to verify it passes**

Run: `npx tsx --test src/notify/telegram.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add src/notify/telegram.ts src/notify/telegram.test.ts
git commit -m "feat: Telegram sendPhoto + awaitReply for captcha manual-assist"
```

---

## Task 7: Harvest module

**Files:**
- Create: `src/cache/harvest.ts`
- Test: `src/cache/harvest.test.ts`

The harvest orchestration is network-bound; the unit test covers the pure `extractCaptchaImageUrl` helper. The rest is integration-tested manually in Task 10.

- [ ] **Step 1: Write the failing test**

Create `src/cache/harvest.test.ts`:

```typescript
import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { extractCaptchaImageUrl } from "./harvest.js";

describe("extractCaptchaImageUrl", () => {
  it("extracts the captcha_setup image path", () => {
    const html = '<img style="width:100%" src="https://reboks.nus.edu.sg/nus_public_web/public/index.php/facilities/captcha_setup?t=0.123+456" alt="CAPTCHA security code" />';
    assert.equal(
      extractCaptchaImageUrl(html),
      "https://reboks.nus.edu.sg/nus_public_web/public/index.php/facilities/captcha_setup?t=0.123+456",
    );
  });
  it("returns null when no captcha image present", () => {
    assert.equal(extractCaptchaImageUrl("<div>no captcha</div>"), null);
  });
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `npx tsx --test src/cache/harvest.test.ts`
Expected: FAIL — module does not exist.

- [ ] **Step 3: Implement the harvest module**

Create `src/cache/harvest.ts`:

```typescript
import { writeFileSync } from "node:fs";
import type { ReboksClient } from "../api/client.js";
import type { Booking, Settings } from "../config/schema.js";
import { resolveFilters } from "../api/filters.js";
import {
  buildSearchUrl,
  parseSearchResults,
  isCaptchaPage,
  extractHourRows,
  formatDate,
} from "../api/booking.js";
import { calcTargetDate } from "../scheduler/timer.js";
import type { Telegram } from "../notify/telegram.js";
import {
  bookingKey,
  DEFAULT_CACHE_PATH,
  type BookingCache,
  type CachedBooking,
} from "./schema.js";

const CAPTCHA_RETRIES = 4;

export function extractCaptchaImageUrl(html: string): string | null {
  const m = html.match(/src="([^"]*captcha_setup[^"]*)"/);
  return m ? m[1] : null;
}

// Searches one date; if a captcha page is returned, solves it via Telegram and
// resubmits with captcha_response. Returns the final results HTML.
async function searchWithCaptcha(
  client: ReboksClient,
  searchPath: string,
  tg: Telegram | null,
  log: (m: string) => void,
): Promise<string> {
  let html = await client.getHtml(searchPath);
  for (let attempt = 1; attempt <= CAPTCHA_RETRIES && isCaptchaPage(html); attempt++) {
    if (!tg) throw new Error("Captcha encountered during harvest but Telegram is not configured");
    const imgUrl = extractCaptchaImageUrl(html);
    if (!imgUrl) throw new Error("Captcha page without a captcha_setup image");
    log(`Captcha encountered (attempt ${attempt}/${CAPTCHA_RETRIES}) — sending to Telegram`);
    const imgRes = await client.getFullUrl(imgUrl);
    const img = new Uint8Array(await imgRes.arrayBuffer());
    await tg.sendPhoto(img, "REBOKS captcha — reply with the code");
    const code = await tg.awaitReply(120000);
    if (!code) throw new Error("No captcha code received from Telegram within timeout");
    // Resubmit the same search with captcha_response appended.
    const sep = searchPath.includes("?") ? "&" : "?";
    html = await client.getHtml(
      `${searchPath}${sep}captcha_response=${encodeURIComponent(code)}`,
    );
  }
  if (isCaptchaPage(html)) throw new Error("Captcha still present after retries");
  return html;
}

export async function harvest(
  client: ReboksClient,
  settings: Settings,
  bookings: Booking[],
  tg: Telegram | null,
  log: (m: string) => void,
  outputPath?: string,
): Promise<BookingCache> {
  const resolved = await resolveFilters(client, settings, bookings);
  log(`Filters resolved for ${bookings.length} bookings`);

  // Harvest from the just-opened edge date (fully free → canonical row order).
  const harvestDate = calcTargetDate(settings.booking_window_days);
  const dateStr = formatDate(harvestDate);

  const cached: CachedBooking[] = [];
  for (let i = 0; i < bookings.length; i++) {
    const b = bookings[i];
    const rb = resolved.bookings[i];
    const searchPath = buildSearchUrl({
      csrf: client.csrf,
      groupOneId: resolved.groupOneId,
      groupTwoId: resolved.groupTwoId,
      activityId: rb.activityId,
      venueId: rb.venueId,
      subVenueId: rb.subVenueId,
      dateFrom: dateStr,
      dateTo: dateStr,
    });
    const html = await searchWithCaptcha(client, searchPath, tg, log);
    const { slots, params } = parseSearchResults(html);
    const hourRows = extractHourRows(slots);
    if (!params || Object.keys(hourRows).length === 0) {
      log(`  WARN: ${bookingKey(b)} produced no params/rows on ${dateStr} — skipping`);
      continue;
    }
    cached.push({
      key: bookingKey(b),
      activityId: rb.activityId,
      venueId: rb.venueId,
      subVenueId: rb.subVenueId,
      params,
      hourRows,
    });
    log(`  harvested ${bookingKey(b)} (${Object.keys(hourRows).length} hours)`);
  }

  const cache: BookingCache = {
    harvestedAt: new Date().toISOString(),
    bookings: cached,
  };
  const out = outputPath ?? DEFAULT_CACHE_PATH;
  writeFileSync(out, JSON.stringify(cache, null, 2), "utf-8");
  log(`Wrote cache (${cached.length} bookings) to ${out}`);
  return cache;
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `npx tsx --test src/cache/harvest.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add src/cache/harvest.ts src/cache/harvest.test.ts
git commit -m "feat: harvest module with Telegram captcha-solve and edge-date row capture"
```

---

## Task 8: Rewrite the fire path in `bot.ts` to use the cache + date-swapped add-to-cart

**Files:**
- Modify: `bot.ts`

Replace search-based booking with cache-based add-to-cart across the booking window. Remove the now-duplicated local `normalizeHour` (use the one exported from `booking.ts`).

- [ ] **Step 1: Update imports**

In `bot.ts`, update the `./src/api/booking.js` import to add `addToCart`, `buildResult`, and `swapParamsDate` (keep existing names, including `clearCart`, `getCart`, `checkout`, `formatDate`, `initExclusiveSession`). Add `import { loadCache, bookingKey, type CachedBooking } from "./src/cache/schema.js";` and update the timer import to include `toIsoDate, enumerateDateWindow`.

Then delete the local `function normalizeHour(...)` definition in `bot.ts` — it's unused after the rewrite (`buildResult` normalizes internally). Keep the local `formatTime` (still used by `buildReport`).

- [ ] **Step 2: Replace `searchAndBook` with a cache-based booker**

Replace the `searchAndBook` function with:

```typescript
async function bookFromCache(
  client: ReboksClient,
  cb: CachedBooking,
  hours: string[],
  isoDate: string,
): Promise<{ name: string; requested: number; addedOk: boolean; missing: string[] }> {
  const name = cb.key;
  const { result, missing } = buildResult(cb.hourRows, hours);
  if (!result) {
    return { name, requested: 0, addedOk: false, missing };
  }
  const params = swapParamsDate(cb.params, isoDate, isoDate);

  for (let attempt = 1; attempt <= MAX_RETRIES; attempt++) {
    try {
      const ok = await addToCart(client, { csrf: client.csrf, result, params });
      if (!ok && attempt < MAX_RETRIES) {
        await sleep(1000 * 2 ** (attempt - 1));
        continue;
      }
      return { name, requested: result.split("|").length, addedOk: ok, missing };
    } catch (err) {
      if (attempt < MAX_RETRIES) {
        await sleep(1000 * 2 ** (attempt - 1));
        continue;
      }
      log(`  ${name}: failed after ${MAX_RETRIES} attempts: ${err}`);
      return { name, requested: 0, addedOk: false, missing };
    }
  }
  return { name, requested: 0, addedOk: false, missing };
}
```

- [ ] **Step 3: Rewrite the pre-warm + fire sections in `runBot`**

Replace the block from `const allBookings = ...` through the end of the wave-firing loop with cache-based logic. The new pre-warm loads the cache and resolves the per-booking config (activity/venue/sub_venue + hours) by key:

```typescript
  const allBookings = config.waves.flatMap((w) => w.bookings);
  log(`Loading booking cache...`);
  const cache = loadCache();
  log(`Cache: ${cache.bookings.length} bookings, harvested ${cache.harvestedAt}`);

  // Map config bookings → cached recipes by key.
  const byKey = new Map(cache.bookings.map((c) => [c.key, c]));
  const plan = allBookings.map((b) => ({
    booking: b,
    cached: byKey.get(bookingKey(b)),
  }));
  const missingCache = plan.filter((p) => !p.cached).map((p) => bookingKey(p.booking));
  if (missingCache.length) {
    log(`WARN: ${missingCache.length} bookings missing from cache (run \`npm run harvest\`): ${missingCache.join("; ")}`);
  }

  const targetDate = calcTargetDate(config.settings.booking_window_days);
  const windowDates = enumerateDateWindow(targetDate, config.settings.booking_range_days);
  log(`Target: ${formatDate(targetDate)} | window: ${windowDates.map(toIsoDate).join(", ")}`);
  log("Pre-warm complete.");

  // --- WAIT FOR FIRE TIME ---
  let keepaliveTimer: NodeJS.Timeout | undefined;
  if (!options.now) {
    keepaliveTimer = startKeepalive(client, config.settings.keepalive_interval_seconds, log);
    const fireTime = process.env.FIRE_TIME ?? config.settings.fire_time;
    const fireAt = buildFireTimestamp(fireTime);
    await waitUntil(fireAt, log);
  }

  // --- CLEAR STALE CART ---
  const cleared = await clearCart(client);
  if (cleared > 0) log(`Cleared ${cleared} stale items from cart.`);

  // --- FIRE: add-to-cart per (booking, date), no search ---
  log("=== FIRING ===");
  if (tg) await tg.send(`🔥 <b>FIRING</b>\n📅 ${formatDate(targetDate)}\n${plan.length} bookings × ${windowDates.length} day window`);

  for (const isoDate of windowDates.map(toIsoDate)) {
    const results = await Promise.allSettled(
      plan
        .filter((p) => p.cached)
        .map((p) => bookFromCache(client, p.cached!, p.booking.hours, isoDate)),
    );
    let added = 0;
    for (const r of results) {
      if (r.status === "rejected") log(`  ERROR: ${r.reason}`);
      else {
        if (r.value.missing.length) log(`  ${r.value.name}: missing hours in cache: ${r.value.missing.join(", ")}`);
        if (r.value.addedOk && r.value.requested > 0) added++;
      }
    }
    log(`  ${isoDate}: ${added} bookings added`);
    if (options.dryRun) continue;
  }
```

Note: the `verify`-style search/`SearchParams` imports in `bot.ts` are no longer used in the fire path — leave the `search`/`SlotInfo` imports only if still referenced; otherwise remove them to keep the file clean. The DB write, checkout, and report sections below remain unchanged (they operate on `getCart`).

- [ ] **Step 4: Type-check**

Run: `npx tsc --noEmit`
Expected: no errors. (Fix any unused-import errors by removing the now-unused `search`, `SlotInfo`, `SearchParams`, `initExclusiveSession` references only if truly unused — note `initExclusiveSession` is still used in pre-warm, keep it.)

- [ ] **Step 5: Run the full test suite**

Run: `npm test`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add bot.ts
git commit -m "feat: fire path books from cache via date-swapped add-to-cart over the week window"
```

---

## Task 9: Add the `harvest` CLI command + npm script

**Files:**
- Modify: `cli.ts`
- Modify: `package.json`

- [ ] **Step 1: Add the `harvest` case to `cli.ts`**

In `cli.ts`, add an import: `import { harvest } from "./src/cache/harvest.js";` and `import { createTelegram } from "./src/notify/telegram.js";`. Add a new `case` in the `switch`:

```typescript
    case "harvest": {
      const username = process.env.NUS_USERNAME;
      const password = process.env.NUS_PASSWORD;
      if (!username || !password) {
        console.error("Set NUS_USERNAME and NUS_PASSWORD in .env");
        process.exit(1);
      }
      log("Authenticating...");
      const cookies = await authenticate(username, password);
      const client = new ReboksClient(cookies);
      await client.getHtml("/profile/supplementary");
      const config = loadConfig();
      log(`Selecting group: ${config.settings.group_sid}`);
      await client.post("/profile/supplementary", {
        csrf_test_name: client.csrf,
        sid: config.settings.group_sid,
      });
      await initExclusiveSession(client);
      const allBookings = config.waves.flatMap((w) => w.bookings);
      const tg = createTelegram();
      if (!tg) log("WARN: Telegram not configured — captcha solving will fail if prompted");
      await harvest(client, config.settings, allBookings, tg, log);
      break;
    }
```

Also add `harvest` to the usage string in the `default` case:

```
  npm run harvest                  Harvest add-to-cart recipes into booking-cache.json
```

- [ ] **Step 2: Add the npm script**

In `package.json` `scripts`, add:

```json
    "harvest": "tsx cli.ts harvest",
```

- [ ] **Step 3: Type-check**

Run: `npx tsc --noEmit`
Expected: no errors.

- [ ] **Step 4: Verify the command is wired (no network)**

Run: `npx tsx cli.ts 2>&1 | grep harvest`
Expected: the usage line mentioning `harvest` prints.

- [ ] **Step 5: Commit**

```bash
git add cli.ts package.json
git commit -m "feat: add harvest CLI command and npm script"
```

---

## Task 10: Live integration — harvest then dry-run fire

**Files:** none (manual verification)

- [ ] **Step 1: Run a live harvest**

Run: `npm run harvest`
Expected: authenticates; for each booking logs `harvested ... (N hours)`. When a captcha appears, a photo arrives in Telegram — reply with the code. Ends with `Wrote cache (N bookings) to .../booking-cache.json`.

- [ ] **Step 2: Inspect the cache**

Run: `cat src/config/booking-cache.json | head -40`
Expected: valid JSON with `harvestedAt` and per-booking `params` + `hourRows` (e.g. after-hours entries show `"21:00"` and `"22:00"` keys).

- [ ] **Step 3: Dry-run the fire path**

Run: `npm run book -- --now --dry-run`
Expected: loads the cache, logs the window dates, and per date logs `N bookings added` with no checkout. Confirm no `missing hours in cache` warnings for the after-hours bookings (`21:00`/`22:00`).

- [ ] **Step 4: Confirm the cart is clean afterward (dry-run adds real cart items)**

Note: `--dry-run` still calls add-to-cart. Run a real clear to leave the account clean:

Run: `npx tsx -e "import('dotenv/config'); import('./src/auth/saml.js').then(async ({authenticate}) => { const {ReboksClient}=await import('./src/api/client.js'); const {initExclusiveSession,clearCart,getCart}=await import('./src/api/booking.js'); const {loadConfig}=await import('./src/config/loader.js'); const c=await authenticate(process.env.NUS_USERNAME,process.env.NUS_PASSWORD); const cl=new ReboksClient(c); await cl.getHtml('/profile/supplementary'); const cfg=loadConfig(); await cl.post('/profile/supplementary',{csrf_test_name:cl.csrf,sid:cfg.settings.group_sid}); await initExclusiveSession(cl); const n=await clearCart(cl); console.log('cleared',n,'remaining',(await getCart(cl)).length); })"`
Expected: `cleared <n> remaining 0`

- [ ] **Step 5: Add `booking-cache.json` handling to git**

Decide with the user whether to commit the cache or gitignore it. Default: gitignore it (it's environment/account state, like the catalog edge dates).

Run:
```bash
echo "src/config/booking-cache.json" >> .gitignore
git add .gitignore
git commit -m "chore: gitignore booking-cache.json"
```

---

## Task 11: Final review & finish

- [ ] **Step 1: Full test suite + type-check**

Run: `npm test && npx tsc --noEmit`
Expected: all PASS, no type errors.

- [ ] **Step 2: Invoke the finishing-a-development-branch skill**

Use `superpowers:finishing-a-development-branch` to decide merge/PR/cleanup with the user.

---

## Notes for the implementer

- **Why no search at fire time:** the search endpoint is captcha-gated; add-to-cart is not. The cache provides the `params` template and hour→row mapping that search would otherwise yield.
- **Row indices are availability-relative.** The harvest deliberately uses the just-opened edge date (`calcTargetDate(booking_window_days)`) because it's fully free, giving the canonical row order that will also apply to future fresh target dates. Firing all of a booking's hours in one add-to-cart call keeps them consistent against one snapshot.
- **CSRF regenerates per POST.** Any new multi-POST loop must refresh `client.csrf` (via a GET) between POSTs, as `clearCart` now does.
