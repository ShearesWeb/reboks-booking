# REBOKS Booking Bot Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build an automated bot that books NUS sports venues via REBOKS at exactly 9 AM when the booking window opens, using wave-based priority execution.

**Architecture:** Hybrid approach — Playwright handles SAML/ADFS authentication, raw HTTP `fetch` handles all booking operations for minimal latency. Two-phase execution: pre-warm (auth, resolve IDs, search) then fire (blast add-to-cart + checkout at 9 AM). Wave-based: wave 1 fires all bookings in parallel, then wave 2, etc.

**Tech Stack:** TypeScript, Node.js, Playwright, Zod, js-yaml, tsx

**Spec:** `docs/superpowers/specs/2026-05-24-reboks-bot-design.md`

---

## File Map

| File | Responsibility |
|------|---------------|
| `src/config/schema.ts` | Zod schemas for bookings.yaml validation, exported types |
| `src/config/loader.ts` | Read YAML, validate, return typed config |
| `src/api/client.ts` | HTTP client: cookie injection, CSRF extraction, base URL |
| `src/auth/saml.ts` | Playwright SAML/ADFS flow → return cookies |
| `src/api/filters.ts` | Cascading filter name→ID resolution |
| `src/api/booking.ts` | Search, add-to-cart, checkout operations |
| `src/scheduler/timer.ts` | Precision timer, keepalive, target date calculation |
| `src/sync/catalog.ts` | Fetch full filter tree → write docs/catalog.md |
| `src/bot.ts` | Orchestrator: pre-warm → wait → fire → report |
| `src/cli.ts` | CLI entry point with subcommands |
| `config/bookings.yaml` | User's booking declarations |
| `.env.example` | Credential template |
| `tsconfig.json` | TypeScript config |
| `package.json` | Scripts and dependencies |
| `.gitignore` | Ignore .env, node_modules, etc. |

---

### Task 1: Project scaffolding

**Files:**
- Modify: `package.json`
- Create: `tsconfig.json`
- Create: `.env.example`
- Create: `.gitignore`
- Create: `config/bookings.yaml`

- [ ] **Step 1: Install dependencies**

```bash
npm install zod js-yaml dotenv
npm install -D typescript @types/node @types/js-yaml tsx
```

- [ ] **Step 2: Update package.json**

Replace the contents of `package.json` with:

```json
{
  "name": "reboks-booking",
  "version": "1.0.0",
  "description": "Automated REBOKS venue booking bot",
  "type": "module",
  "scripts": {
    "book": "tsx src/cli.ts book",
    "sync": "tsx src/cli.ts sync",
    "verify": "tsx src/cli.ts verify",
    "test": "tsx --test src/**/*.test.ts"
  },
  "dependencies": {
    "dotenv": "^16.5.0",
    "js-yaml": "^4.1.0",
    "playwright": "^1.60.0",
    "zod": "^3.25.0"
  },
  "devDependencies": {
    "@types/js-yaml": "^4.0.9",
    "@types/node": "^22.0.0",
    "tsx": "^4.19.0",
    "typescript": "^5.8.0"
  }
}
```

- [ ] **Step 3: Create tsconfig.json**

```json
{
  "compilerOptions": {
    "target": "ES2022",
    "module": "ES2022",
    "moduleResolution": "bundler",
    "strict": true,
    "esModuleInterop": true,
    "skipLibCheck": true,
    "outDir": "dist",
    "rootDir": "src",
    "resolveJsonModule": true,
    "declaration": true,
    "sourceMap": true
  },
  "include": ["src"],
  "exclude": ["node_modules", "dist"]
}
```

- [ ] **Step 4: Create .env.example**

```
NUS_USERNAME=your_nusnet_id@u.nus.edu
NUS_PASSWORD=your_password
```

- [ ] **Step 5: Create .gitignore**

```
node_modules/
dist/
.env
session-actions.log
session-har.har
.playwright-cli/
```

- [ ] **Step 6: Create config/bookings.yaml with example config**

```yaml
settings:
  booking_window_days: 62
  fire_time: "09:00:00"
  pre_warm_minutes: 5
  keepalive_interval_seconds: 30
  group_sid: "5456-104358"
  group_one: "NUS Halls & Residential Colleges"
  group_two: "Other Sports Activity"

waves:
  - name: "Wave 1 - Primary"
    bookings:
      - activity: "Swimming (Halls/RCs)"
        venue: "Kent Ridge - Indoor Olympic-size Swimming Pool"
        sub_venue: "Swimming Lane 5"
        hours: ["7:00", "8:00", "9:00", "10:00"]
        remark: "training"

  - name: "Wave 2 - Fallback"
    bookings:
      - activity: "Swimming (Halls/RCs)"
        venue: "Kent Ridge - Indoor Olympic-size Swimming Pool"
        sub_venue: "Swimming Lane 4"
        hours: ["7:00", "8:00", "9:00"]
        remark: "training"
```

- [ ] **Step 7: Create src directory structure**

```bash
mkdir -p src/auth src/api src/config src/sync src/scheduler
```

- [ ] **Step 8: Run npm install to regenerate lock file**

```bash
npm install
```

- [ ] **Step 9: Verify TypeScript works**

Create a temporary `src/index.ts`:
```typescript
console.log("reboks-booking ready");
```

Run: `npx tsx src/index.ts`
Expected: prints "reboks-booking ready"

Delete `src/index.ts` after verifying.

- [ ] **Step 10: Commit**

