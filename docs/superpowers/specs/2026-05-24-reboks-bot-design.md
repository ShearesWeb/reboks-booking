# REBOKS Booking Bot — Design Spec

## Overview

Automated bot for booking NUS sports venues via the REBOKS system. Targets the 9 AM daily booking window when new slots open. Uses a hybrid approach: Playwright for SAML/ADFS authentication, raw HTTP for all booking operations to minimize latency.

## Goals

- Book venues the instant the booking window opens at 9 AM
- Support bulk booking via declarative YAML config with wave-based priority
- Maintain a synced catalog of all available venues/activities for reference
- Be maintainable: typed, modular, well-structured

## Architecture

**Approach: Hybrid (Playwright auth + raw HTTP booking)**

Playwright handles the SAML/ADFS authentication dance (multi-redirect, hidden form fields). After auth, session cookies are extracted. All subsequent API calls use Node.js `fetch` with those cookies — no browser overhead in the hot path.

### Project Structure

```
reboks-booking/
├── src/
│   ├── auth/
│   │   └── saml.ts          # Playwright SAML/ADFS → extract cookies
│   ├── api/
│   │   ├── client.ts        # HTTP client wrapper (cookies, CSRF, base URL)
│   │   ├── filters.ts       # Cascading filter resolution (name → ID)
│   │   └── booking.ts       # Search, add-to-cart, checkout
│   ├── config/
│   │   ├── schema.ts        # Zod validation for bookings.yaml
│   │   └── loader.ts        # Load + validate YAML config
│   ├── sync/
│   │   └── catalog.ts       # Fetch all options → write docs/catalog.md
│   ├── scheduler/
│   │   └── timer.ts         # Precision wait until fire_time
│   ├── bot.ts               # Orchestrator: pre-warm → wait → fire → report
│   └── cli.ts               # CLI entry: book, book --now, sync, verify
├── config/
│   └── bookings.yaml        # Booking declarations
├── docs/
│   └── catalog.md           # Auto-generated venue/activity reference
├── .env                     # NUS_USERNAME, NUS_PASSWORD (gitignored)
├── .env.example             # Template
├── tsconfig.json
└── package.json
```

### Module Responsibilities

**`auth/saml.ts`** — Launches headless Playwright, navigates the full SAML/ADFS flow using credentials from `.env`. Returns session cookies as a plain object. No browser stays open after auth.

**`api/client.ts`** — Thin wrapper around `fetch`. Seeded with cookies from auth. Handles:
- Cookie header injection
- CSRF token extraction (scraped from HTML on first page load)
- Base URL prefixing
- Response parsing (JSON or HTML)

**`api/filters.ts`** — Resolves human-readable names from config to numeric IDs via the cascading filter APIs. Resolution order:
1. `getGroupFilterLevelTwoByFilterOne(group_one_id)` → match `group_two` name → ID
2. `getGroupActivityByFilterTwo(group_two_id)` → match `activity` name → ID
3. `getVenues(activity_id)` → match `venue` name → ID
4. `getSubvenueVenue(venue_id, activity_id)` → match `sub_venue` name → ID

Errors loudly if any name doesn't match (prevents booking the wrong thing).

**`api/booking.ts`** — Three operations:
- `search(filters, date)` → GET the group_booking page with filter params, parse HTML to extract slot/schedule IDs per hour
- `addToCart(csrf, slotParams)` → GET with add_cart params (pre-built URL)
- `checkout(csrf, remark)` → POST /cart with CSRF + remark

**`config/schema.ts`** — Zod schema validating the bookings.yaml structure. Catches misconfiguration before runtime.

**`config/loader.ts`** — Reads bookings.yaml, parses YAML, validates against schema, returns typed config object.

**`sync/catalog.ts`** — Walks the entire filter tree top-down, fetches all available options at each level, writes a human-readable `docs/catalog.md` with all activities, venues, sub-venues, and their IDs.

**`scheduler/timer.ts`** — Calculates target date (today + booking_window_days). Provides a precision sleep function that busy-waits the final 100ms for accurate 9:00:00.000 firing. Sends periodic keepalive pings during the wait.

**`bot.ts`** — Orchestrator. Sequences the full flow:
1. Load config
2. Authenticate
3. Resolve filters
4. Search all bookings (extract slot IDs)
5. Pre-build all add-to-cart URLs
6. Wait for fire_time (or skip if `--now`)
7. Execute waves sequentially, bookings within each wave in parallel
8. Report results

**`cli.ts`** — Entry point. Commands:
- `book` — Full flow with timer wait
- `book --now` — Ad-hoc, fire immediately
- `sync` — Update docs/catalog.md
- `verify` — Dry-run: auth + resolve, no booking

## Configuration

### `.env`
```
NUS_USERNAME=your_id@u.nus.edu
NUS_PASSWORD=your_password
```

### `bookings.yaml`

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

      - activity: "Swimming (Halls/RCs)"
        venue: "Kent Ridge - Indoor Olympic-size Swimming Pool"
        sub_venue: "Swimming Lane 3"
        hours: ["7:00", "8:00"]
        remark: "training"

  - name: "Wave 2 - Fallback"
    bookings:
      - activity: "Swimming (Halls/RCs)"
        venue: "Kent Ridge - Indoor Olympic-size Swimming Pool"
        sub_venue: "Swimming Lane 4"
        hours: ["7:00", "8:00", "9:00"]
        remark: "training"
