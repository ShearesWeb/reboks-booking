# Telegram Summary Priority Breakdown Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Render the Telegram summary grouped by priority tier, split into today's priority/training venues (priority < 10) vs backup (≥ 10), each line `P<n> <venue> — booked/wanted`, replacing the flat Booked/Missed sections.

**Architecture:** Summary-layer only. Task 1 adds the tier model + rendering in `summary.go` (pure, unit-tested with synthetic data) and removes the now-dead per-court section helpers. Task 2 threads real `(sub,date,hour)→priority` and `→venue` maps from the pre-fire shots into `run.go` and populates `Summary.Tiers`.

**Tech Stack:** Go 1.26, standard library.

## Global Constraints

- Go toolchain at `/usr/local/go/bin`; every `go` command needs `export PATH="$PATH:/usr/local/go/bin"` first.
- Work on branch `feat/summary-priority-breakdown` (already created; stacks on #28).
- Tests: `go test ./...` stays green; `go vet ./...` clean.
- Training/backup split threshold: **priority < 10 = today's priority venues; ≥ 10 = backup** (matches #28's bands). Swim (P20) stays in backup — accepted, no special-casing.
- Line format exactly: `• P<n> <venues joined by ", "> — <booked>/<wanted>`. Group titles: `🎯 Priority venues (today)` and `🔁 Backup`, each `title: <b>/<w>`.
- Catch-up section, dry-run path, zero-booked path, failure path: unchanged.
- Commit trailers on every commit:
  ```
  Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
  Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX
  ```

## File Structure

- `internal/booking/summary.go` — MODIFY: add `TierStat`, `Summary.Tiers`, `shortVenue`, `tierStats`, `writeTiers`/`writeTierGroup`, `trainingBandMax`; rewire `ComposeSummaryMessage`; delete `writeSection`, `sortAlpha`, `sortByCountDesc`, `countBySubVenue`.
- `internal/booking/summary_test.go` — MODIFY: remove 3 obsolete tests, rewrite `_success`/`_allBooked` for tiers, add `TestTierStats`.
- `internal/booking/run.go` — MODIFY: add `buildSlotMeta`; build the maps pre-fire; set `sum.Tiers` after `summarizeDesired`.

---

### Task 1: Tier model + rendering in summary.go

**Files:**
- Modify: `internal/booking/summary.go`
- Test: `internal/booking/summary_test.go`

**Interfaces:**
- Consumes: `slotKey{sub string; date string; hour int}`, `BookedSlot{SubVenue, Date string; Hour int}`, `escapeHTML`, `writeCatchup` (all existing in the package).
- Produces: `type TierStat struct{ Priority int; Venues []string; Booked int; Wanted int }`; `Summary.Tiers []TierStat`; `tierStats(desired map[slotKey]int, booked []BookedSlot, prioBySlot map[slotKey]int, venueBySlot map[slotKey]string, targetISO string) []TierStat`; `shortVenue(string) string`.

- [ ] **Step 1: Write failing tests**

In `internal/booking/summary_test.go`: (a) delete `TestComposeSummaryMessage_sectionCap`, `TestComposeSummaryMessage_missedOrderedByCountDesc`, and the body of `TestComposeSummaryMessage_success` and `TestComposeSummaryMessage_allBooked` (replaced below); (b) remove the now-unused `"fmt"` import; (c) add:

```go
func TestTierStats(t *testing.T) {
	desired := map[slotKey]int{
		{sub: "Outdoor Handball Court 1", date: "2026-09-28", hour: 19}: 1, // training P2
		{sub: "Outdoor Handball Court 1", date: "2026-09-28", hour: 20}: 1,
		{sub: "Swimming Lane 4", date: "2026-09-28", hour: 16}:          1, // backup P20
		{sub: "Tennis Court 9", date: "2026-09-27", hour: 19}:           1, // NOT target date
	}
	prio := map[slotKey]int{
		{sub: "Outdoor Handball Court 1", date: "2026-09-28", hour: 19}: 2,
		{sub: "Outdoor Handball Court 1", date: "2026-09-28", hour: 20}: 2,
		{sub: "Swimming Lane 4", date: "2026-09-28", hour: 16}:          20,
		{sub: "Tennis Court 9", date: "2026-09-27", hour: 19}:           14,
	}
	venue := map[slotKey]string{
		{sub: "Outdoor Handball Court 1", date: "2026-09-28", hour: 19}: "Kent Ridge - Outdoor Handball/Netball Courts",
		{sub: "Outdoor Handball Court 1", date: "2026-09-28", hour: 20}: "Kent Ridge - Outdoor Handball/Netball Courts",
		{sub: "Swimming Lane 4", date: "2026-09-28", hour: 16}:          "Kent Ridge - Indoor Olympic-size Swimming Pool",
		{sub: "Tennis Court 9", date: "2026-09-27", hour: 19}:           "Kent Ridge - Outdoor Tennis Courts",
	}
	booked := []BookedSlot{
		{SubVenue: "Outdoor Handball Court 1", Date: "2026-09-28", Hour: 19}, // P2 booked
		{SubVenue: "Tennis Court 9", Date: "2026-09-27", Hour: 19},           // off-target, excluded
	}
	tiers := tierStats(desired, booked, prio, venue, "2026-09-28")
	if len(tiers) != 2 {
		t.Fatalf("tiers = %d, want 2 (P2, P20; off-target excluded)", len(tiers))
	}
	if tiers[0].Priority != 2 || tiers[1].Priority != 20 {
		t.Fatalf("tiers not priority-sorted: %+v", tiers)
	}
	if tiers[0].Wanted != 2 || tiers[0].Booked != 1 {
		t.Fatalf("P2 = %d/%d, want 1/2", tiers[0].Booked, tiers[0].Wanted)
	}
	if len(tiers[0].Venues) != 1 || tiers[0].Venues[0] != "Outdoor Handball/Netball Courts" {
		t.Fatalf("P2 venue label wrong: %+v", tiers[0].Venues)
	}
	if tiers[1].Priority != 20 || tiers[1].Booked != 0 || tiers[1].Wanted != 1 {
		t.Fatalf("P20 swim = %+v, want 0/1", tiers[1])
	}
}

func TestComposeSummaryMessage_tiers(t *testing.T) {
	sum := &Summary{
		Target: "2026-09-28", Dates: 7, Total: 4,
		Booked: []BookedSlot{ // header count only
			{SubVenue: "Outdoor Handball Court 1", Date: "2026-09-28", Hour: 19},
			{SubVenue: "Outdoor Handball Court 1", Date: "2026-09-28", Hour: 20},
		},
		Tiers: []TierStat{
			{Priority: 2, Venues: []string{"Outdoor Handball/Netball Courts"}, Booked: 2, Wanted: 2},
			{Priority: 4, Venues: []string{"Outdoor Tennis Courts"}, Booked: 0, Wanted: 2},
			{Priority: 20, Venues: []string{"Indoor Olympic-size Swimming Pool"}, Booked: 0, Wanted: 6},
		},
	}
	msg := ComposeSummaryMessage(sum, nil)
	if !strings.Contains(msg, "2</b>/<b>4") {
		t.Fatalf("header should show 2/4: %q", msg)
	}
	if !strings.Contains(msg, "🎯 Priority venues (today): 2/4") {
		t.Fatalf("training subtotal wrong: %q", msg)
	}
	if !strings.Contains(msg, "• P2 Outdoor Handball/Netball Courts — 2/2") {
		t.Fatalf("P2 line wrong: %q", msg)
	}
	if !strings.Contains(msg, "• P4 Outdoor Tennis Courts — 0/2") {
		t.Fatalf("P4 missed-training line wrong: %q", msg)
	}
	// Swim (P20) must be under Backup, not Training.
	if !strings.Contains(msg, "🔁 Backup: 0/6") || !strings.Contains(msg, "• P20 Indoor Olympic-size Swimming Pool — 0/6") {
		t.Fatalf("swim must render under backup: %q", msg)
	}
	if strings.Index(msg, "🎯") > strings.Index(msg, "🔁") {
		t.Fatalf("training group must come before backup: %q", msg)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/booking/ -run 'TestTierStats|TestComposeSummaryMessage_tiers'`
Expected: FAIL — `undefined: tierStats` / `Summary.Tiers` / `TierStat`.

- [ ] **Step 3: Add the tier model + helpers in summary.go**

