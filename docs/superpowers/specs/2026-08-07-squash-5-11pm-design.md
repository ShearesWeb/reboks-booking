# Squash schedule update — 5–11pm, Mon/Wed/Thu, courts 1&2 prioritized

**Date:** 2026-08-07
**Status:** Design — pending review → implement. Config only (CSVs + `scripts/gen_schedules.py`).

## Why

The squash captains updated their training: **5–11pm** (was 5–7pm), and **Mon/Wed/Thu** (was Mon/Thu — Wednesday added). They now train together on **courts 1 & 2**, using courts 3 & 4 less often — so courts 1 & 2 should be grabbed at higher priority.

## Change

### Hours — 5–11pm on all 4 courts, every day (backup-day strategy)
Squash has two REBOKS activities on every court (verified in the catalog): `Squash Court 1-4 (Halls/RCs)` (daytime) and `Squash (Halls/RCs) - After Hours (Start 9.30pm)`. Request the full 5–11pm split across them:
- Daytime `Squash Court 1-4 (Halls/RCs)`: `17:00 18:00 19:00 20:00`
- After-hours `Squash (Halls/RCs) - After Hours (Start 9.30pm)`: `21:00 22:00`

The bot only books hours the search actually returns (`inWindowRows`), so if the daytime activity doesn't offer 7–9pm (a possible gap), those slots skip harmlessly — we take whatever REBOKS offers (owner's call). This grows squash from 4 rows/day → **8 rows/day** (4 courts × 2 activities) in all 7 weekday CSVs.

### Priority — courts 1 & 2 ahead of 3 & 4 (mirrors basketball/tennis main-vs-backup)
In `scripts/gen_schedules.py`:
- Split the `squash` group into `squash_main` (Squash Court 1, 2) and `squash_backup` (Squash Court 3, 4).
- `TRAIN['squash_main'] = {monday, wednesday, thursday}` (Wed added).
- `FRONT['squash_main'] = 5` (unchanged clash rank; backup band auto-derives to 15).
- `LOW['squash_backup'] = 15` (courts 3 & 4 always at backup priority — still booked, just later).

Net per-court priority: courts **1,2** = **5** on Mon/Wed/Thu (front band), 15 otherwise; courts **3,4** = **15** every day.

## Implementation

1. Edit `scripts/gen_schedules.py`: the `squash` → `squash_main`/`squash_backup` split in `group_of`, the `TRAIN`/`FRONT`/`LOW` entries.
2. Rewrite the squash rows in all 7 `config/schedules/*.csv`: the 8 rows (4 courts × {daytime 17–20, after-hours 21,22}). Any placeholder priority — the generator overwrites it.
3. Run `python3 scripts/gen_schedules.py` to set priorities + sort.
4. Update `internal/booking/schedule_priority_test.go` squash spot-checks (Mon court 1 = 5, Mon court 3 = 15; add a Wed court-1 = 5 check).

## Testing

- `TestScheduleRowsResolveAgainstCatalog` — every row (incl. the new after-hours squash activity string, byte-exact) resolves against the catalog; 0 unresolved.
- `TestSchedulePrioritiesFollowTimetable` — squash court 1 (main) < court 3 (backup) on a training day; Wed squash court 1 = 5.
- `book --dry-run --no-db` — confirm the 8 squash rows fire on Mon/Wed/Thu with courts 1,2 ahead of 3,4, and hours 17–22 requested.
- `go build`, `go vet`, `go test ./...` green.

## Out of scope

No change to other sports, the priority model, or the generator's structure beyond the squash split.