```bash
git init
git add package.json tsconfig.json .env.example .gitignore config/bookings.yaml package-lock.json
git commit -m "chore: scaffold project with TypeScript, Playwright, Zod"
```

---

### Task 2: Config schema and loader

**Files:**
- Create: `src/config/schema.ts`
- Create: `src/config/loader.ts`
- Create: `src/config/schema.test.ts`

- [ ] **Step 1: Write tests for config schema validation**

Create `src/config/schema.test.ts`:

```typescript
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
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `npx tsx --test src/config/schema.test.ts`
Expected: FAIL — cannot find module `./schema.js`

- [ ] **Step 3: Implement config schema**

Create `src/config/schema.ts`:

```typescript
import { z } from "zod";

const BookingSchema = z.object({
  activity: z.string().min(1),
  venue: z.string().min(1),
  sub_venue: z.string().min(1),
  hours: z.array(z.string().regex(/^\d{1,2}:\d{2}$/)).min(1),
  remark: z.string().min(1),
});

const WaveSchema = z.object({
  name: z.string().min(1),
  bookings: z.array(BookingSchema).min(1),
});

const SettingsSchema = z.object({
  booking_window_days: z.number().int().positive(),
  fire_time: z.string().regex(/^\d{2}:\d{2}:\d{2}$/),
  pre_warm_minutes: z.number().int().positive(),
  keepalive_interval_seconds: z.number().int().positive(),
  group_sid: z.string().min(1),
  group_one: z.string().min(1),
  group_two: z.string().min(1),
});

export const ConfigSchema = z.object({
  settings: SettingsSchema,
  waves: z.array(WaveSchema).min(1),
});

export type Config = z.infer<typeof ConfigSchema>;
export type Settings = z.infer<typeof SettingsSchema>;
export type Wave = z.infer<typeof WaveSchema>;
export type Booking = z.infer<typeof BookingSchema>;
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `npx tsx --test src/config/schema.test.ts`
Expected: 3 tests pass

- [ ] **Step 5: Implement config loader**

Create `src/config/loader.ts`:

```typescript
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import yaml from "js-yaml";
import { ConfigSchema, type Config } from "./schema.js";

export function loadConfig(path?: string): Config {
  const configPath = path ?? resolve(process.cwd(), "config/bookings.yaml");
  const raw = readFileSync(configPath, "utf-8");
  const parsed = yaml.load(raw);
  const result = ConfigSchema.safeParse(parsed);
  if (!result.success) {
    const errors = result.error.issues
      .map((i) => `  ${i.path.join(".")}: ${i.message}`)
      .join("\n");
    throw new Error(`Invalid config:\n${errors}`);
  }
  return result.data;
}
```

- [ ] **Step 6: Verify loader works with the example config**

Run: `npx tsx -e "import { loadConfig } from './src/config/loader.js'; console.log(JSON.stringify(loadConfig(), null, 2));"`
Expected: prints the parsed config as JSON

- [ ] **Step 7: Commit**

```bash
git add src/config/
git commit -m "feat: add config schema and YAML loader with Zod validation"
```

---

### Task 3: HTTP client

**Files:**
- Create: `src/api/client.ts`
- Create: `src/api/client.test.ts`

- [ ] **Step 1: Write tests for ReboksClient**

Create `src/api/client.test.ts`:

```typescript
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
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `npx tsx --test src/api/client.test.ts`
Expected: FAIL — cannot find module

- [ ] **Step 3: Implement ReboksClient**

Create `src/api/client.ts`:

```typescript
const BASE_URL =
  "https://reboks.nus.edu.sg/nus_public_web/public/index.php";

export type Cookies = Record<string, string>;

export class ReboksClient {
  private cookies: Cookies;
  csrf = "";

  constructor(cookies: Cookies) {
    this.cookies = { ...cookies };
  }

  cookieHeader(): string {
    return Object.entries(this.cookies)
      .map(([k, v]) => `${k}=${v}`)
      .join("; ");
  }

  url(path: string): string {
    return `${BASE_URL}${path}`;
  }

  setCsrf(token: string): void {
    this.csrf = token;
  }

  extractCsrfFromHtml(html: string): void {
    const match = html.match(
      /name="csrf_test_name"\s+value="([^"]+)"/
    );
    if (match) {
      this.csrf = match[1];
    }
  }

  async get(path: string): Promise<Response> {
    return fetch(this.url(path), {
      headers: { Cookie: this.cookieHeader() },
      redirect: "follow",
    });
  }

  async getHtml(path: string): Promise<string> {
    const res = await this.get(path);
    const html = await res.text();
    this.extractCsrfFromHtml(html);
    return html;
  }

  async getJson<T>(path: string): Promise<T> {
    const res = await this.get(path);
    return res.json() as Promise<T>;
  }

  async post(
    path: string,
    body: Record<string, string>
  ): Promise<Response> {
    return fetch(this.url(path), {
      method: "POST",
      headers: {
        Cookie: this.cookieHeader(),
        "Content-Type": "application/x-www-form-urlencoded",
      },
      body: new URLSearchParams(body).toString(),
      redirect: "follow",
    });
  }

  async getFullUrl(fullUrl: string): Promise<Response> {
    return fetch(fullUrl, {
      headers: { Cookie: this.cookieHeader() },
      redirect: "follow",
    });
  }
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `npx tsx --test src/api/client.test.ts`
Expected: 4 tests pass

- [ ] **Step 5: Commit**