Add to `internal/booking/summary.go` (e.g. after `summarizeDesired`):
```go
// TierStat is one priority tier's booked/wanted tally for the target day, with
// the distinct venue name(s) that tier covers.
type TierStat struct {
	Priority int
	Venues   []string
	Booked   int
	Wanted   int
}

// trainingBandMax splits today's priority/training venues (priority < this, the
// front band from the per-day schedule) from backup venues (>=).
const trainingBandMax = 10

// shortVenue drops the campus prefix ("Kent Ridge - Outdoor Tennis Courts" ->
// "Outdoor Tennis Courts") for a compact summary label.
func shortVenue(v string) string {
	if i := strings.Index(v, " - "); i >= 0 {
		return v[i+3:]
	}
	return v
}

// tierStats groups the target-day result by priority: wanted from the desired
// (sub,date,hour)->facility map keys, booked from the target-day booked slots,
// with distinct venue labels per tier. prioBySlot / venueBySlot are the pre-fire
// snapshots keyed the same as desired. Sorted ascending by priority.
func tierStats(desired map[slotKey]int, booked []BookedSlot, prioBySlot map[slotKey]int, venueBySlot map[slotKey]string, targetISO string) []TierStat {
	type acc struct {
		booked, wanted int
		venues         map[string]bool
	}
	byPrio := map[int]*acc{}
	at := func(p int) *acc {
		if byPrio[p] == nil {
			byPrio[p] = &acc{venues: map[string]bool{}}
		}
		return byPrio[p]
	}
	for k := range desired {
		if k.date != targetISO {
			continue
		}
		a := at(prioBySlot[k])
		a.wanted++
		if v := venueBySlot[k]; v != "" {
			a.venues[shortVenue(v)] = true
		}
	}
	for _, b := range booked {
		if b.Date != targetISO {
			continue
		}
		at(prioBySlot[slotKey{sub: b.SubVenue, date: b.Date, hour: b.Hour}]).booked++
	}
	out := make([]TierStat, 0, len(byPrio))
	for p, a := range byPrio {
		venues := make([]string, 0, len(a.venues))
		for v := range a.venues {
			venues = append(venues, v)
		}
		sort.Strings(venues)
		out = append(out, TierStat{Priority: p, Venues: venues, Booked: a.booked, Wanted: a.wanted})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Priority < out[j].Priority })
	return out
}

// writeTiers renders the priority breakdown: today's priority venues (front
// band) then backup, each with a booked/wanted subtotal.
func writeTiers(sb *strings.Builder, tiers []TierStat) {
	var train, backup []TierStat
	for _, t := range tiers {
		if t.Priority < trainingBandMax {
			train = append(train, t)
		} else {
			backup = append(backup, t)
		}
	}
	writeTierGroup(sb, "🎯 Priority venues (today)", train)
	writeTierGroup(sb, "🔁 Backup", backup)
}

func writeTierGroup(sb *strings.Builder, title string, tiers []TierStat) {
	if len(tiers) == 0 {
		return
	}
	b, w := 0, 0
	for _, t := range tiers {
		b += t.Booked
		w += t.Wanted
	}
	fmt.Fprintf(sb, "\n%s: %d/%d\n", title, b, w)
	for _, t := range tiers {
		fmt.Fprintf(sb, "• P%d %s — %d/%d\n", t.Priority, escapeHTML(strings.Join(t.Venues, ", ")), t.Booked, t.Wanted)
	}
}
```

- [ ] **Step 4: Add the `Tiers` field and rewire `ComposeSummaryMessage`**

Add `Tiers []TierStat` to the `Summary` struct (after `Catchup`). Then replace the success-path body — from `sb.WriteString("\nBooked:\n")` through the `if len(sum.Missed) == 0 { … } else { … }` block — with a single `writeTiers(&sb, sum.Tiers)` call, so the success path reads:
```go
	var sb strings.Builder
	fmt.Fprintf(&sb, "✅ <b>REBOKS</b>: booked <b>%d</b>/<b>%d</b> for %s (today's release%s)\n",
		len(sum.Booked), sum.Total, sum.Target, preNote)
	writeTiers(&sb, sum.Tiers)
	writeCatchup(&sb, sum.Catchup)
	return strings.TrimRight(sb.String(), "\n")
```

- [ ] **Step 5: Delete the now-dead section helpers**

Delete `writeSection`, `sortAlpha`, `sortByCountDesc`, and `countBySubVenue` from `summary.go` (only the removed Booked/Missed sections used them). Keep `maxSectionLines` (still used by `writeCatchup`) and `escapeHTML`.

- [ ] **Step 6: Run tests to verify they pass**

Run: `export PATH="$PATH:/usr/local/go/bin" && go build ./internal/booking/ && go vet ./internal/booking/ && go test ./internal/booking/ -run 'Summary|TierStats|SummarizeDesired' -v 2>&1 | tail -25`
Expected: PASS (new tier tests + the kept `_failure`/`_dryRun`/`_zeroBooked`/`_catchupSection`/`_zeroBookedWithCatchup`/`TestSummarizeDesired`); no `undefined` or `declared and not used`.

- [ ] **Step 7: Commit**

