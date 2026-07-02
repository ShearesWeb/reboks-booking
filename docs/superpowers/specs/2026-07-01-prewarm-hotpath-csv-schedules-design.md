# Booking bot — pre-warm/hot-path split + CSV weekday schedules

**Date:** 2026-07-01
**Status:** Design — approved shape, pending written-spec review
**Scope:** Project B of a two-project effort. Depends on Project A
(`2026-07-01-facilities-reconcile-planear-design.md`) for the reconciled `facilities` table that
supplies `facility_id` at write time.

## 1. Purpose

Two goals:

1. **Move all non-time-critical work out of the 09:00 fire path.** Today the burst (`run.go:134-180`)
   still does catalog lookups, URL building, cart clearing, and — worst — solves the captcha at T=0.
   Under a first-come contested drop, that latency loses courts. Split the run into a **pre-warm
   phase** (serial, latency-tolerant, before fire) and a **hot path** (concurrent, minimal, at fire).

2. **Replace the DB schedule read with local CSV files.** `db.ReadSchedules` → per-weekday CSVs
   (`config/schedules/{monday..sunday}.csv`). The bot no longer reads `booking_schedules`. It keeps
   the `facility_bookings` write, resolving `facility_id` from the reconciled facilities table
   (Project A) at pre-warm — so schedule CSVs carry **no** `facility_id`.

Keep the burst concurrency (courts are cutthroat — confirmed). Harden it, don't remove it.

## 2. CSV weekday schedules

`config/schedules/{monday,tuesday,wednesday,thursday,friday,saturday,sunday}.csv`, baked into the
image (same as the catalog). One row = one bookable group:

```csv
priority,venue,sub_venue,activity,hours
1,Kent Ridge - Stadium,Stadium Field 1,Stadium Field No 1 (Halls/RCs),19:00 20:00
1,University Sports Centre - Sports Hall,Whole USC Sport Halls,USC Hall (Halls/RCs) - After Hours (Start 9.30pm),21:00 22:00
2,Kent Ridge - Multi-purpose Fields,Multipurpose Field 2,Field (Halls/RCs) - After Hours (Start 9.30pm),21:00 22:00
```

- **`priority`** preserves the old wave-index ordering (seed.go:81 set `priority = wave`). Lower fires
  first; it is the burst/solo-prime order. Waves collapse to this column — see §9 (out of scope).
- **`hours`** is a space-separated list of start hours (`H:MM`, non-zero-padded per the catalog
  contract). One row per `(venue, sub_venue, activity)` with all its hours — so a row maps **directly**
  to a `bookingGroup`; the DB's per-hour-row `groupSchedules` collapse is gone.
- No `facility_id`, no `day_of_week` (implicit in filename), no `remark` (checkout is one cart-level
  remark, a constant — matches current `run.go:183`).

**Weekday mapping:** the date window is `[target-6 .. target]` (7 consecutive dates = each weekday
once). Each date resolves its groups from `{weekday(date)}.csv`. **This lets each weekday book a
different set** — strictly more expressive than today's "same union every date." Preserving current
behavior = identical rows in all 7 files.

### 2.1 Loader — `internal/booking/schedule.go`

```go
// LoadWeekdaySchedules reads config/schedules/{weekday}.csv for all 7 days into a
// map[time.Weekday][]scheduleRow. A scheduleRow is (Priority, Venue, SubVenue, Activity, Hours).
func LoadWeekdaySchedules(dir string) (map[time.Weekday][]scheduleRow, error)
```

`scheduleRow` carries the CSV columns (no `FacilityID`). At pre-warm the loader's rows are turned
into `bookingGroup`s once the facility-id map is available (§4). Validation: non-empty
venue/sub_venue/activity, ≥1 parseable hour, parseable priority; a malformed row fails the load (fail
fast pre-fire, never mid-burst).

## 3. Data flow — two phases