```bash
git add src/api/client.ts src/api/client.test.ts
git commit -m "feat: add HTTP client with cookie injection and CSRF extraction"
```

---

### Task 4: SAML authentication

**Files:**
- Create: `src/auth/saml.ts`

- [ ] **Step 1: Implement SAML auth**

Create `src/auth/saml.ts`:

```typescript
import { chromium, type Cookie } from "playwright";
import type { Cookies } from "../api/client.js";

export async function authenticate(
  username: string,
  password: string
): Promise<Cookies> {
  const browser = await chromium.launch({ headless: true });
  const context = await browser.newContext();
  const page = await context.newPage();

  try {
    await page.goto(
      "https://reboks.nus.edu.sg/nus_public_web/public/index.php",
      { waitUntil: "domcontentloaded" }
    );

    await page.click('a:has-text("Sign in as NUS Student/ Alumni")');

    await page.waitForURL("**/vafs.u.nus.edu/**", { timeout: 15000 });
    await page.fill('input[name="UserName"]', username);
    await page.fill('input[name="Password"]', password);
    await page.click('button:has-text("Sign in")');

    await page.waitForURL("**/reboks.nus.edu.sg/**/home**", {
      timeout: 30000,
    });

    const browserCookies = await context.cookies(
      "https://reboks.nus.edu.sg"
    );
    return cookiesToRecord(browserCookies);
  } finally {
    await browser.close();
  }
}

function cookiesToRecord(cookies: Cookie[]): Cookies {
  const record: Cookies = {};
  for (const c of cookies) {
    record[c.name] = c.value;
  }
  return record;
}
```

- [ ] **Step 2: Manual integration test**

This cannot be unit-tested without real credentials. Create a quick manual test script:

Create `src/auth/test-auth.ts`:

```typescript
import "dotenv/config";
import { authenticate } from "./saml.js";

const username = process.env.NUS_USERNAME;
const password = process.env.NUS_PASSWORD;

if (!username || !password) {
  console.error("Set NUS_USERNAME and NUS_PASSWORD in .env");
  process.exit(1);
}

console.log("Authenticating...");
const cookies = await authenticate(username, password);
console.log("Got cookies:", Object.keys(cookies));
console.log(
  "Session cookie present:",
  "ci_session" in cookies || Object.keys(cookies).length > 0
);
```

Run: `npx tsx src/auth/test-auth.ts`
Expected: prints cookie names including session cookies. Requires `.env` to exist with real credentials.

- [ ] **Step 3: Commit**

```bash
git add src/auth/
git commit -m "feat: add Playwright SAML/ADFS authentication"
```

---

### Task 5: Cascading filter resolution

**Files:**
- Create: `src/api/filters.ts`
- Create: `src/api/filters.test.ts`

- [ ] **Step 1: Write tests for filter resolution**

Create `src/api/filters.test.ts`:

```typescript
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
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `npx tsx --test src/api/filters.test.ts`
Expected: FAIL

- [ ] **Step 3: Implement filter resolution**

Create `src/api/filters.ts`:

```typescript
import type { ReboksClient } from "./client.js";
import type { Booking, Settings } from "../config/schema.js";

interface FilterItem {
  id: string;
  name: string;
}

interface CategoryItem {
  category_id: string;
  category_name: string;
}

interface ActivityItem {
  activity_id: string;
  name: string;
}

interface VenueItem {
  venue_id: string;
  name: string;
}

interface VenuesResponse {
  venues: VenueItem[];
  max_date?: string;
}

interface CategoriesResponse {
  categories: CategoryItem[];
}

interface ActivitiesResponse {
  activities: ActivityItem[];
}

export interface ResolvedBooking {
  activityId: string;
  venueId: string;
  subVenueId: string;
  hours: string[];
  remark: string;
  originalName: string;
}

export interface ResolvedFilters {
  groupOneId: string;
  groupTwoId: string;
  bookings: ResolvedBooking[];
  maxDate: string;
}

export function findByName(
  items: FilterItem[],
  name: string
): FilterItem {
  const found = items.find(
    (i) => i.name.trim() === name.trim()
  );
  if (!found) {
    const available = items.map((i) => `"${i.name.trim()}"`).join(", ");
    throw new Error(
      `Filter not found: "${name}". Available: ${available}`
    );
  }
  return found;
}

export async function resolveGroupOneId(
  _client: ReboksClient,
  _name: string
): Promise<string> {
  // group_one ID is hardcoded from the URL pattern observed:
  // The group_booking page uses group_filter_one=94 for "NUS Halls & Residential Colleges"
  // This ID isn't fetched from an API — it's embedded in the page.
  // For now, we maintain a known mapping. The sync command can update this.
  const knownGroups: Record<string, string> = {
    "NUS Halls & Residential Colleges": "94",
  };
  const id = knownGroups[_name.trim()];
  if (!id) {
    throw new Error(
      `Unknown group_one: "${_name}". Known: ${Object.keys(knownGroups).join(", ")}`
    );
  }
  return id;
}

