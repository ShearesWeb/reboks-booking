# REBOKS Pre-Search Cache & Captcha Bypass — Design Spec

_2026-06-01_

## Problem

REBOKS added a **server-side image captcha** to the `group_booking` **search** response (new since 2026-05-24). The bot's hot path is `search → add-to-cart → checkout`; with search captcha-gated, `parseSearchResults` finds zero rows and nothing is ever booked. The user observed this as "an error booking at 9pm," but it actually breaks *all* bookings.

Three further issues surfaced during investigation:
- `clearCart` is broken (delete POST omits CSRF), so carts silently accumulate.
- After-hours booking hours in config are half-hours (`21:30`/`22:30`) but real slots are on the hour (`21:00`/`22:00`).
- The user wants the booking range widened from a single day to a **1-week window ending at the target date**, booking every day in it.

## Key finding (reverse-engineered & verified live)

**add-to-cart is NOT captcha-gated**, and its request is fully reconstructable without a fresh search:

```
GET /facilities/group_booking
    ?csrf_test_name=<csrf>
    &table_exclusive_length=10
    &add_cart=Add to shopping cart
    &result=<row|row|...>
    &params=732|<activityId>|<venueId>|<ISO_from>|<ISO_to>||5|<subVenueId>||
```

- `params` dates are ISO `yyyy-mm-dd` (not the `formatDate` "Sat, 25 Jul 2026" form).
- `732` and `5` are constants reusable across dates (proven: a May-24 `params` booked a Jul-26 slot by swapping only the date).
- `result` values are **row indices relative to currently-available slots**. On a freshly-opened date (nothing booked) they are the full, time-ordered sequence (row 1 = earliest slot of the day). They shift as slots are taken.

**Strategy:** harvest each booking's `params` template + canonical hour→row mapping once (out of the 9am hot path, solving the captcha a single time), cache it, then at 9am fire only add-to-cart with the target date swapped in. No search, no captcha in the hot path.

## Architecture

Two phases, plus a one-time/occasional harvest.

### 1. Harvest (`npm run harvest`) — occasional, out of hot path

For each booking in `bookings.yaml`:
1. Authenticate, select group, init exclusive session.
2. Search an **already-open** date (e.g. today + 30) for the booking's activity/venue/sub-venue.
3. If the response is a captcha page → **manual-assist via Telegram** (see below) → resubmit the search with `captcha_response`.
4. From the (now real) results, extract:
   - the `params` string (the hidden `id="params"` input),
   - the venue's **canonical time-ordered hour list** (so we can compute `row = index of hour`). Capture from a full-availability snapshot; if the chosen open date is partially booked, fall back to the just-opened edge date (today + `booking_window_days`) which is always fresh.
5. Write all bookings' harvested data to `src/config/booking-cache.json`.

The cache is reusable day-to-day; re-harvest only when a venue's structure changes (the catalog has been structurally stable).

### 2. Fire (`npm run book`) — daily at 9am

1. Pre-warm: auth, CSRF, group select, init exclusive, **load `booking-cache.json`** (no live search needed).
2. Wait until `fire_time` (existing precision timer + keepalive).
3. At fire: `clearCart` (fixed), then for each booking, for each target date in the week window:
   - build `params` from the cached template with the date swapped to ISO,
   - build `result` from cached rows for the booking's desired hours,
   - fire one add-to-cart per (booking, date) so all hours resolve against one snapshot.
4. `getCart` → `checkout` → DB write → Telegram report (unchanged).

### Cache file schema (`src/config/booking-cache.json`)

```jsonc
{
  "harvestedAt": "2026-06-01T...",
  "bookings": [
    {
      "key": "<activity> @ <venue> / <sub_venue>",   // matches resolved booking
      "activityId": "284", "venueId": "9", "subVenueId": "73",
      "paramsTemplate": "732|284|9|{from}|{to}||5|73||", // {from}/{to} = ISO date placeholders
      "hourRows": { "09:00": 1, "10:00": 2, "16:00": 8, ... }  // canonical hour → row index
    }
  ]
}
```

At fire time `result` = the cached row indices for the booking's `hours`, joined by `|`. A missing hour in `hourRows` is logged and skipped (cache likely stale → prompt re-harvest).

## Captcha manual-assist via Telegram

Extend `src/notify/telegram.ts`:
- `sendPhoto(buffer, caption)` — POST the captcha image to `sendPhoto`.
- `awaitReply(timeoutMs)` — poll `getUpdates` (long-poll) for the next message from the configured chat, return its text (the captcha code).

Harvest flow on captcha: fetch `captcha_setup` image → `sendPhoto` → `awaitReply` → resubmit search with `captcha_response`. Retry up to N times on wrong code. This lives only in the harvest path; the 9am fire never touches it.

## Config / behavior changes

- `bookings.yaml`: after-hours `hours` `["21:30","22:30"]` → `["21:00","22:00"]` (all five after-hours entries). Audit every entry so all hours are on the hour.
- New setting `booking_range_days: 7` (width of the window ending at the target date; distinct from the existing `booking_window_days: 62`, which sets how far ahead the target is). Fire loops dates `target-(booking_range_days-1) .. target`.
- `clearCart` fix: include `csrf_test_name`; re-GET `/cart` to refresh CSRF before each delete (CodeIgniter regenerates per POST); keep `booking_id`+`shopping_cart_item_id` field names.

## Error handling

- Harvest: captcha retry with backoff; if a venue yields no real rows after solve, log and continue (don't abort the whole harvest).
- Fire: per (booking,date) add-to-cart is independent; a 500/empty (slot taken) is logged, not fatal. Existing retry/backoff retained.
- Stale cache: missing hour-row or add-to-cart consistently failing → Telegram warns "cache may be stale, re-harvest".

## Testing

- Unit: `params` template rendering (date swap, ISO format), `result` assembly from `hourRows`, cache load/validate (zod), fixed `clearCart` request shape (csrf present, field names), week-window date enumeration. Pure functions, no network.
- Existing tests updated for the after-hours hours and any signature changes.
- Manual: one live harvest (Telegram solve) + a `--dry-run` fire that builds requests and logs them without checkout.

## Out of scope

- Auto-solving the captcha (vision/OCR) — deferred; manual-assist is sufficient since harvest is rare.
- Changing the auth/SAML flow, scheduler, or infra.
