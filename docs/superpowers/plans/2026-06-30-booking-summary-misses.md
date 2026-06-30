# Booking Summary — Booked + Missed Slots — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the Telegram booking summary report `booked/total` and a per-court list of the scheduled slots the bot **missed**, not just what it booked.

**Architecture:** A pure helper `summarizeScheduled` (in `internal/booking/summary.go`) computes the desired `(court, date, hour)` set from the schedule groups × the date window and subtracts the booked set to get `Total` + `Missed`. `Run` calls it after checkout and stores the result on `Summary`; `ComposeSummaryMessage` renders Booked + Missed sections. No fire-loop, network, or DB changes.

**Tech Stack:** Go 1.26, package `internal/booking`, standard library only (`fmt`, `sort`, `strings`, `time`). Telegram messages use `parse_mode=HTML`.

## Global Constraints

- Language: Go 1.26. Use tabs (gofmt). `go` may be at `/usr/local/go/bin` — `export PATH="$PATH:/usr/local/go/bin"` if not found.
- Module path: `github.com/ShearesWeb/reboks-booking`. Run commands from the repo root.
- All dynamic text in summary messages is HTML-escaped via the existing `escapeHTML` (`parse_mode=HTML`).
- Spec: `docs/superpowers/specs/2026-06-30-booking-summary-misses-design.md`.
- Definition (locked): **missed** = each scheduled `(sub_venue, date, hour)` (wishlist groups × the 7 window dates × each group's hours) that is **not** in `sum.Booked`. **Total** = size of that scheduled set. Invariant: booked ⊆ scheduled, so `len(Booked)+len(Missed)==Total`.
- Date keys use ISO layout `"2006-01-02"` to match `BookedSlot.Date`.

---

## Task 1: `summarizeScheduled` helper + `Summary` fields

**Files:**
- Modify: `internal/booking/summary.go` (add `time` import, `Total`/`Missed` fields, `slotKey` type, `summarizeScheduled`)
- Test: `internal/booking/summary_test.go`

**Interfaces:**
- Consumes: `bookingGroup` (`internal/booking/group.go`: has `SubVenue string`, `Hours map[int]bool`), `BookedSlot` (`summary.go`: `SubVenue string`, `Date string`, `Hour int`).
- Produces:
  - `Summary.Total int`, `Summary.Missed []BookedSlot`
  - `func summarizeScheduled(groups []bookingGroup, window []time.Time, booked []BookedSlot) (total int, missed []BookedSlot)`
  - `type slotKey struct { sub string; date string; hour int }`

- [ ] **Step 1: Write the failing tests** — append to `internal/booking/summary_test.go`. First add `"time"` to that file's import block (it currently imports only `errors`, `strings`, `testing`):

```go
import (
	"errors"
	"strings"
	"testing"
	"time"
)
```

Then append:

```go
func TestSummarizeScheduled_subtractsBookedFromScheduled(t *testing.T) {
	loc := time.UTC
	window := []time.Time{
		time.Date(2026, 8, 28, 0, 0, 0, 0, loc),
		time.Date(2026, 8, 29, 0, 0, 0, 0, loc),
	}
	groups := []bookingGroup{
		{SubVenue: "Tennis 1", Hours: map[int]bool{19: true, 20: true}},
		{SubVenue: "Basketball 22", Hours: map[int]bool{9: true}},
	}
	// desired = Tennis1@{19,20}×2 dates (4) + Basketball22@9×2 dates (2) = 6
	booked := []BookedSlot{
		{SubVenue: "Tennis 1", Date: "2026-08-28", Hour: 19},
		{SubVenue: "Tennis 1", Date: "2026-08-29", Hour: 19},
		{SubVenue: "Tennis 1", Date: "2026-08-28", Hour: 20},
	}
	total, missed := summarizeScheduled(groups, window, booked)
	if total != 6 {
		t.Fatalf("total = %d, want 6", total)
	}
	if len(missed) != 3 {
		t.Fatalf("missed = %d, want 3", len(missed))
	}
	// booked ⊆ scheduled invariant
	if len(booked)+len(missed) != total {
		t.Fatalf("booked(%d)+missed(%d) != total(%d)", len(booked), len(missed), total)
	}
	got := map[slotKey]bool{}
	for _, m := range missed {
		got[slotKey{m.SubVenue, m.Date, m.Hour}] = true
	}
	for _, want := range []slotKey{
		{"Tennis 1", "2026-08-29", 20},
		{"Basketball 22", "2026-08-28", 9},
		{"Basketball 22", "2026-08-29", 9},
	} {
		if !got[want] {
			t.Errorf("missing expected miss %+v", want)
		}
	}
}

func TestSummarizeScheduled_courtSplitAcrossActivities(t *testing.T) {
	window := []time.Time{time.Date(2026, 8, 29, 0, 0, 0, 0, time.UTC)}
	// Same sub-venue, two activities, different hours — both hours must count.
	groups := []bookingGroup{
		{SubVenue: "Stadium Field 1", ReboksActivity: "Daytime", Hours: map[int]bool{9: true}},
		{SubVenue: "Stadium Field 1", ReboksActivity: "After Hours", Hours: map[int]bool{21: true}},
	}
	total, missed := summarizeScheduled(groups, window, nil)
	if total != 2 {
		t.Fatalf("total = %d, want 2", total)
	}
	if len(missed) != 2 {
		t.Fatalf("missed = %d, want 2 (nothing booked)", len(missed))
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/booking/ -run TestSummarizeScheduled -v`
Expected: FAIL — `undefined: summarizeScheduled` (and `slotKey`).

- [ ] **Step 3: Implement** — in `internal/booking/summary.go`:

(a) Add `"time"` to the import block:
```go
import (
	"fmt"
	"sort"
	"strings"
	"time"
)
```

(b) Add the two fields to `Summary` (after `Booked []BookedSlot`):
```go
	Total  int          // denominator: |scheduled| (court-hour-dates across the window)
	Missed []BookedSlot // scheduled − booked
```

(c) Add the helper + key type at the end of the file:
```go
// slotKey identifies one scheduled court-hour on one date. date is ISO
// "2006-01-02" to match BookedSlot.Date.
type slotKey struct {
	sub  string
	date string
	hour int
}

// summarizeScheduled enumerates the desired (sub_venue, date, hour) set from the
// schedule groups across the window and returns the total count and the slots
// that were scheduled but not booked. Pure + deterministic (the missed slice
// order is unspecified; callers aggregate it).
func summarizeScheduled(groups []bookingGroup, window []time.Time, booked []BookedSlot) (total int, missed []BookedSlot) {
	desired := make(map[slotKey]bool)
	for _, g := range groups {
		for _, d := range window {
			iso := d.Format("2006-01-02")
			for h := range g.Hours {
				desired[slotKey{sub: g.SubVenue, date: iso, hour: h}] = true
			}
		}
	}
	total = len(desired)

	bookedKeys := make(map[slotKey]bool, len(booked))
	for _, b := range booked {
		bookedKeys[slotKey{sub: b.SubVenue, date: b.Date, hour: b.Hour}] = true
	}
	for k := range desired {
		if !bookedKeys[k] {
			missed = append(missed, BookedSlot{SubVenue: k.sub, Date: k.date, Hour: k.hour})
		}
	}
	return total, missed
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/booking/ -run TestSummarizeScheduled -v`
Expected: PASS (both). Then `go build ./...` — clean.

- [ ] **Step 5: Commit**

```bash
git add internal/booking/summary.go internal/booking/summary_test.go
git commit -m "feat(booking): summarizeScheduled — desired set minus booked = misses"
```

---

## Task 2: Render Booked + Missed sections in `ComposeSummaryMessage`

**Files:**
- Modify: `internal/booking/summary.go` (`ComposeSummaryMessage` + new section helpers)
- Test: `internal/booking/summary_test.go` (update `_success` / `_zeroBooked`, add new tests)

**Interfaces:**
- Consumes: `Summary.Total`, `Summary.Missed`, `Summary.Booked`, `escapeHTML` (existing).
- Produces: updated `ComposeSummaryMessage`; helpers `countBySubVenue`, `writeSection`, `sortAlpha`, `sortByCountDesc`; const `maxSectionLines`.

- [ ] **Step 1: Update the two existing tests and add the new ones** in `internal/booking/summary_test.go`.

Replace `TestComposeSummaryMessage_zeroBooked` and `TestComposeSummaryMessage_success` with:

```go
func TestComposeSummaryMessage_zeroBooked(t *testing.T) {
	msg := ComposeSummaryMessage(&Summary{Target: "2026-08-25", Dates: 7, Total: 644}, nil)
	if !strings.Contains(msg, "0</b>/<b>644") {
		t.Fatalf("zero-booked should show 0/644: %q", msg)
	}
	if strings.Contains(msg, "Missed (") {
		t.Fatalf("zero-booked must not list misses: %q", msg)
	}
}

func TestComposeSummaryMessage_success(t *testing.T) {
	sum := &Summary{
		Target: "2026-08-25",
		Dates:  7,
		Total:  5,
		Booked: []BookedSlot{
			{SubVenue: "Tennis Court 3", Date: "2026-08-19", Hour: 19},
			{SubVenue: "Tennis Court 3", Date: "2026-08-19", Hour: 20},
			{SubVenue: "Whole USC Sport Halls", Date: "2026-08-25", Hour: 21},
		},
		Missed: []BookedSlot{
			{SubVenue: "Basketball 22", Date: "2026-08-25", Hour: 9},
			{SubVenue: "Tennis Court 3", Date: "2026-08-20", Hour: 19},
		},
	}
	msg := ComposeSummaryMessage(sum, nil)
	if !strings.Contains(msg, "3</b>/<b>5") {
		t.Fatalf("header should show 3/5: %q", msg)
	}
	if !strings.Contains(msg, "Booked:") || !strings.Contains(msg, "Missed (2)") {
		t.Fatalf("missing sections: %q", msg)
	}
	// Tennis Court 3: booked ×2 (alpha section) and missed ×1 — appears in BOTH.
	if !strings.Contains(msg, "Tennis Court 3 ×2") {
		t.Fatalf("booked aggregation wrong: %q", msg)
	}
	if !strings.Contains(msg, "Basketball 22 ×1") {
		t.Fatalf("missed court missing: %q", msg)
	}
}

func TestComposeSummaryMessage_allBooked(t *testing.T) {
	sum := &Summary{
		Target: "2026-08-25", Dates: 7, Total: 2,
		Booked: []BookedSlot{
			{SubVenue: "Tennis 1", Date: "2026-08-25", Hour: 19},
			{SubVenue: "Tennis 1", Date: "2026-08-25", Hour: 20},
		},
		// Missed empty
	}
	msg := ComposeSummaryMessage(sum, nil)
	if !strings.Contains(msg, "all scheduled slots booked") {
		t.Fatalf("all-booked line missing: %q", msg)
	}
	if strings.Contains(msg, "Missed") {
		t.Fatalf("all-booked must not have a Missed section: %q", msg)
	}
}

func TestComposeSummaryMessage_missedOrderedByCountDesc(t *testing.T) {
	sum := &Summary{
		Target: "2026-08-25", Dates: 7, Total: 5,
		Booked: []BookedSlot{{SubVenue: "X", Date: "2026-08-25", Hour: 8}},
		Missed: []BookedSlot{
			{SubVenue: "Small Gap", Date: "2026-08-25", Hour: 9},
			{SubVenue: "Big Gap", Date: "2026-08-25", Hour: 9},
			{SubVenue: "Big Gap", Date: "2026-08-26", Hour: 9},
			{SubVenue: "Big Gap", Date: "2026-08-27", Hour: 9},
		},
	}
	msg := ComposeSummaryMessage(sum, nil)
	bigIdx := strings.Index(msg, "Big Gap ×3")
	smallIdx := strings.Index(msg, "Small Gap ×1")
	if bigIdx == -1 || smallIdx == -1 {
		t.Fatalf("missed lines missing: %q", msg)
	}
	if bigIdx > smallIdx {
		t.Fatalf("biggest gap should be listed first: %q", msg)
	}
}
```

(Leave `TestComposeSummaryMessage_failure` and `TestComposeSummaryMessage_dryRun` unchanged.)

- [ ] **Step 2: Run to verify failure**

Run: `go test ./internal/booking/ -run TestComposeSummaryMessage -v`
Expected: FAIL (`_success` wants `3</b>/<b>5` and `Missed (2)`; `_allBooked` / `_missedOrdered…` undefined behavior) — old formatter doesn't produce these.

- [ ] **Step 3: Implement** — replace the success-tail of `ComposeSummaryMessage` (everything from the `counts := map[string]int{}` block to the end) and add helpers.

Replace the existing `ComposeSummaryMessage` body **from the `if len(sum.Booked) == 0 {` block onward** with:

```go
	if len(sum.Booked) == 0 {
		return fmt.Sprintf("⚠️ <b>REBOKS</b>: ran but secured <b>0</b>/<b>%d</b> slots — nothing available (target %s, %d-day window).",
			sum.Total, sum.Target, sum.Dates)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "✅ <b>REBOKS</b>: booked <b>%d</b>/<b>%d</b> slots (target %s, %d-day window)\n",
		len(sum.Booked), sum.Total, sum.Target, sum.Dates)

	sb.WriteString("\nBooked:\n")
	writeSection(&sb, sum.Booked, sortAlpha)

	if len(sum.Missed) == 0 {
		sb.WriteString("🎉 all scheduled slots booked\n")
	} else {
		fmt.Fprintf(&sb, "Missed (%d):\n", len(sum.Missed))
		writeSection(&sb, sum.Missed, sortByCountDesc)
	}
	return strings.TrimRight(sb.String(), "\n")
}

const maxSectionLines = 40

// countBySubVenue tallies how many slots each sub-venue has.
func countBySubVenue(slots []BookedSlot) map[string]int {
	counts := map[string]int{}
	for _, s := range slots {
		counts[s.SubVenue]++
	}
	return counts
}

// writeSection writes "• <court> ×<count>" lines for slots, aggregated per
// sub-venue and ordered by `order`. Caps at maxSectionLines with a tail.
func writeSection(sb *strings.Builder, slots []BookedSlot, order func(courts []string, counts map[string]int)) {
	counts := countBySubVenue(slots)
	courts := make([]string, 0, len(counts))
	for c := range counts {
		courts = append(courts, c)
	}
	order(courts, counts)
	shown, extra := courts, 0
	if len(courts) > maxSectionLines {
		shown, extra = courts[:maxSectionLines], len(courts)-maxSectionLines
	}
	for _, c := range shown {
		fmt.Fprintf(sb, "• %s ×%d\n", escapeHTML(c), counts[c])
	}
	if extra > 0 {
		fmt.Fprintf(sb, "…and %d more courts\n", extra)
	}
}

// sortAlpha orders courts alphabetically (the Booked section).
func sortAlpha(courts []string, _ map[string]int) {
	sort.Strings(courts)
}

// sortByCountDesc orders courts by count descending, then name (the Missed
// section — biggest gaps first).
func sortByCountDesc(courts []string, counts map[string]int) {
	sort.SliceStable(courts, func(i, j int) bool {
		if counts[courts[i]] != counts[courts[j]] {
			return counts[courts[i]] > counts[courts[j]]
		}
		return courts[i] < courts[j]
	})
}
```

> Note: this deletes the old `counts`/`order`/loop tail of `ComposeSummaryMessage` (lines that built the single per-court list). The `sort` import is still used (by `sortAlpha`/`sortByCountDesc`), so keep it.

- [ ] **Step 4: Run to verify pass**

Run: `go test ./internal/booking/ -run TestComposeSummaryMessage -v`
Expected: PASS (all six: failure, dryRun, zeroBooked, success, allBooked, missedOrdered).

- [ ] **Step 5: Commit**

```bash
git add internal/booking/summary.go internal/booking/summary_test.go
git commit -m "feat(booking): Telegram summary shows booked/total + per-court Missed section"
```

---

## Task 3: Wire `summarizeScheduled` into `Run`

**Files:**
- Modify: `internal/booking/run.go` (live-run tail, around lines 199-210)

**Interfaces:**
- Consumes: `summarizeScheduled` (Task 1), `Summary.Total`/`Summary.Missed` (Task 1), in-scope `groups` and `window` locals.

> No new unit test: `Run` needs a live DB + HTTP client, so it has no unit test today. This task is a 2-line wiring change verified by `go build` + the existing `internal/booking` suite (which includes Task 1/2's tests). The booking-domain logic itself is already covered by `TestSummarizeScheduled*`.

- [ ] **Step 1: Add the call** — in `internal/booking/run.go`, locate the live-run tail:

```go
	log.Printf("wrote %d facility_bookings rows", len(bookings))
	return sum, nil
}
```

Replace it with:

```go
	log.Printf("wrote %d facility_bookings rows", len(bookings))

	sum.Total, sum.Missed = summarizeScheduled(groups, window, sum.Booked)
	log.Printf("summary: booked %d / %d scheduled (%d missed)", len(sum.Booked), sum.Total, len(sum.Missed))
	return sum, nil
}
```

- [ ] **Step 2: Build + run the full booking suite**

Run: `go build ./... && go test ./internal/booking/ -count=1 -v`
Expected: clean build; all booking tests PASS (existing fire/run tests + Task 1/2 summary tests).

- [ ] **Step 3: Commit**

```bash
git add internal/booking/run.go
git commit -m "feat(booking): populate Summary.Total/Missed after checkout"
```

---

## Final verification

- [ ] **Step 1: Whole-module check**

Run: `go build ./... && go vet ./... && go test -race ./...`
Expected: clean build, no vet findings, all packages PASS.

- [ ] **Step 2: gofmt**

Run: `gofmt -l internal/booking/summary.go internal/booking/run.go internal/booking/summary_test.go`
Expected: empty (all formatted).

---

## Notes for the implementer

- **TDD per task:** write the test, watch it fail for the right reason, implement, pass, commit. Don't batch.
- **DRY:** `writeSection` + `countBySubVenue` back both the Booked and Missed sections — don't copy-paste a second aggregation loop.
- **Don't change** the dry-run or failure branches of `ComposeSummaryMessage`, or anything in the fire loop / DB layer. This feature is summary-only.
- The `missed` slice order from `summarizeScheduled` is unspecified (map iteration); all ordering happens in `writeSection`, so tests assert counts/contents, never the raw slice order.
- `@superpowers:verification-before-completion` before claiming any task done — paste the actual passing test output.
```