```

`group_one` and `group_two` live in settings since they're shared across all bookings for this group representative.

## Execution Flow

### Pre-warm Phase (~5 minutes before fire_time)

```
1. Load & validate bookings.yaml
2. Auth: Playwright SAML/ADFS → session cookies
3. Create HTTP client with cookies
4. Fetch CSRF token from page load
5. POST /profile/supplementary with group_sid
6. Resolve nested filters (group_one → group_two → per-booking activity/venue/sub_venue)
7. Calculate target_date = today + booking_window_days
8. Search: GET group_booking page for each booking + date
   → Parse HTML → extract schedule/slot IDs per available hour
9. Pre-build add-to-cart URLs for every booking × hour combination
10. Start keepalive pings (periodic GET to prevent session expiry)
11. Wait for fire_time (precision timer)
```

### Fire Phase (09:00:00.000)

```
For each wave (sequential):
  For each booking in wave (parallel):
    For each hour in booking.hours (parallel):
      1. GET pre-built add-to-cart URL
      2. If success → POST /cart (checkout) with CSRF + remark
      3. Record result (success/fail/already-taken)
  Wait for all bookings in wave to settle
  Log wave results

Print final summary across all waves
```

### Slot ID Strategy

Slot/schedule IDs may not exist for the target date until 9 AM when the window opens. Two strategies:

1. **Predictable IDs**: If testing reveals IDs are deterministic (e.g., derived from venue+date+hour), pre-build full URLs during pre-warm.
2. **Dynamic IDs**: If IDs are server-generated, the search step moves into the fire phase — search at 9:00:00.000, parse immediately, then fire add-to-cart. Still fast since it's a single HTTP GET + parse per booking.

Implementation will test which case applies and handle accordingly.

## Auth Flow (SAML/ADFS)

Captured from session recording:

1. `GET /auth/requestAdfsV2` → redirect to SAML provider
2. `GET /nus_saml_provider/.../adfs/auth/reboks-sa` → redirect to NUS ADFS
3. ADFS login page: `POST` with `UserName` + `Password` + `AuthMethod=FormsAuthentication`
4. ADFS returns `SAMLResponse` → `POST` to `/nus_saml_provider/.../saml2-acs.php/reboks-sa`
5. SAML provider issues token → `POST /auth/redirectAdfs` with `token=...`
6. Session established, redirect to `/home`

Playwright handles steps 1-6 in headless mode, then cookies are extracted.

## API Endpoints (Discovered)

### Filter Cascade
- `GET /facilities/ajax/getGroupFilterLevelTwoByFilterOne/{group_one_id}` → categories JSON
- `GET /facilities/ajax/getGroupActivityByFilterTwo/{group_two_id}` → activities JSON
- `GET /ajax/getVenues/{activity_id}` → venues JSON (also returns `max_date`)
- `GET /facilities/ajax/getSubvenueVenue/{venue_id}/{activity_id}` → sub-venues JSON

### Booking
- `GET /facilities/group_booking?csrf_test_name=...&group_filter_one=...&group_filter_two=...&group_activity_filter=...&group_venue_filter=...&group_subvenue_filter=...&date_filter_from=...&date_filter_to=...&search=Search` → HTML with slot table
- `GET /facilities/group_booking?...&add_cart=Add+to+shopping+cart&result={slot_ids}&params={pipe_delimited_params}` → adds to cart
- `POST /cart` with `csrf_test_name=...&remark=...&pay=SUBMIT+NOW` → checkout
- `GET /cart/success` → confirmation

### Session
- `POST /profile/supplementary` with `sid={group_sid}` → select group representative
- Any authenticated page GET serves as keepalive

## Tech Stack

- **Runtime**: Node.js with TypeScript
- **Auth**: Playwright (headless Chromium)
- **HTTP**: Node.js built-in `fetch`
- **Config**: YAML (js-yaml) + Zod validation
- **Build**: tsx (for running TypeScript directly, no compile step needed)

## CLI Interface

```bash
npm run book              # Pre-warm → wait for fire_time → execute waves
npm run book -- --now     # Skip timer, fire immediately (ad-hoc / testing)
npm run sync              # Fetch all filters → update docs/catalog.md
npm run verify            # Dry-run: auth + resolve filters, no booking
```

## Error Handling

- **Auth failure**: Retry once, then abort with clear error message
- **Filter resolution failure**: Abort — never book the wrong venue because of a name mismatch
- **Add-to-cart failure**: Log as "slot taken", continue with other bookings
- **Checkout failure**: Log error, don't retry (avoid double-booking)
- **Session expiry during wait**: Keepalive pings detect this; re-auth if needed

## Catalog Sync

`npm run sync` walks the full filter tree and generates `docs/catalog.md`:

```markdown
# REBOKS Venue Catalog
_Auto-generated on 2026-05-24_

## NUS Halls & Residential Colleges (ID: 94)

### Other Sports Activity (ID: 108)

#### Swimming (Halls/RCs) (ID: 284)
- Kent Ridge - Indoor Olympic-size Swimming Pool (ID: 9)
  - Swimming Lane 3 (ID: 71)
  - Swimming Lane 4 (ID: 72)
  - Swimming Lane 5 (ID: 73)
  - Swimming Lane 6 (ID: 74)
- Kent Ridge - Outdoor Olympic-size Swimming Pool (ID: 10)
  - ...

#### Badminton (Halls/RCs) (ID: 267)
- ...
```

This gives a complete reference for writing `bookings.yaml`.
