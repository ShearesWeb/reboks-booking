# Schedule & Priority Rewrite (Sub-project A) — Design

**Date:** 2026-07-29
**Status:** Design — pending review → plan → implement.
**Scope:** Config (7 weekday CSVs) + one 1-line remark string. Sub-project B (consecutive-pair booking logic) is a SEPARATE spec.

## Why

The bot books every sport **every day** as a backup-day strategy: if we can't get a venue on the real training day, a slot elsewhere in the week still lets the CCA train. So the schedule is not "what trains today" — it's "everything, every day," and **priority** decides fire order. Under the new concurrency cap, fire order directly decides which contested slots we win, so priority must reflect **which sport actually trains that day** (its slots matter most) with a clash-order tiebreaker.

Source of truth for training days/times: `Training Venue Bookings_External.xlsx`, sheet `Sheet6` (decoded below).

## Training timetable (decoded)

| CCA | Training days | Venue | Start hours |
|---|---|---|---|
| Basketball | Mon 7–9pm; Wed+Fri 9–11pm | Basketball 22/23 (+USC Hall Wed) | 19,20 / 21,22 |
| Handball | Mon+Wed+Fri 7–9pm; Mon+Thu 9–11pm | Handball 1/2 | 19,20 / 21,22 |
| Touch Rugby | Tue+Fri 9–11pm | MP Field 2/3 | 21,22 |
| Tennis | Mon+Wed 7–9pm | Tennis 1–4 | 19,20 |
| Football | Tue+Wed+Thu 9–11pm | Stadium Field 1 | 21,22 |
| Ultimate Frisbee | Mon+Wed+Fri 9–11pm | Stadium Field 1 | 21,22 |
| Softball | Fri 5–7pm; Sat 9am–12pm | MP Field 2/3 | Fri 17,18 / Sat 9,10,11 |
| Squash | Mon+Thu 5–7pm | Squash 1–4 | 17,18 |
| Swimming | Mon+Wed 4–6pm | Swim lanes | 16,17 |
| Badminton | — (no training; backup) | MPSH 5 courts 3–6 | 16–22 (4–11pm) |
| Table Tennis | Mon+Wed 7–11pm (owner add) | MPSH 1 tables | 19,20,21,22 |

## Already correct (no change needed)

Verified against the current CSVs:
- **Badminton** already `16 17 18 19 20` + `21 22` = 4–11pm, every day.
- **Squash** already `17 18` = 5–7pm.
- **Table tennis** already Mon+Wed, `19 20` (daytime) + `21 22` (after-hours) = consecutive 7–11pm.
- **Softball slots** already requested: the MP Fields daytime row books `09 10 11 17 18 19 20` every day, so Sat 9–12 (09,10,11) and Fri 5–7 (17,18) are already in the request set — they just need priority.

So this change is: **(1) per-day priority reshuffle, (2) Saturday softball priority, (3) remark string.** Hours stay as-is.

## Priority model

The CSV loader sorts rows by `(Priority, SubVenue, activity)` — within one priority number the order is alphabetical, NOT clash order. Under the concurrency cap fire order decides wins, so **each clash rank gets its own priority number** (not a shared tier), so handball fires before basketball before tennis, etc.

**Fixed clash rank** (lower = fires first):

| Band | Priority | Venues |
|---|---|---|
| Training evening (that day) | 0–5 | Stadium F1 = 0, MP Fields = 1, Handball = 2, Basketball 22/23 = 3, Tennis 1–4 = 4, Squash 1–4 = 5 |
| Backup evening (not training that day) | 10–15 | same venues, rank + 10 |
| Uncontested / pure backup | 20–25 | Swim = 20, Badminton = 21, Table Tennis = 22, Floorball = 23, USC Hall (non-Wed) = 24, UTSH2 = 25 |

