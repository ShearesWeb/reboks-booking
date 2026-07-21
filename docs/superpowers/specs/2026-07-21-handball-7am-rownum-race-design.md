# Handball 7am Mis-Booking — Root Cause & Fix Design

**Date:** 2026-07-21
**Status:** Fix implemented; live 9am confirmation pending.

## Symptom

On two consecutive Tuesday runs the scheduled book failed:

```
2026-07-14  ❌ bookingRowsFromCart: no facility id for "Outdoor Handball Court 2" 2026-09-14 hour 7
2026-07-21  ❌ bookingRowsFromCart: no facility id for "Outdoor Handball Court 1" 2026-09-21 hour 7
```

The account shows the bot actually **booked** those slots (checkout commits before the
crash), under the after-hours activity, at the wrong time:

| Booking ID | Court | Date | Activity | Timeslot |
|---|---|---|---|---|
| 1684371/2 | Handball Court 2 | 2026-09-14 | `Handball (Halls/RCs) - After Hours (Start 9.30pm)` | **07:00–09:00** |
| 1685541/2 | Handball Court 2 | 2026-09-15 | `…After Hours` | 21:00–23:00 (correct) |

So the intended 9–11pm slots *were* booked, **and** extra unwanted **7–9am** slots were
booked on top — the club never requested 7am.

## Evidence & deductions

1. **Not a stray human cart item.** Each failure's date = run-day + 62 (the target date
   that opened that morning) and moves weekly. A leftover/foreign row would keep its
   original date. → the bot creates the 7am row itself, fresh each run.
2. **Weekly, data-driven, not a regression.** Same weekday, one week apart, zero code
   changes between. Trigger is state that recurs weekly (Tuesday runs → Monday targets).
3. **Checkout precedes the crash** (`finalize`: `GetCart → Checkout → bookingRowsFromCart`).
   The "failure" is only the DB-record step; REBOKS bookings already committed.
4. **The bot's searches are single-date.** A `--no-db` dry-run (see below) shows every
   `fire-diag` line as `parsed N rows across 1 date(s)` with single-date `params`
   (`…|2026-09-21|2026-09-21|…`). This **refuted** an earlier "server returns the whole
   62-day window" theory (that was a browser-only artifact of an empty-subvenue search).
5. **The after-hours activity uniquely exposes 7am/8am rows** (block-book search shows
   `9pm, 10pm, 7am, 8am` per court/date), so a mis-indexed row can land on a *real,
   bookable* morning slot instead of erroring.

## Root cause: positional row-number race (TOCTOU)

Add-to-cart identifies slots **by row number** (`result="1|2"` = the 1st/2nd rows), and
the server resolves those numbers against a **live result set** — not a snapshot of what
the bot parsed. At the 9am rush, availability changes between the bot's search and the
add-to-cart resolution:

1. Bot searches after-hours the instant the date opens → sees `No1=9pm, No2=10pm, …`,
   selects the 9pm/10pm rows, posts `result="1|2"`.
2. Before add-to-cart resolves, the 9pm/10pm rows get taken (rush contention and/or the
   bot's own concurrent waves clobbering the session's "current search").
3. The list is re-indexed; positions 1,2 are now the 7am/8am rows.
4. Server books positions 1,2 → **7am/8am**. Only the after-hours activity has those
   rows, so the shifted index lands on a real slot rather than failing.

This explains all the evidence: single-date searches ✓, 9am-only ✓ (needs live
contention — a 3pm dry-run can't reproduce it), handball/after-hours specific ✓, weekly
variability ✓.

### Ruled out
- **Foreign human cart item** (the original `de8f5e8` hypothesis) — dates track the target, so it's bot-generated.
- **Whole-62-day-window search / List A ≠ List B via date range** — dry-run proves searches are single-date.
- **Display ≠ storage (after-hours 9:30pm stored as 07:00)** — the intended 21:00/22:00 rows are *also* booked, so the 07:00 rows are genuinely extra, not a re-encoding.

## Fix: verify-and-prune the cart before checkout

Stop trusting position at the one place it's committed. In `finalize`, before checkout,
prune every cart item not in this run's intended `(sub, date, hour)` set:

- `reboks.Client.PruneCartExcept(keep func(model.CartItem) bool) (int, error)` — parses
  each cart row's slot details **and** its delete handle from the same
  `<a class="deleteFacility" … data-options=…>` element (a new `cartRowRe`), and deletes
  every row where `keep` is false (re-fetching `/cart` for a fresh csrf per delete, like
  `ClearCart`).
- `booking.intendedCartItem(it, idBySlot)` — `keep` predicate: hour parses on the grid and
  `(sub,date,hour) ∈ idBySlot`.
- `finalize` calls it before `Checkout`, logging the prune count.

This removes the phantom 7am booking **and** the crash (the pruned item never reaches
`bookingRowsFromCart`). The `de8f5e8` skip stays as a last-line recording guard for any
truly undeletable foreign row.

### Does it slow the book? No.
Pruning runs after all shots fire, in `finalize`, off the competitive hot path. It's an
in-memory map lookup per cart item (the cart is already fetched); it only makes a network
call to delete in the rare mismatch case, after the 9am race is over. The time-critical
search/add-to-cart window is untouched.

## Supporting changes

- **Fire instrumentation** (`fireGroup`): `fire-diag` logs, per search, `parsed N rows
  across M dates`, the in-window rows posted, and the `result`/`params` tokens — for
  EVERY search (even booked-out ones). `finalize` dumps the pre-checkout cart. Together
  they catch the race red-handed on a live run: `post No=1,2 = 9pm/10pm` vs
  `pre-checkout cart item: … 07:00:00`.
- **`--no-db` flag** (`book --dry-run --no-db`): skips the prod-only Supabase connection
  and sources the facility gate from the local catalog (`syntheticFacilityIDs`), so the
  diagnostics can be reproduced anywhere without DB access. `booking.Run` keys the
  DB-sourced steps on `store == nil`.

## Confirmation plan
The next real 9am run (with the instrumentation) should show a `fire-diag` posting the
9pm/10pm rows while the `pre-checkout cart` (pre-prune) holds a 07:00 handball item that
`prune` then removes — the definitive TOCTOU capture, and proof the fix suppresses the
mis-booking.

## Open items
- Consider clearing the stray 7am handball bookings already made for 2026-09-14 / 09-21.
- The `de8f5e8` crash-guard and this prune together make the record path robust; both retained.
