# Telegram Booking Summary — Booked + Missed Slots — Design Spec

_2026-06-30_

## Goal

Extend the Telegram booking summary (`ComposeSummaryMessage`) so that, on a live run, it reports
**not just how many slots were booked but which scheduled slots were missed**, with a
`booked/total` denominator. Example:

```
✅ REBOKS: booked 40/644 slots (target 2026-08-29, 7-day window)

Booked:
• Tennis 1 ×7
• Swimming ×7
…
Missed (604):
• Basketball 22 ×7
• Squash 3 ×2
• Tennis 2 ×1
```

## Definition (locked)

- **Desired set** = every `(sub_venue, date, hour)` the bot was scheduled to book = the live
  `booking_schedules` groups (seeded from `config/bookings.yaml`) **expanded across the 7-date
  window** × each group's wanted hours. One wishlist court-hour (e.g. `Tennis 1 @ 19:00`) counts as
  one slot **per window date**, so the denominator is per court-hour-**date** (~644), not per
  court-hour (~92).
- **Booked set** = `sum.Booked` (the per-hour rows secured at checkout).
- **Missed** = desired − booked, by key `(sub_venue, date, hour)`.
- **Denominator (`Total`)** = `len(desired)`.
- **Invariant:** booked ⊆ desired (the bot only carts wanted hours), so
  `len(Booked) + len(Missed) == Total`.
- "Missed" intentionally **includes slots that were never available** (court closed / already
  taken). This is the honest intent-vs-outcome view; most misses are expected attrition, and the
  denominator is large by design.

## Decisions (locked)

- **Format:** two sections — `Booked:` then `Missed (N):` — each aggregated per sub-venue with a
  `×count`. A court may appear in both (e.g. booked ×6, missed ×1).
- **Compute in `Run`, format in `ComposeSummaryMessage`** (Approach A). All inputs (`groups`,
  `window`, `sum.Booked`) already exist in `Run`. No fire-loop, network, or DB changes.
- **No per-reason breakdown** (unavailable vs lost-the-race) — out of scope; the bot can't cheaply
  distinguish them.

---

## Components

### 1. `Summary` gains two fields (`internal/booking/summary.go`)

```go
type Summary struct {
    DryRun bool
    Target string
    Dates  int
    Booked []BookedSlot
    Total  int          // denominator: |desired| (scheduled court-hour-dates)
    Missed []BookedSlot // desired − booked
}
```

### 2. Pure helper to compute the misses (`internal/booking/summary.go`)

```go
// summarizeScheduled enumerates the desired (sub_venue, date, hour) set from the
// schedule groups across the window, and returns the total count and the slots
// that were scheduled but not booked. Pure + deterministic → unit-testable
// without a live run.
func summarizeScheduled(groups []bookingGroup, window []time.Time, booked []BookedSlot) (total int, missed []BookedSlot)
```

- Builds `desired` as a `map[slotKey]bool` (`slotKey{sub string; date string; hour int}`), deduped.
- **Date format must match `BookedSlot.Date`:** format window dates with `"2006-01-02"` (the same
  ISO layout `Run` uses for `BookedSlot.Date`), or the key subtraction silently never matches and
  every slot reports as missed.
- `total = len(desired)`.
- `missed` = desired keys absent from the booked key set, materialised as `[]BookedSlot`.
- `Run` calls it after checkout and sets `sum.Total` / `sum.Missed`.

### 3. `ComposeSummaryMessage` renders the two sections

- Header: `✅ <b>REBOKS</b>: booked <b>{len(Booked)}</b>/<b>{Total}</b> slots (target %s, %d-day window)`.
- **Booked section:** existing per-sub-venue aggregation, **sorted alphabetically** (unchanged
  behaviour).
- **Missed section:** `Missed (<len(Missed)>):` then per-sub-venue `×count`, **sorted by count
  descending, then name** (surface the biggest gaps first — this section is for spotting what to
  worry about).
- One shared helper `countBySubVenue([]BookedSlot) map[string]int` backs both sections (DRY); each
  caller orders the keys per its own rule.

### 4. Edge cases

- **All booked (`len(Missed)==0`):** omit the Missed section; append `🎉 all scheduled slots
  booked`.
- **0 booked (`len(Booked)==0`):** keep the existing concise line, with the denominator —
  `⚠️ <b>REBOKS</b>: ran but secured <b>0</b>/<b>{Total}</b> slots — nothing available (target %s,
  %d-day window).` Do **not** dump the full miss list (it would be every court, ~all 644).
- **Dry-run:** unchanged (no booking → no Total/Missed computed).
- **Failure (`runErr != nil`):** unchanged.
- **Length guard (defensive):** sub-venues are bounded (~32), so worst case is ~64 lines (< 2 KB,
  well under Telegram's 4096). Still, cap **each** section at 40 lines and append
  `…and N more courts` if exceeded, so an unexpectedly large catalog can't produce an oversized
  message that Telegram rejects.

---

## Data flow

```
ReadSchedules → groups ─┐
EnumerateDateWindow → window ─┤→ summarizeScheduled(groups, window, sum.Booked)
checkout → sum.Booked ─┘        → (Total, Missed) → sum.Total, sum.Missed
                                                   → ComposeSummaryMessage(sum, nil)
                                                   → tg.SendMessage(...)  (channel; existing defer in book.go)
```

The summary is still sent by the existing `defer` in `cmd/reboks/book.go`; no caller changes.

---

## Testing

- **`summarizeScheduled` (unit):**
  - desired = groups × window × hours; `total` correct; `missed = desired − booked`.
  - booked ⊆ desired → `len(Booked)+len(Missed)==Total`.
  - a court split across two activities (daytime + after-hours, different hours) keys cleanly
    (no collision, both hours counted).
  - a fully-booked court yields no misses; a never-booked court yields `×(len(hours)×|window|)`.
- **`ComposeSummaryMessage` (unit):**
  - booked + missed sections render with correct header denominator and counts.
  - a court appearing in both sections.
  - all-booked → 🎉 line, no Missed section.
  - 0-booked → concise `0/Total` line, no miss dump.
  - missed ordering = count desc then name; booked ordering = alphabetical.
  - HTML escaping of sub-venue names; dry-run and failure paths unchanged.
- No new integration/network surface.

## Out of scope

- Per-reason miss classification (unavailable vs lost-the-race) — would need fire-loop attempt
  tracking.
- Per-date annotations (e.g. `(all 7 dates)`); `×count` is sufficient for v1.
- Any change to what the bot books, the schedule source, or the DB schema.
