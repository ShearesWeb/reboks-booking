# Telegram Summary — Priority / Training-vs-Backup Breakdown

**Date:** 2026-07-30
**Status:** Design — pending review → plan → implement.
**Scope:** `internal/booking/summary.go` + `internal/booking/run.go` (thread priority/venue into the summary). Summary-layer only; no fire-path change. Stacks on the per-day-priority work (PR #28).

## Why

Every sport is booked every day (backup-day strategy), so a flat "31/140 booked" hides the thing that matters: **did today's actual training venues get secured, or did we only get backup slots?** The per-day priorities (#28) already encode this — each sport has its own priority, the front band (0–5) is *today's* training venues, the rest is backup. The summary should surface that split so a glance answers "did the trainings that matter today succeed?"

## What it shows

Group the target-day result **by priority tier**, split into **today's priority/training venues** (priority < 10) and **backup** (priority ≥ 10), each line tagged with its priority number and venue.

```
✅ REBOKS 2026-09-30 — booked 31/140

🎯 Priority venues (today): 8/22
• P0 Stadium — 0/2
• P2 Outdoor Handball/Netball Courts — 4/4
• P3 Outdoor Basketball Courts — 4/4
• P4 Outdoor Tennis Courts — 0/8
• P5 Squash Courts — 0/8

🔁 Backup: 23/118
• P13 Outdoor Basketball Courts — 4/4
• P14 Outdoor Tennis Courts — 5/26
• P20 Indoor Olympic-size Swimming Pool — 3/6
• P21 Multi-purpose Sports Hall 5 — 8/40
• P22 Multi-purpose Sports Hall 1 — 3/20
• P23 / P24 / P25 …

🎁 Catch-up — … (unchanged, if any)
```

- One line per priority tier: `P<n> <venue(s)> — booked/wanted`. Venue is the tier's venue name (a tier usually maps to one venue; Wed P3 spans Basketball + USC Hall, so list both).
- Two groups with subtotals: **🎯 Priority venues (today)** = tiers with priority < 10; **🔁 Backup** = priority ≥ 10.
- This **replaces** the current flat `Booked:` / `Missed:` per-court sections (the tier view is strictly more informative — "P4 Tennis 0/8" says tennis training failed without listing 8 courts). **Catch-up section is unchanged.**

### Swim caveat (decided: accept the band)
Swimming trains Mon/Wed but is deliberately demoted to P20 ("swim down"), so it appears under **Backup**, not Training. This is accepted — the front band reflects what we *prioritize*, and swim was intentionally deprioritized. No special-casing.

### Zero-booked / dry-run paths
Unchanged (compact warning / dry-run line + catch-up). The tier breakdown renders on the success path (≥1 booking). Keeps scope tight.

## Data flow

`Priority` and `Venue` live on `bookingGroup` but don't reach the summary today (`BookedSlot` is only {SubVenue, Date, Hour}). Thread them in:

1. **`buildSlotMeta(shotsByISO) (prioBySlot map[slotKey]int, venueBySlot map[slotKey]string)`** — new helper in `run.go`, built from the same post-collation shots that feed `buildSlotFacilityMap` (each shot carries `Group.Priority` and `Group.Venue`; key each wanted `(sub, iso, hour)`). Leaves `buildSlotFacilityMap` (with its fail-fast ambiguity check) untouched.
2. **`TierStat` struct** (summary.go): `{Priority int; Venues []string; Booked int; Wanted int}`.
3. **`tierStats(desired map[slotKey]int, booked []BookedSlot, prioBySlot map[slotKey]int, venueBySlot map[slotKey]string, targetISO string) []TierStat`** — aggregates target-day wanted (from `desired` keys on the target date) and booked (from `booked` on the target date) per priority, collecting distinct venue labels, sorted by priority.
4. `Summary` gains `Tiers []TierStat`; `run.go` populates it after `summarizeDesired`.
5. `ComposeSummaryMessage` renders `Tiers` (split at priority 10) in place of the flat Booked/Missed sections.

Everything derives from the schedule's priorities — single source of truth, no separate timetable in code.

### Venue label
`shortVenue(v)` strips the campus prefix up to and including `" - "` (e.g. `"Kent Ridge - Outdoor Tennis Courts"` → `"Outdoor Tennis Courts"`). Tiers are keyed by priority, so USC vs UTown "Sports Hall" collisions don't merge (different priorities = different lines).

## Testing

- **`tierStats` unit test:** a synthetic desired map + booked slots across two priorities (one training <10, one backup ≥10) on the target date → assert per-tier booked/wanted, venue collection, priority sort, and that non-target-date slots are excluded.
- **`ComposeSummaryMessage` test:** a Summary with training + backup tiers → assert the 🎯 and 🔁 sections, the `P<n> venue — b/w` line format, subtotals, and that a fully-missed training tier (0/8) is shown.
- **Swim-in-backup test:** a P20 swim tier renders under Backup, not Training.
- Existing summary tests updated for the new rendering (flat Booked/Missed sections removed); dry-run / zero-booked / catch-up tests still pass.
- `go build`, `go vet`, `go test ./...` green.

## Risks

- **Message length** — tiers are ~12–15 lines max (one per priority tier), comparable to today's per-court lists; fine for Telegram.
- **Tier spanning venues** (Wed P3 = Basketball + USC Hall) — handled by listing distinct venues per tier.
- **Coupling to #28's band scheme** — the <10 / ≥10 split assumes #28's priority bands; this branch stacks on #28. If priorities were flat (pre-#28), everything would land in one group — acceptable and non-breaking.

## Out of scope

Speed (cold-TLS early-search cost + ~2s captcha) — the next sub-project, kept separate for clean measurement.