```bash
git add internal/booking/summary.go internal/booking/summary_test.go
git commit -m "feat(summary): group Telegram summary by priority tier (training vs backup)

Replace the flat Booked/Missed sections with a priority breakdown: today's
priority venues (priority <10) vs backup (>=10), each line 'P<n> venue —
booked/wanted'. Adds TierStat + tierStats + shortVenue; removes the dead
per-court section helpers. Catch-up unchanged.

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX"
```

---

### Task 2: Thread priority/venue from shots into run.go

**Files:**
- Modify: `internal/booking/run.go`

**Interfaces:**
- Consumes: `shotsByISO map[string][]shot` where `shot.Group` has `Priority int` and `Venue string`, `shot.Wanted map[int]bool`; `slotKey`; `tierStats(...)` and `Summary.Tiers` from Task 1.
- Produces: `buildSlotMeta(shotsByISO map[string][]shot) (prioBySlot map[slotKey]int, venueBySlot map[slotKey]string)`.

- [ ] **Step 1: Add `buildSlotMeta`**

Add to `internal/booking/run.go` (near `buildSlotFacilityMap`):
```go
// buildSlotMeta snapshots each wanted (sub,date,hour)'s priority and venue from
// the pre-fire shots, for the summary's per-priority tier breakdown. Built at the
// same point as buildSlotFacilityMap — BEFORE firing, since fireShot consumes
// shot.Wanted.
func buildSlotMeta(shotsByISO map[string][]shot) (prioBySlot map[slotKey]int, venueBySlot map[slotKey]string) {
	prioBySlot = make(map[slotKey]int)
	venueBySlot = make(map[slotKey]string)
	for iso, shots := range shotsByISO {
		for _, sh := range shots {
			for h := range sh.Wanted {
				k := slotKey{sub: sh.Group.SubVenue, date: iso, hour: h}
				prioBySlot[k] = sh.Group.Priority
				venueBySlot[k] = sh.Group.Venue
			}
		}
	}
	return prioBySlot, venueBySlot
}
```

- [ ] **Step 2: Build the maps pre-fire**

Immediately after the existing `idBySlot, err := buildSlotFacilityMap(shotsByISO, facilityIDByVenueSub)` block (and its error check), add:
```go
	prioBySlot, venueBySlot := buildSlotMeta(shotsByISO)
```

- [ ] **Step 3: Populate `sum.Tiers` after `summarizeDesired`**

Directly after the line `sum.Total, sum.Booked, sum.Missed, sum.Catchup = summarizeDesired(idBySlot, allBooked, targetISO)`, add:
```go
	sum.Tiers = tierStats(idBySlot, allBooked, prioBySlot, venueBySlot, targetISO)
```

- [ ] **Step 4: Build, vet, full test suite**

Run: `export PATH="$PATH:/usr/local/go/bin" && go build ./... && go vet ./... && go test ./...`
Expected: build OK, vet clean (no "declared and not used" for `prioBySlot`/`venueBySlot` — both are referenced by the `tierStats` call), all packages `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/booking/run.go
git commit -m "feat(booking): populate summary priority tiers from pre-fire shots

buildSlotMeta snapshots each wanted slot's priority+venue (before fireShot
consumes shot.Wanted); Run passes them to tierStats so the Telegram summary
shows the training-vs-backup priority breakdown.

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX"
```

---

## Self-Review

- **Spec coverage:** priority-tier grouping → `tierStats` (T1); training/backup split at 10 → `writeTiers`/`trainingBandMax` (T1); `P<n> venue — b/w` line + subtotals → `writeTierGroup` (T1); replace flat Booked/Missed → Step 4/5 (T1); swim-in-backup → `TestComposeSummaryMessage_tiers` (T1); thread priority+venue via `buildSlotMeta` → T2; catch-up/dry-run/zero-booked unchanged → those paths untouched; single source of truth (derive from priorities) → `buildSlotMeta` reads `shot.Group.Priority`. Covered.
- **Placeholder scan:** none — all code and tests are concrete.
- **Type consistency:** `TierStat{Priority, Venues, Booked, Wanted}`, `tierStats(desired, booked, prioBySlot, venueBySlot, targetISO)`, `Summary.Tiers`, `buildSlotMeta(shotsByISO) (map[slotKey]int, map[slotKey]string)`, `shortVenue`, `trainingBandMax`, `writeTiers`/`writeTierGroup` are consistent across both tasks. `slotKey` fields (`sub`,`date`,`hour`) and `BookedSlot` fields (`SubVenue`,`Date`,`Hour`) match existing code. `"fmt"` import removed from the test file when `_sectionCap` (its only user) is deleted.