Rules applied to every day:
- A venue **training that day** takes its front-band rank (0–5). The **same venue on a day it doesn't train** takes backup band (10–15).
- **Extra courts** beyond the training courts are always backup: Basketball 24/25 = 13, Tennis 5–13 = 14.
- **Swim** is fixed at 20 even on its Mon/Wed training days ("swimming down" — it's 4–6pm, uncontested, so we still win it firing late).
- **Handball** rides at 2 (above basketball) whenever it trains ("handball up").
- **USC Hall** rises to 3 (basketball's rank) on **Wed only** (basketball's alt venue); every other day it's 24.
- **UTSH2** whole hall is fixed at 25 (lowest, "after swim").
- **Stadium F1** is 0 on Mon–Fri (football/frisbee train every weekday); 10 (backup) on Sat/Sun.
- **Saturday**: softball forces MP Fields to **0** (top). Everything else is backup.

Priority-number gaps (e.g. 5 → 10) are intentional and harmless — priority is only a numeric sort key.

## Per-day priority tables

Only the priority column changes; venue/sub/activity/hours are the existing rows.

**Monday** (train: Handball 7–9 & 9–11, Basketball 7–9, Tennis 7–9, Squash 5–7, Swim 4–6, Frisbee→Stadium 9–11):
```
0   Stadium F1
2   Handball 1/2
3   Basketball 22/23
4   Tennis 1–4
5   Squash 1–4
11  MP Fields 2/3 (no field training Mon)
13  Basketball 24/25      14  Tennis 5–13
20  Swim   21  Badminton   22  Table Tennis 8–10   23  Floorball   24  USC Hall   25  UTSH2
```

**Tuesday** (train: Touch Rugby→MP Fields 9–11, Football→Stadium 9–11):
```
0   Stadium F1
1   MP Fields 2/3
12  Handball 1/2   13  Basketball 22–25   14  Tennis 1–13   15  Squash 1–4
20  Swim   21  Badminton   23  Floorball   24  USC Hall   25  UTSH2
```

**Wednesday** (train: Basketball 9–11 + USC Hall, Handball 7–9, Tennis 7–9, Swim 4–6, Football+Frisbee→Stadium 9–11, TT):
```
0   Stadium F1
2   Handball 1/2
3   Basketball 22/23     3   USC Hall (basketball alt, Wed only)
4   Tennis 1–4
11  MP Fields 2/3   13  Basketball 24/25   14  Tennis 5–13   15  Squash 1–4
20  Swim   21  Badminton   22  Table Tennis 8–10   23  Floorball   25  UTSH2
```

**Thursday** (train: Handball 9–11, Football→Stadium 9–11, Squash 5–7):
```
0   Stadium F1
2   Handball 1/2
5   Squash 1–4
11  MP Fields 2/3   13  Basketball 22–25   14  Tennis 1–13
20  Swim   21  Badminton   23  Floorball   24  USC Hall   25  UTSH2
```

**Friday** (train: Basketball 9–11, Handball 7–9, Touch Rugby→MP Fields 9–11, Softball→MP Fields 5–7, Frisbee→Stadium 9–11):
```
0   Stadium F1
1   MP Fields 2/3
2   Handball 1/2
3   Basketball 22/23
13  Basketball 24/25   14  Tennis 1–13   15  Squash 1–4
20  Swim   21  Badminton   23  Floorball   24  USC Hall   25  UTSH2
```

**Saturday** (train: Softball→MP Fields 9am–12pm — TOP priority):
```
0   MP Fields 2/3 (softball)
10  Stadium F1   12  Handball 1/2   13  Basketball 22–25   14  Tennis 1–13   15  Squash 1–4
20  Swim   21  Badminton   23  Floorball   24  USC Hall   25  UTSH2
```

**Sunday** (no training — everything backup):
```
10  Stadium F1   11  MP Fields 2/3   12  Handball 1/2   13  Basketball 22–25   14  Tennis 1–13   15  Squash 1–4
20  Swim   21  Badminton   23  Floorball   24  USC Hall   25  UTSH2
```

Note: on Saturday the whole MP Fields daytime row (which includes the 09,10,11 softball hours plus the 17–20 evening backup) sits at priority 0 — the softball morning slots are the reason, the evening slots ride along as a harmless bonus.

## Remark string

`internal/booking/run.go` — change `remark := "booking"` to `remark := "Sheares Hall Trainings"`. This is the REBOKS booking "reason" shown on the confirmation. One line; update its one covering test assertion if present.

## Testing

- **Schedule-resolves test** (in-package, temporary or kept): load all 7 CSVs through `LoadWeekdaySchedules` + look up every row against the catalog index — 0 unresolved (guards against a typo'd venue/activity string silently booking nothing). This is the existing validation pattern used when MPSH rows were added.
- **Priority spot-checks:** assert, per representative day, that the training venue sorts ahead of its backup form — e.g. Monday Handball (2) < Monday MP Fields (11); Wednesday USC Hall (3) < Thursday USC Hall (24); Saturday MP Fields (0) is the minimum.
- **Remark test:** the finalize/checkout path passes `"Sheares Hall Trainings"`.
- `go build`, `go vet`, `go test ./...` green.

## Risks

- **Wrong training-day mapping** → a venue mis-prioritised on a day. Mitigation: the decoded timetable table above is the reviewable source; spot-check tests assert the key orderings.
- **Byte-exact strings** — a mistyped venue/activity silently books nothing. Mitigation: the schedule-resolves test catches every unresolved row before deploy.
- **Priority-only change is low-risk** — no code path changes except the remark literal; hours and venues are unchanged.

## Out of scope (Sub-project B)

Consecutive-pair booking ("2 adjacent 1-hr sessions, prefer pairs, singles fallback") is a booking-algorithm change to `fireGroup`/`inWindowRows`, specced separately.