```
PRE-WARM (serial, before FIRE_TIME)                 HOT PATH (concurrent, at FIRE_TIME)
──────────────────────────────────                  ──────────────────────────────────
login (chromedp) ─┐                                 per date in window:
SelectGroup + InitExclusiveSession                    solo-prime groupsForDate[0]  (serial)
load 7 weekday CSVs                                   burst rest @ search_concurrency:
ListReboksFacilities → (venue,sub)→id map               shot = search GET + AddToCart GET
build per-(date,group) shots (ix.Lookup+BuildParams) finalize: GetCart → Checkout
ClearCart (live)                                      InsertBooking (uses id map)
keepalive-as-search on an open date → pre-solve       Telegram summary
  captcha, repeat until ~T-10s
WaitUntil(FIRE_TIME) ───────────────────────────────▶
```

## 4. Pre-warm phase (new `prewarm` step in `booking.Run`)

Runs everything hoistable, in order, before `WaitUntil`:

1. `SelectGroup(s.GroupSID)` + `InitExclusiveSession()` (as today).
2. **Load schedules:** `LoadWeekdaySchedules("config/schedules")`.
3. **Facility-id map:** `store.ListReboksFacilities(ctx)` → `map[(venue,sub_venue)]facilityID`
   (active reboks rows). Sole DB read; off the hot path. A schedule row whose `(venue, sub_venue)` is
   absent → **log + skip that group** (facility not reconciled) so the run still fires the rest.
4. **Build shots:** for each date in the window and each group of that date's weekday, resolve
   `ids := ix.Lookup(venue, sub, activity)` and `fallback := BuildParams(ids, iso, iso)` now (pure
   CPU). A `shot` holds `{date, group, ids, human, iso, fallback}`. Groups with no catalog ids →
   log + skip (as today). The search URL's only live input is the CSRF token, injected at fire
   (`BuildSearchURL(s, ids, human, human, c.CSRF())` — a trivial concat; GET search token, not
   CSRF-validated by CodeIgniter).
5. **ClearCart** (live only) — moved here from post-fire (`run.go:128`). Clears a prior run's stale
   cart; single-tenant, no reason to wait for T=0.
6. **Keepalive-as-search:** replace the `GET /home` keepalive with a real group-booking search on an
   already-open date (`primeDate` = newest date `< target` that has groups; fall back to `GET /home`
   if none). Each tick calls `searchWithCaptcha` on that date's first group: keeps the session warm
   **and** provokes any captcha early so the solver clears it before 9. Repeats every
   `keepalive_interval_seconds` until ~T-10s.

`facilityIDByVenueSub` (for the write + summary naming) is built from the resolved groups here, as
today.

## 5. Hot path (trimmed `Run` fire loop)

Per date in the window:

- `groupsForDate := shotsByDate[date]`, priority-ordered.
- **Solo-prime** `groupsForDate[0]` serially (the captcha correctness fallback), **on every date**
  (was `di == 0` only — see §6).
- **Burst** the rest at `semaphore.NewWeighted(search_concurrency)` with a `WaitGroup` barrier per
  date (unchanged mechanism).
- Each shot fires `fireGroup`: `search GET` (+ captcha solve only if a *fresh* challenge appears) →
  filter in-window rows → `AddToCart GET` (3× backoff). No catalog lookup, no `BuildParams`, no cart
  clear, no captcha wait on the happy path.

Post-burst (serial, unchanged): `GetCart` → `Checkout` → per-hour `InsertBooking` → `summarizeScheduled`
→ Telegram summary.

## 6. Concurrency correctness (folds in prior vetting)

- **Solo-prime every date** closes the `lastSearchHTML` wrong-image race: today only date 0 primes,
  so a fresh captcha on a later date lets N burst goroutines overwrite `lastSearchHTML` before the
  single-flight `fetchImage` reads it (fire.go:36-43 SAFETY INVARIANT only held for date 0). Priming
  each date restores the invariant for all dates.
