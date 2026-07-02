# Booking-Day Success Split + Per-Group Slot Logging — Design Spec

_2026-07-02_

## Goal

Two changes to the live-fire path, both diagnostic/reporting only (no change to *what* the bot books):

1. **Per-group slot-count logging** — so every `(court, date)` logs `found=N matched=M added=X`,
   making it possible to see *why* a court books 0 (e.g. Stadium Field 1).
2. **Split the Telegram summary by date** — the success rate is measured against **the booking
   day only** (the freshly-opened date, `target = today+62`), so the 6 earlier
   released-slot-recheck dates no longer skew it. Slots claimed on those earlier dates are shown as
   a separate **"released slots also claimed"** bonus section.

**The 7-day booking window is unchanged.** `[target-6 .. target]` is intentional: `target` is the
newly-opened booking day; the 6 earlier dates are re-checked for released (cancelled) slots. Firing
behaviour is untouched.

## Definitions (locked)

- **Booking day** = `target` = `today + booking_window_days` (62) = the freshly-opened date (the
  latest date in the window).
- **Rate** = `booked-on-target / scheduled-for-target`. `scheduled-for-target` = the wishlist groups
  × their hours, at the target date only (~92). This is the denominator (replaces the old ~644).
- **Missed** = `scheduled-for-target − booked-on-target` (booking-day gaps only).
- **Released (bonus)** = slots the bot secured on any of the 6 earlier window dates
  (`target-6 .. target-1`). Shown separately, **never** counted in the rate.
- All booked slots (target *and* earlier) are still written to `facility_bookings` (DB) — the split
  is display-only.

---

## 1. Per-group slot-count logging

**`internal/booking/fire.go`** — change `fireGroup` return from `(added bool, err error)` to
`(found, matched int, added bool, err error)`:

- `found = len(slots)` — all time-slots the search returned for that court/date.
- `matched = len(inWindowRows(slots, wanted))` — those hitting the wanted hours.
- `added` — whether the add-to-cart succeeded (unchanged meaning).
- All existing early-returns updated to carry the counts (e.g. no-match → `(found, 0, false, nil)`;
  dry-run → `(found, matched, false, nil)`).

**`internal/booking/run.go`** — the `fire` closure (which has the court name + date) logs one line
per `(group, date)`:

```
  Stadium Field 1 2026-09-02: found=0 matched=0 added=false
  Tennis Court 4 2026-09-02: found=6 matched=2 added=true
```

Replaces the old "log only on added" line. Error and "no catalog ids" logs stay as-is. ~120
lines/run (7 dates × ~40 groups) — fine for CloudWatch.

---

## 2. Summary split by date

**`internal/booking/summary.go`** — `Summary` gains `Released`; `Booked`/`Total`/`Missed` become
target-day-scoped:

```go
type Summary struct {
    DryRun   bool
    Target   string       // ISO booking-day date (today+62)
    Dates    int          // window size (context only)
    Booked   []BookedSlot // booked ON the target day
    Total    int          // scheduled count for the target day (denominator)
    Missed   []BookedSlot // scheduled-for-target − booked-on-target
    Released []BookedSlot // slots claimed on the earlier window dates (bonus)
}
```

`summarizeScheduled` signature changes to take `target time.Time` (not the whole window) and split
`booked`:

```go
func summarizeScheduled(groups []bookingGroup, target time.Time, booked []BookedSlot) (total int, bookedTarget, missed, released []BookedSlot)
```

- `desired` = `{ (g.SubVenue, targetISO, h) : g ∈ groups, h ∈ g.Hours }`; `total = len(desired)`.
- `booked` split by `Date == targetISO`: matches → `bookedTarget` (+ into a key set); else →
  `released`.
- `missed` = `desired` keys not in the `bookedTarget` key set.
- `targetISO = target.Format("2006-01-02")` (matches `BookedSlot.Date`).

**`internal/booking/run.go`** — build `allBooked` (all secured slots, still all inserted into the
DB), then:

```go
total, bookedTarget, missed, released := summarizeScheduled(groups, target, allBooked)
sum.Total, sum.Booked, sum.Missed, sum.Released = total, bookedTarget, missed, released
```

(`target` is the existing `CalcTargetDate` local; `window` is still used for firing.)

**`internal/booking/ComposeSummaryMessage`** rendering:

- **runErr / nil / dry-run branches: unchanged.**
- **0 booked on target** (`len(Booked)==0`): concise line — `⚠️ REBOKS: booked 0/<Total> for
  <Target> — nothing secured on the day.` — do **not** dump the ~92-court miss list. Still append the
  Released section if `len(Released) > 0`.
- **>0 booked:**
  ```
  ✅ REBOKS: booked <len(Booked)>/<Total> for <Target> (the booking day)

  Booked:
  • <court> ×<count>            (alphabetical)
  Missed (<len(Missed)>):
  • <court> ×<count>            (biggest-gap-first)   — or "🎉 all scheduled slots booked" if none
  ```
- **Released section** (shown whenever `len(Released) > 0`, after Missed):
  ```
  🎁 Released slots also claimed (<len(Released)>):
  • <court> (<date>) ×<count>   (per court+date, sorted by court then date)
  ```
- Reuse the existing `writeSection` + `countBySubVenue` for Booked/Missed. Add a small
  `writeReleasedSection` (aggregates per `(court, date)`, same 40-line cap + `…and N more` tail).
- HTML-escape court names (existing `escapeHTML`).

---

## 3. Out of scope (flagged, not fixed here)

- **The noon-run-booked-0 anomaly** (add succeeded, checkout produced 0). The new slot logging makes
  it observable next run (`added=true` yet 0 booked → checkout/cart bug); fix is a follow-up.
- **Any Field-1 code fix** — depends on what the logging reveals (0 found = taken/not-offered;
  found-but-0-matched = wrong hours; matched-but-not-added = race loss).
- **The booking window / firing logic** — unchanged.

## 4. Testing

- **`fireGroup`** (`fire_test.go`): returns correct `found`/`matched`/`added` for no-slots,
  matched-none, and matched-and-added cases; update the 4 existing call sites to the new 4-value
  return.
- **`run_test.go`**: update its `fireGroup` call site to the 4-value return.
- **`summarizeScheduled`** (`summary_test.go`): target-day `total`; `booked` split into
  `bookedTarget` vs `released` by date; `missed` against the target day only; a court booked on both
  the target day and an earlier day appears in `Booked` and `Released` respectively.
- **`ComposeSummaryMessage`** (`summary_test.go`): header shows `<booked>/<Total> for <Target>`;
  Booked + Missed target-day sections; Released section renders per court+date and is omitted when
  empty; 0-booked concise line still shows Released if present; ordering + HTML escaping preserved.
- No new network/DB surface; window/firing tests (`timer_test.go`) unchanged.