export async function resolveFilters(
  client: ReboksClient,
  settings: Settings,
  bookings: Booking[]
): Promise<ResolvedFilters> {
  const groupOneId = await resolveGroupOneId(client, settings.group_one);

  const categoriesRes =
    await client.getJson<CategoriesResponse>(
      `/facilities/ajax/getGroupFilterLevelTwoByFilterOne/${groupOneId}`
    );
  const categoryItems: FilterItem[] = categoriesRes.categories.map(
    (c) => ({ id: c.category_id, name: c.category_name })
  );
  const groupTwo = findByName(categoryItems, settings.group_two);

  const activitiesRes =
    await client.getJson<ActivitiesResponse>(
      `/facilities/ajax/getGroupActivityByFilterTwo/${groupTwo.id}`
    );
  const activityItems: FilterItem[] = activitiesRes.activities.map(
    (a) => ({ id: a.activity_id, name: a.name })
  );

  let maxDate = "";
  const resolved: ResolvedBooking[] = [];

  for (const booking of bookings) {
    const activity = findByName(activityItems, booking.activity);

    const venuesRes = await client.getJson<VenuesResponse>(
      `/ajax/getVenues/${activity.id}`
    );
    if (venuesRes.max_date && !maxDate) {
      maxDate = venuesRes.max_date;
    }
    const venueItems: FilterItem[] = venuesRes.venues.map((v) => ({
      id: v.venue_id,
      name: v.name,
    }));
    const venue = findByName(venueItems, booking.venue);

    const subVenuesRes = await client.getJson<VenuesResponse>(
      `/facilities/ajax/getSubvenueVenue/${venue.id}/${activity.id}`
    );
    const subVenueItems: FilterItem[] = subVenuesRes.venues.map(
      (v) => ({ id: v.venue_id, name: v.name })
    );
    const subVenue = findByName(subVenueItems, booking.sub_venue);

    resolved.push({
      activityId: activity.id,
      venueId: venue.id,
      subVenueId: subVenue.id,
      hours: booking.hours,
      remark: booking.remark,
      originalName: `${booking.activity} @ ${booking.venue} / ${booking.sub_venue}`,
    });
  }

  return {
    groupOneId,
    groupTwoId: groupTwo.id,
    bookings: resolved,
    maxDate,
  };
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `npx tsx --test src/api/filters.test.ts`
Expected: 3 tests pass

- [ ] **Step 5: Commit**

```bash
git add src/api/filters.ts src/api/filters.test.ts
git commit -m "feat: add cascading filter resolution (name to ID)"
```

---

### Task 6: Booking operations (search, add-to-cart, checkout)

**Files:**
- Create: `src/api/booking.ts`
- Create: `src/api/booking.test.ts`

- [ ] **Step 1: Write tests for URL building and result parsing**

Create `src/api/booking.test.ts`:

```typescript
import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildSearchUrl,
  buildAddToCartUrl,
  formatDate,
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
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `npx tsx --test src/api/booking.test.ts`
Expected: FAIL

- [ ] **Step 3: Implement booking operations**

Create `src/api/booking.ts`:

```typescript
import type { ReboksClient } from "./client.js";

const GROUP_BOOKING_PATH = "/facilities/group_booking";

export interface SearchParams {
  csrf: string;
  groupOneId: string;
  groupTwoId: string;
  activityId: string;
  venueId: string;
  subVenueId: string;
  dateFrom: string;
  dateTo: string;
}

export interface AddToCartParams {
  csrf: string;
  result: string;
  params: string;
}

export interface SlotInfo {
  result: string;
  params: string;
  hour: string;
}

export function formatDate(date: Date): string {
  const days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
  const months = [
    "Jan", "Feb", "Mar", "Apr", "May", "Jun",
    "Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
  ];
  const day = days[date.getDay()];
  const dd = String(date.getDate()).padStart(2, "0");
  const mon = months[date.getMonth()];
  const yyyy = date.getFullYear();
  return `${day}, ${dd} ${mon} ${yyyy}`;
}

export function buildSearchUrl(p: SearchParams): string {
  const params = new URLSearchParams({
    csrf_test_name: p.csrf,
    group_filter_one: p.groupOneId,
    group_filter_two: p.groupTwoId,
    group_activity_filter: p.activityId,
    group_venue_filter: p.venueId,
    group_subvenue_filter: p.subVenueId,
    day_filter: "",
    date_filter_from: p.dateFrom,
    date_filter_to: p.dateTo,
    time_filter_from: "",
    time_filter_to: "",
    search: "Search",
  });
  return `${GROUP_BOOKING_PATH}?${params.toString()}`;
}

export function buildAddToCartUrl(p: AddToCartParams): string {
  const params = new URLSearchParams({
    csrf_test_name: p.csrf,
    table_exclusive_length: "10",
    add_cart: "Add to shopping cart",
    result: p.result,
    params: p.params,
  });
  return `${GROUP_BOOKING_PATH}?${params.toString()}`;
}

export function parseSearchResults(html: string): SlotInfo[] {
  // The search results page contains a table with checkboxes for each available slot.
  // Each checkbox has a value encoding the slot info.
  // Pattern from captured session: result=1|2 and params=732|284|9|2026-07-25|2026-07-25||5|73||
  //
  // The HTML contains <input type="checkbox"> elements with name="result" and value attributes,
  // plus hidden inputs or data attributes with the params.
  //
  // Since we couldn't capture the full HTML during the recording session (it was truncated),
  // this parser uses a best-effort regex approach. It will be refined after examining
  // a real search response during the verify command.
  //
  // Expected HTML patterns to look for:
  // - Checkbox inputs with slot data
  // - Table rows with time/hour info
  // - Hidden form fields with params

  const slots: SlotInfo[] = [];

  // Look for table rows with booking data
  // Common pattern: each row has a checkbox with value and associated time
  const rowPattern =
    /<tr[^>]*>[\s\S]*?<input[^>]*name="result"[^>]*value="([^"]*)"[^>]*>[\s\S]*?<input[^>]*name="params"[^>]*value="([^"]*)"[^>]*>[\s\S]*?(\d{1,2}:\d{2}\s*(?:AM|PM|am|pm)?)/g;

  let match;
  while ((match = rowPattern.exec(html)) !== null) {
    slots.push({
      result: match[1],
      params: match[2],
      hour: match[3].trim(),
    });
  }

  // Fallback: look for any checkbox-like patterns with pipe-delimited values
  if (slots.length === 0) {
    const checkboxPattern =
      /value="(\d+(?:\|\d+)*)"[^>]*data-params="([^"]*)"[^>]*data-time="([^"]*)"/g;
    while ((match = checkboxPattern.exec(html)) !== null) {
      slots.push({
        result: match[1],
        params: match[2],
        hour: match[3].trim(),
      });
    }
  }

  return slots;
}

export async function search(
  client: ReboksClient,
  params: SearchParams
): Promise<{ html: string; slots: SlotInfo[] }> {
  const searchPath = buildSearchUrl(params);
  const html = await client.getHtml(searchPath);
  const slots = parseSearchResults(html);
  return { html, slots };
}

export async function addToCart(
  client: ReboksClient,
  params: AddToCartParams
): Promise<boolean> {
  const cartPath = buildAddToCartUrl(params);
  const res = await client.get(cartPath);
  return res.ok;
}

export async function checkout(
  client: ReboksClient,
  remark: string
): Promise<{ success: boolean; url: string }> {
  const res = await client.post("/cart", {
    csrf_test_name: client.csrf,
    remark,
    pay: "SUBMIT NOW",
  });
  const finalUrl = res.url;
  const success = finalUrl.includes("/cart/success");
  return { success, url: finalUrl };
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `npx tsx --test src/api/booking.test.ts`
Expected: 3 tests pass

- [ ] **Step 5: Commit**

```bash
git add src/api/booking.ts src/api/booking.test.ts
git commit -m "feat: add booking operations (search, add-to-cart, checkout)"
```

---

### Task 7: Precision timer and keepalive

**Files:**
- Create: `src/scheduler/timer.ts`
- Create: `src/scheduler/timer.test.ts`

- [ ] **Step 1: Write tests for target date calculation and time parsing**

Create `src/scheduler/timer.test.ts`:

```typescript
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
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `npx tsx --test src/scheduler/timer.test.ts`
Expected: FAIL

- [ ] **Step 3: Implement timer**

Create `src/scheduler/timer.ts`:

```typescript
import type { ReboksClient } from "../api/client.js";

export function calcTargetDate(
  windowDays: number,
  base?: Date
): Date {
  const d = base ? new Date(base) : new Date();
  d.setDate(d.getDate() + windowDays);
  d.setHours(0, 0, 0, 0);
  return d;
}

export function parseFireTime(time: string): {
  hours: number;
  minutes: number;
  seconds: number;
} {
  const [h, m, s] = time.split(":").map(Number);
  return { hours: h, minutes: m, seconds: s };
}

export function msUntil(target: Date, now?: Date): number {
  const diff = target.getTime() - (now ?? new Date()).getTime();
  return Math.max(0, diff);
}

export function buildFireTimestamp(fireTime: string): Date {
  const { hours, minutes, seconds } = parseFireTime(fireTime);
  const target = new Date();
  target.setHours(hours, minutes, seconds, 0);
  return target;
}

export async function waitUntil(
  target: Date,
  log: (msg: string) => void
): Promise<void> {
  const remaining = msUntil(target);
  if (remaining <= 0) {
    log("Fire time already passed — executing immediately");
    return;
  }

  log(
    `Waiting ${Math.round(remaining / 1000)}s until ${target.toLocaleTimeString()}`
  );

  // Sleep with setTimeout until 200ms before target
  if (remaining > 200) {
    await new Promise<void>((resolve) =>
      setTimeout(resolve, remaining - 200)
    );
  }

  // Busy-wait the final 200ms for precision
  while (Date.now() < target.getTime()) {
    // spin
  }
}

export function startKeepalive(
  client: ReboksClient,
  intervalSeconds: number,
  log: (msg: string) => void
): NodeJS.Timeout {
  return setInterval(async () => {
    try {
      await client.get("/home");
      log("Keepalive ping OK");
    } catch (e) {
      log(`Keepalive failed: ${e}`);
    }
  }, intervalSeconds * 1000);
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `npx tsx --test src/scheduler/timer.test.ts`
Expected: 4 tests pass

- [ ] **Step 5: Commit**

```bash
git add src/scheduler/
git commit -m "feat: add precision timer with keepalive and target date calculation"
```

---

### Task 8: Catalog sync

**Files:**
- Create: `src/sync/catalog.ts`

- [ ] **Step 1: Implement catalog sync**

Create `src/sync/catalog.ts`:

```typescript
import { writeFileSync } from "node:fs";
import { resolve } from "node:path";
import type { ReboksClient } from "../api/client.js";

interface CategoryItem {
  category_id: string;
  category_name: string;
}

interface ActivityItem {
  activity_id: string;
  name: string;
}

interface VenueItem {
  venue_id: string;
  name: string;
  short_name?: string;
}

interface CategoriesResponse {
  categories: CategoryItem[];
}

interface ActivitiesResponse {
  activities: ActivityItem[];
}

interface VenuesResponse {
  venues: VenueItem[];
  max_date?: string;
}

const KNOWN_GROUP_ONES: Record<string, string> = {
  "94": "NUS Halls & Residential Colleges",
};

export async function syncCatalog(
  client: ReboksClient,
  outputPath?: string
): Promise<string> {
  const lines: string[] = [
    "# REBOKS Venue Catalog",
    `_Auto-generated on ${new Date().toISOString().split("T")[0]}_`,
    "",
    "> Use these exact names in your `config/bookings.yaml`.",
    "",
  ];

  for (const [groupOneId, groupOneName] of Object.entries(KNOWN_GROUP_ONES)) {
    lines.push(`## ${groupOneName} (ID: ${groupOneId})`);
    lines.push("");

    const catRes = await client.getJson<CategoriesResponse>(
      `/facilities/ajax/getGroupFilterLevelTwoByFilterOne/${groupOneId}`
    );

    for (const cat of catRes.categories) {
      lines.push(`### ${cat.category_name} (ID: ${cat.category_id})`);
      lines.push("");

      const actRes = await client.getJson<ActivitiesResponse>(
        `/facilities/ajax/getGroupActivityByFilterTwo/${cat.category_id}`
      );

      for (const act of actRes.activities) {
        lines.push(
          `#### ${act.name.trim()} (ID: ${act.activity_id})`
        );

        const venRes = await client.getJson<VenuesResponse>(
          `/ajax/getVenues/${act.activity_id}`
        );

        if (venRes.max_date) {
          lines.push(
            `- _Max booking date: ${venRes.max_date}_`
          );
        }

        for (const ven of venRes.venues) {
          lines.push(`- **${ven.name}** (ID: ${ven.venue_id})`);

          const subRes = await client.getJson<VenuesResponse>(
            `/facilities/ajax/getSubvenueVenue/${ven.venue_id}/${act.activity_id}`
          );

          for (const sub of subRes.venues) {
            lines.push(`  - ${sub.name} (ID: ${sub.venue_id})`);
          }
        }
        lines.push("");
      }
    }
  }

  const content = lines.join("\n");
  const outPath = outputPath ?? resolve(process.cwd(), "docs/catalog.md");
  writeFileSync(outPath, content, "utf-8");
  return outPath;
}
```

- [ ] **Step 2: Commit**

```bash
git add src/sync/
git commit -m "feat: add catalog sync to generate venue reference docs"
```

---

### Task 9: Bot orchestrator

**Files:**
- Create: `src/bot.ts`

- [ ] **Step 1: Implement the bot orchestrator**

Create `src/bot.ts`:

```typescript
import "dotenv/config";
import { loadConfig } from "./config/loader.js";
import { authenticate } from "./auth/saml.js";
import { ReboksClient } from "./api/client.js";
import { resolveFilters, type ResolvedBooking } from "./api/filters.js";
import {
  search,
  addToCart,
  checkout,
  formatDate,
  type SearchParams,
  type SlotInfo,
} from "./api/booking.js";
import {
  calcTargetDate,
  buildFireTimestamp,
  waitUntil,
  startKeepalive,
} from "./scheduler/timer.js";
import type { Config, Wave } from "./config/schema.js";

interface PreparedSlot {
  booking: ResolvedBooking;
  slot: SlotInfo;
  waveName: string;
}

interface BookingResult {
  waveName: string;
  booking: string;
  hour: string;
  success: boolean;
  error?: string;
}

function log(msg: string): void {
  const ts = new Date().toISOString();
  console.log(`[${ts}] ${msg}`);
}

export async function runBot(options: {
  now?: boolean;
  dryRun?: boolean;
  configPath?: string;
}): Promise<BookingResult[]> {
  const config = loadConfig(options.configPath);
  log("Config loaded");

  // Step 1: Authenticate
  const username = process.env.NUS_USERNAME;
  const password = process.env.NUS_PASSWORD;
  if (!username || !password) {
    throw new Error("Set NUS_USERNAME and NUS_PASSWORD in .env");
  }

  log("Authenticating via SAML...");
  const cookies = await authenticate(username, password);
  log(`Authenticated — got ${Object.keys(cookies).length} cookies`);

  const client = new ReboksClient(cookies);

  // Step 2: Fetch CSRF + select group
  log("Fetching CSRF token...");
  await client.getHtml("/home");
  log(`CSRF: ${client.csrf.substring(0, 8)}...`);

  log(`Selecting group: ${config.settings.group_sid}`);
  await client.post("/profile/supplementary", {
    sid: config.settings.group_sid,
  });

  // Step 3: Resolve all filters across all waves
  const allBookings = config.waves.flatMap((w) => w.bookings);
  log(`Resolving filters for ${allBookings.length} bookings...`);
  const resolved = await resolveFilters(
    client,
    config.settings,
    allBookings
  );
  log(
    `Filters resolved. Max date: ${resolved.maxDate}`
  );

  // Step 4: Calculate target date
  const targetDate = calcTargetDate(config.settings.booking_window_days);
  const dateStr = formatDate(targetDate);
  log(`Target date: ${dateStr}`);

  // Step 5: Search all bookings and extract slots
  log("Searching for available slots...");
  const waveSlots = new Map<string, PreparedSlot[]>();

  let bookingIdx = 0;
  for (const wave of config.waves) {
    const prepared: PreparedSlot[] = [];

    for (const _booking of wave.bookings) {
      const rb = resolved.bookings[bookingIdx++];

      const searchParams: SearchParams = {
        csrf: client.csrf,
        groupOneId: resolved.groupOneId,
        groupTwoId: resolved.groupTwoId,
        activityId: rb.activityId,
        venueId: rb.venueId,
        subVenueId: rb.subVenueId,
        dateFrom: dateStr,
        dateTo: dateStr,
      };

      const { slots } = await search(client, searchParams);
      log(
        `  ${rb.originalName}: found ${slots.length} slots`
      );

      for (const slot of slots) {
        prepared.push({
          booking: rb,
          slot,
          waveName: wave.name,
        });
      }
    }

    waveSlots.set(wave.name, prepared);
  }

  if (options.dryRun) {
    log("DRY RUN — skipping fire phase");
    for (const [name, slots] of waveSlots) {
      log(`  ${name}: ${slots.length} prepared slots`);
    }
    return [];
  }

  // Step 6: Wait for fire time (or skip if --now)
  let keepaliveTimer: NodeJS.Timeout | undefined;
  if (!options.now) {
    keepaliveTimer = startKeepalive(
      client,
      config.settings.keepalive_interval_seconds,
      log
    );
    const fireAt = buildFireTimestamp(config.settings.fire_time);
    await waitUntil(fireAt, log);
  }

  // Step 7: FIRE — execute waves
  log("=== FIRING ===");
  const results: BookingResult[] = [];

  for (const wave of config.waves) {
    const prepared = waveSlots.get(wave.name) ?? [];
    log(`--- ${wave.name}: ${prepared.length} slots ---`);

    const waveResults = await Promise.allSettled(
      prepared.map(async (p) => {
        const ok = await addToCart(client, {
          csrf: client.csrf,
          result: p.slot.result,
          params: p.slot.params,
        });
        return { prepared: p, ok };
      })
    );

    for (const wr of waveResults) {
      if (wr.status === "fulfilled" && wr.value.ok) {
        results.push({
          waveName: wave.name,
          booking: wr.value.prepared.booking.originalName,
          hour: wr.value.prepared.slot.hour,
          success: true,
        });
      } else {
        const reason =
          wr.status === "rejected"
            ? String(wr.reason)
            : "slot taken or failed";
        results.push({
          waveName: wave.name,
          booking:
            wr.status === "fulfilled"
              ? wr.value.prepared.booking.originalName
              : "unknown",
          hour:
            wr.status === "fulfilled"
              ? wr.value.prepared.slot.hour
              : "unknown",
          success: false,
          error: reason,
        });
      }
    }

    // Checkout after each wave
    const successes = results.filter(
      (r) => r.waveName === wave.name && r.success
    );
    if (successes.length > 0) {
      log(`  Checking out ${successes.length} items...`);
      const remark =
        prepared[0]?.booking.remark ?? "booking";
      const { success, url } = await checkout(client, remark);
      log(
        `  Checkout: ${success ? "SUCCESS" : "FAILED"} (${url})`
      );
    }
  }

  if (keepaliveTimer) clearInterval(keepaliveTimer);

  // Step 8: Report
  log("=== RESULTS ===");
  for (const r of results) {
    const status = r.success ? "OK" : `FAIL: ${r.error}`;
    log(`  [${r.waveName}] ${r.booking} @ ${r.hour}: ${status}`);
  }

  const successCount = results.filter((r) => r.success).length;
  log(
    `Done: ${successCount}/${results.length} slots booked`
  );

  return results;
}
```

- [ ] **Step 2: Commit**

```bash
git add src/bot.ts
git commit -m "feat: add bot orchestrator with pre-warm and wave execution"
```

---

### Task 10: CLI entry point

**Files:**
- Create: `src/cli.ts`

- [ ] **Step 1: Implement CLI**

Create `src/cli.ts`:

```typescript
import "dotenv/config";
import { runBot } from "./bot.js";
import { syncCatalog } from "./sync/catalog.js";
import { authenticate } from "./auth/saml.js";
import { ReboksClient } from "./api/client.js";
import { resolveFilters } from "./api/filters.js";
import { loadConfig } from "./config/loader.js";

const command = process.argv[2];
const flags = process.argv.slice(3);

function log(msg: string): void {
  console.log(`[${new Date().toISOString()}] ${msg}`);
}

async function main(): Promise<void> {
  switch (command) {
    case "book": {
      const now = flags.includes("--now");
      await runBot({ now });
      break;
    }

    case "sync": {
      const username = process.env.NUS_USERNAME;
      const password = process.env.NUS_PASSWORD;
      if (!username || !password) {
        console.error("Set NUS_USERNAME and NUS_PASSWORD in .env");
        process.exit(1);
      }
      log("Authenticating...");
      const cookies = await authenticate(username, password);
      const client = new ReboksClient(cookies);
      await client.getHtml("/home");
      log("Syncing catalog...");
      const outPath = await syncCatalog(client);
      log(`Catalog written to ${outPath}`);
      break;
    }

    case "verify": {
      const username = process.env.NUS_USERNAME;
      const password = process.env.NUS_PASSWORD;
      if (!username || !password) {
        console.error("Set NUS_USERNAME and NUS_PASSWORD in .env");
        process.exit(1);
      }
      log("Authenticating...");
      const cookies = await authenticate(username, password);
      log(`Got ${Object.keys(cookies).length} cookies`);
      const client = new ReboksClient(cookies);
      await client.getHtml("/home");
      log(`CSRF: ${client.csrf.substring(0, 8)}...`);

      const config = loadConfig();
      log(`Selecting group: ${config.settings.group_sid}`);
      await client.post("/profile/supplementary", {
        sid: config.settings.group_sid,
      });

      const allBookings = config.waves.flatMap((w) => w.bookings);
      log(`Resolving ${allBookings.length} bookings...`);
      const resolved = await resolveFilters(
        client,
        config.settings,
        allBookings
      );
      log("All filters resolved successfully:");
      for (const b of resolved.bookings) {
        log(
          `  ${b.originalName} → activity=${b.activityId} venue=${b.venueId} sub=${b.subVenueId}`
        );
      }
      log(`Max booking date: ${resolved.maxDate}`);
      log("Verification complete — all filters valid");
      break;
    }

    default:
      console.log(`Usage:
  npm run book              Full booking flow (waits for fire_time)
  npm run book -- --now     Book immediately (ad-hoc)
  npm run sync              Sync venue catalog to docs/catalog.md
  npm run verify            Dry-run: auth + resolve filters only`);
      process.exit(command ? 1 : 0);
  }
}

main().catch((err) => {
  console.error("Fatal:", err);
  process.exit(1);
});
```

- [ ] **Step 2: Verify CLI help works**

Run: `npx tsx src/cli.ts`
Expected: prints usage message

- [ ] **Step 3: Commit**

```bash
git add src/cli.ts
git commit -m "feat: add CLI entry point with book, sync, verify commands"
```

---

### Task 11: Integration test — verify command

This task requires a real `.env` with credentials. It validates the full pre-warm pipeline end-to-end.

- [ ] **Step 1: Create .env with real credentials**

The user creates this file manually (not committed):

```
NUS_USERNAME=<their_id>@u.nus.edu
NUS_PASSWORD=<their_password>
```

- [ ] **Step 2: Run verify command**

Run: `npm run verify`

Expected output:
```
Authenticating...
Got N cookies
CSRF: abcd1234...
Selecting group: 5456-104358
Resolving N bookings...
  Swimming (Halls/RCs) @ Kent Ridge - Indoor Olympic-size Swimming Pool / Swimming Lane 5 → activity=284 venue=9 sub=73
  ...
Max booking date: 2026-07-25T00:00:00+0800
Verification complete — all filters valid
```

If any filter name doesn't match, the error message will show available options — update `bookings.yaml` accordingly.

- [ ] **Step 3: Run sync command**

Run: `npm run sync`

Expected: writes `docs/catalog.md` with the full venue tree.

- [ ] **Step 4: Examine a search response to refine the HTML parser**

Run a quick script to capture the actual search HTML:

Create `src/debug-search.ts`:

```typescript
import "dotenv/config";
import { writeFileSync } from "node:fs";
import { authenticate } from "./auth/saml.js";
import { ReboksClient } from "./api/client.js";
import { loadConfig } from "./config/loader.js";
import { resolveFilters } from "./api/filters.js";
import { search, formatDate, type SearchParams } from "./api/booking.js";
import { calcTargetDate } from "./scheduler/timer.js";

const config = loadConfig();
const cookies = await authenticate(
  process.env.NUS_USERNAME!,
  process.env.NUS_PASSWORD!
);
const client = new ReboksClient(cookies);
await client.getHtml("/home");
await client.post("/profile/supplementary", {
  sid: config.settings.group_sid,
});

const allBookings = config.waves.flatMap((w) => w.bookings);
const resolved = await resolveFilters(
  client,
  config.settings,
  allBookings
);

// Search for the first booking on a currently available date (not the future target)
const rb = resolved.bookings[0];
const today = new Date();
const dateStr = formatDate(today);

const params: SearchParams = {
  csrf: client.csrf,
  groupOneId: resolved.groupOneId,
  groupTwoId: resolved.groupTwoId,
  activityId: rb.activityId,
  venueId: rb.venueId,
  subVenueId: rb.subVenueId,
  dateFrom: dateStr,
  dateTo: dateStr,
};

const { html, slots } = await search(client, params);
writeFileSync("debug-search-response.html", html);
console.log(`HTML saved to debug-search-response.html (${html.length} bytes)`);
console.log(`Parsed ${slots.length} slots`);
if (slots.length > 0) {
  console.log("Sample slot:", slots[0]);
}
```

Run: `npx tsx src/debug-search.ts`

Use the output HTML to refine `parseSearchResults()` in `src/api/booking.ts` if the current regex patterns don't match. Update the parser, re-run, and verify slots are parsed correctly.

- [ ] **Step 5: Clean up debug files and commit**

```bash
rm src/debug-search.ts debug-search-response.html
git add -A
git commit -m "feat: verify integration and refine search parser"
```

---

### Task 12: Ad-hoc booking test

- [ ] **Step 1: Test a real ad-hoc booking**

Pick a non-critical slot (a time nobody wants) and run:

```bash
npm run book -- --now
```

Expected: The bot authenticates, resolves filters, searches, attempts to add to cart, and checks out. Verify on the REBOKS website that the booking appeared.

- [ ] **Step 2: If checkout batching needs adjustment**

If the cart groups items from parallel add-to-cart requests within the same wave, checkout once per wave is correct. If each add-to-cart creates a separate cart entry that needs individual checkout, update `bot.ts` to checkout after each successful add-to-cart instead of batching per wave.

- [ ] **Step 3: Final commit**

```bash
git add -A
git commit -m "feat: verified end-to-end booking flow"
```