- **CSRF — non-issue (operator-confirmed).** The `csrf_test_name` token is **stable across requests**,
  not regenerated per-POST. (This overturns the old `design.md:308` INVARIANT "CI regenerates csrf
  after each POST → re-fetch before every POST"; that was a wrong assumption.) So the burst just uses
  the latest shared `c.CSRF()` in a **single** request — no per-request token isolation, no
  GET-then-re-scrape refresh dance. `AddToCart` already does exactly this (`cart.go:107`). No new CSRF
  machinery; do not add refetch round-trips to new code. Existing captcha-resubmit re-scrape
  (`fire.go:86`) is left as-is (harmless), not extended.
- **Single-flight captcha solver** stays — still required if a fresh captcha lands mid-burst.

## 7. Captcha — two-layer strategy

- **Layer 1 (pre-9, best-effort):** keepalive-as-search (§4.6) provokes + solves the captcha before
  fire, clearing the session. Removes the solve from the hot path when it works.
- **Layer 2 (T=0, guaranteed):** the per-date solo-prime solves any *fresh* captcha REBOKS issues
  under 09:00 load, before that date's burst. Correctness does not depend on Layer 1.
- **OCR keeps Layer 2 cheap:** when a solve is unavoidable in the hot path, OCR turns it into a
  ~1-2s API call instead of a human-Telegram wait (`env.OCREnabled`, already wired in book.go).

Resolves "captcha may not be open before 9": no layer depends on the captcha appearing pre-9.

**Layer 1 is an untested hypothesis (ship it to learn).** Whether a pre-9 search on an open date
actually provokes the captcha, and whether the cleared state survives to 09:00, are REBOKS-behavior
unknowns we validate in prod, not assumptions. Correctness rides on Layer 2, so shipping Layer 1
"blind" is safe. **Requirement: instrument it** so logs answer the question later —
- per keepalive-as-search tick: log whether a captcha page appeared and whether a solve happened;
- per date at fire: log captcha-seen / solved / clean on the solo-prime search;
- one summary line: was the session captcha-clear entering 09:00?

This directly fills the "zero per-date captcha logging" gap noted in prior prod postmortems.

## 8. Removed / changed

- **Delete** `db.ReadSchedules`, `db.ScheduleRow`, `booking/group.go` (`groupSchedules`) + tests.
- **Add** `booking/schedule.go` (CSV loader) + `config/schedules/*.csv` (migrated from
  `config/bookings.yaml`: each wave's bookings, `priority = wave index`, replicated across all 7
  weekday files to preserve current behavior; edit per-day later).
- **Move** `ClearCart` to pre-warm; **precompute** shots in pre-warm.
- **Keepalive** GETs a search instead of `/home`.
- `store.ListReboksFacilities` reused by the bot (kept). `store.InsertFacility/UpdateFacility/
  DeactivateFacility` become dead once Project A moves reconcile to its own DB client — Project A
  deletes them.
- **Delete (DECIDED):** the `seed-schedules` subcommand + `internal/seed` + `config/bookings.yaml`.
  The bot no longer reads `booking_schedules`; CSVs are the schedule source of truth and CI's
  plan/apply (Project A) populates `facilities`. `booking_schedules` rows are no longer written from
  this repo (the table itself lives in intranet's schema — dropping it is out of scope, §9).

## 9. Out of scope (explicit)

- **Per-wave time-gating.** Today both EventBridge schedules (09:00, 12:00 — infra/scheduler.tf) run
  the same container and fire the **full** schedule set at their `FIRE_TIME`; waves are ordering only,
  not time windows. This design preserves that. Making wave 1 fire only at 09:00 and wave 2 only at
  12:00 would need a wave/time selector and is a separate change.
- **Dropping the `booking_schedules` table** (owned by intranet's schema).

## 10. Testing

- `schedule_test.go`: CSV parse (valid, malformed row rejected, hours list, weekday mapping,
  missing-file handling).
- Pre-warm: facility-id map build; unknown `(venue,sub_venue)` skipped with log; shots precomputed for
  every `(date, group)`; ClearCart called pre-fire (extend the existing fake `searcher` assertions).
- Hot path: solo-prime runs per date (not just date 0); dry-run still issues no AddToCart/Checkout/
  ClearCart; burst bounded by `search_concurrency`.
- Keepalive-as-search: on a captcha page it solves once; falls back to `/home` when no open date has
  groups.
- Captcha single-flight concurrency test stays green.
- Captcha observability (§7): assert the per-tick / per-date / entering-09:00 log lines are emitted
  (so prod logs can later confirm whether Layer 1 pre-solve actually works).

```
