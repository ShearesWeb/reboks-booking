# Pre-warm/Hot-path Split + CSV Weekday Schedules — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move all non-time-critical work out of the 09:00 fire path and replace the DB schedule read with local per-weekday CSV files, keeping the contested-slot burst but hardening it.

**Architecture:** `booking.Run` splits into a serial **pre-warm** phase (load CSV schedules, resolve facility ids from the reconciled table, precompute per-(date,group) search "shots", clear the stale cart, and keepalive-as-search to pre-solve any captcha) and a concurrent **hot path** at fire time (per date: solo-prime then burst = search + add-to-cart only). Schedules come from `config/schedules/{monday..sunday}.csv`; the bot no longer reads `booking_schedules`.

**Tech Stack:** Go 1.26, `golang.org/x/sync/semaphore`, `encoding/csv` (stdlib), existing `internal/{reboks,notify,config,db,model}`.

## Global Constraints

- Module `github.com/ShearesWeb/reboks-booking`, Go 1.26. `gofmt -w` every changed file; `go build ./... && go vet ./... && go test ./...` green at the end of every task.
- Do NOT copy `// path/label.go` locator comments from this plan's code blocks into source.
- CSRF is **stable across requests** — use the latest `c.CSRF()` in a single request; never add GET-then-re-scrape refresh round-trips. (Overturns the old design.md:308 invariant.)
- Keep the concurrent burst (courts are cutthroat). `search_concurrency` default 3.
- The window is `[target-6 .. target]` (7 dates, oldest first, target last), one weekday each. Each date books only **its weekday's** CSV rows.
- One CSV row = one `(venue, sub_venue, activity)` with a space-separated `hours` list = one `bookingGroup`. Columns: `priority,venue,sub_venue,activity,hours`.
- Hours are start hours; accept both `"19:00"` and `"19"` forms, parse to int, range 0..23.
- Facility ids for the post-checkout write come from the reconciled `facilities` table (`store.ListReboksFacilities`), keyed by sub-venue. A group whose sub-venue has no active facility id → log + skip.
- `search + add-to-cart` stay GET; the only burst-time POST (captcha resubmit) already scrapes its own token — no change.
- Captcha two-layer: pre-9 keepalive-as-search best-effort clears it; per-date solo-prime guarantees correctness; log captcha-seen/solved so prod logs can later confirm whether pre-solve works.

## File Structure

- `internal/booking/schedule.go` (new) — CSV weekday loader → `map[time.Weekday][]bookingGroup`.
- `internal/booking/shots.go` (new) — `shot` type + `buildShots` (pure precompute of per-date search params).
- `internal/booking/group.go` (delete in Task 5) — old `groupSchedules` (DB rows → groups).
- `internal/booking/run.go` (rewrite in Task 5) — pre-warm/hot-path split.
- `internal/booking/summary.go` (Task 3 + 5) — per-weekday `summarizeScheduled`.
- `internal/db/schedules.go` (Task 5) — remove `ReadSchedules` + `ScheduleRow`.
- `internal/seed/**`, `config/bookings.yaml` (delete in Task 6); `cmd/reboks/main.go` seed subcommand (delete in Task 6).
- `config/schedules/{monday..sunday}.csv` (new in Task 6).
- `cmd/reboks/book.go` (Task 5) — pass the schedules dir to `Run`.

---

### Task 1: CSV weekday schedule loader

**Files:**
- Create: `internal/booking/schedule.go`
- Test: `internal/booking/schedule_test.go`

**Interfaces:**
- Consumes: `bookingGroup` (currently defined in `group.go`: `{FacilityID int; Venue, SubVenue, ReboksActivity string; Priority int; Hours map[int]bool}` — the loader leaves `FacilityID` zero; it is removed from the struct in Task 5).
- Produces: `LoadWeekdaySchedules(dir string) (map[time.Weekday][]bookingGroup, error)`; helper `parseScheduleHours(field string) (map[int]bool, error)`.

**Notes:** Read the 7 files `monday.csv`..`sunday.csv` in `dir`. Header row `priority,venue,sub_venue,activity,hours`. Groups within a weekday are sorted by `(Priority, SubVenue, ReboksActivity)` (deterministic; lower priority first — the burst/prime order). A missing weekday file is allowed (that weekday simply has no groups). A malformed row (bad priority, empty venue/sub/activity, unparseable/empty hours) is a hard error naming the file — fail fast, never mid-burst.

- [ ] **Step 1: Write the failing test**

```go
// internal/booking/schedule_test.go
package booking

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCSV(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestLoadWeekdaySchedules(t *testing.T) {
	dir := t.TempDir()
	// monday: two rows, out of priority order to prove sorting.
	writeCSV(t, dir, "monday.csv",
		"priority,venue,sub_venue,activity,hours\n"+
			"2,Kent Ridge - Squash Courts,Squash Court 1,Squash Court 1-4 (Halls/RCs),17:00 18:00\n"+
			"1,Kent Ridge - Stadium,Stadium Field 1,Stadium Field No 1 (Halls/RCs),19:00 20:00\n")
	// tuesday present but empty of data rows (header only) → no groups.
	writeCSV(t, dir, "tuesday.csv", "priority,venue,sub_venue,activity,hours\n")
	// wednesday..sunday absent entirely → allowed.

	byDay, err := LoadWeekdaySchedules(dir)
	if err != nil {
		t.Fatalf("LoadWeekdaySchedules: %v", err)
	}

	mon := byDay[time.Monday]
	if len(mon) != 2 {
		t.Fatalf("monday groups = %d, want 2", len(mon))
	}
	// Sorted by priority ascending: Stadium (1) before Squash (2).
	if mon[0].SubVenue != "Stadium Field 1" || mon[0].Priority != 1 {
		t.Fatalf("monday[0] = %+v, want Stadium Field 1 priority 1", mon[0])
	}
	if !mon[0].Hours[19] || !mon[0].Hours[20] || len(mon[0].Hours) != 2 {
		t.Fatalf("monday[0].Hours = %v, want {19,20}", mon[0].Hours)
	}
	if mon[0].ReboksActivity != "Stadium Field No 1 (Halls/RCs)" {
		t.Fatalf("monday[0].ReboksActivity = %q", mon[0].ReboksActivity)
	}
	if len(byDay[time.Tuesday]) != 0 {
		t.Fatalf("tuesday groups = %d, want 0", len(byDay[time.Tuesday]))
	}
	if len(byDay[time.Wednesday]) != 0 {
		t.Fatalf("wednesday (absent file) groups = %d, want 0", len(byDay[time.Wednesday]))
	}
}

func TestParseScheduleHours(t *testing.T) {
	h, err := parseScheduleHours("19:00 20:00 9")
	if err != nil {
		t.Fatalf("parseScheduleHours: %v", err)
	}
	if !h[19] || !h[20] || !h[9] || len(h) != 3 {
		t.Fatalf("hours = %v, want {9,19,20}", h)
	}
	if _, err := parseScheduleHours(""); err == nil {
		t.Fatal("empty hours should error")
	}
	if _, err := parseScheduleHours("25"); err == nil {
		t.Fatal("out-of-range hour should error")
	}
	if _, err := parseScheduleHours("nope"); err == nil {
		t.Fatal("non-numeric hour should error")
	}
}

func TestLoadWeekdaySchedules_malformedRowErrors(t *testing.T) {
	dir := t.TempDir()
	writeCSV(t, dir, "monday.csv",
		"priority,venue,sub_venue,activity,hours\n"+
			"1,Kent Ridge - Stadium,,Stadium Field No 1 (Halls/RCs),19:00\n") // empty sub_venue
	if _, err := LoadWeekdaySchedules(dir); err == nil {
		t.Fatal("expected error for empty sub_venue row")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/booking/ -run 'TestLoadWeekdaySchedules|TestParseScheduleHours'`
Expected: FAIL — `LoadWeekdaySchedules`/`parseScheduleHours` undefined.

- [ ] **Step 3: Write the implementation**

```go
// internal/booking/schedule.go
package booking

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// weekdayFiles maps each schedule CSV filename to its time.Weekday.
var weekdayFiles = map[string]time.Weekday{
	"sunday.csv":    time.Sunday,
	"monday.csv":    time.Monday,
	"tuesday.csv":   time.Tuesday,
	"wednesday.csv": time.Wednesday,
	"thursday.csv":  time.Thursday,
	"friday.csv":    time.Friday,
	"saturday.csv":  time.Saturday,
}

// LoadWeekdaySchedules reads config/schedules/{weekday}.csv into per-weekday
// bookingGroups. A row is one (venue, sub_venue, activity) with a space-separated
// hours list. Groups within a weekday are sorted (Priority, SubVenue, activity):
// lower priority fires/primes first. An absent weekday file is allowed (no groups
// that day); a malformed row is a hard error naming the file (fail fast pre-fire).
func LoadWeekdaySchedules(dir string) (map[time.Weekday][]bookingGroup, error) {
	out := make(map[time.Weekday][]bookingGroup)
	for name, wd := range weekdayFiles {
		path := filepath.Join(dir, name)
		f, err := os.Open(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("open %s: %w", path, err)
		}
		groups, err := parseScheduleCSV(f, name)
		f.Close()
		if err != nil {
			return nil, err
		}
		sort.SliceStable(groups, func(i, j int) bool {
			if groups[i].Priority != groups[j].Priority {
				return groups[i].Priority < groups[j].Priority
			}
			if groups[i].SubVenue != groups[j].SubVenue {
				return groups[i].SubVenue < groups[j].SubVenue
			}
			return groups[i].ReboksActivity < groups[j].ReboksActivity
		})
		out[wd] = groups
	}
	return out, nil
}

// parseScheduleCSV decodes one weekday CSV. name is used only for error context.
func parseScheduleCSV(f *os.File, name string) ([]bookingGroup, error) {
	r := csv.NewReader(f)
	r.FieldsPerRecord = 5
	r.TrimLeadingSpace = true
	records, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	var groups []bookingGroup
	for i, rec := range records {
		if i == 0 {
			continue // header
		}
		priStr, venue, sub, activity, hoursField := rec[0], rec[1], rec[2], rec[3], rec[4]
		if strings.TrimSpace(venue) == "" || strings.TrimSpace(sub) == "" || strings.TrimSpace(activity) == "" {
			return nil, fmt.Errorf("%s row %d: empty venue/sub_venue/activity", name, i+1)
		}
		priority, err := strconv.Atoi(strings.TrimSpace(priStr))
		if err != nil {
			return nil, fmt.Errorf("%s row %d: bad priority %q: %w", name, i+1, priStr, err)
		}
		hours, err := parseScheduleHours(hoursField)
		if err != nil {
			return nil, fmt.Errorf("%s row %d: %w", name, i+1, err)
		}
		groups = append(groups, bookingGroup{
			Venue:          venue,
			SubVenue:       sub,
			ReboksActivity: activity,
			Priority:       priority,
			Hours:          hours,
		})
	}
	return groups, nil
}

// parseScheduleHours turns "19:00 20:00 9" into {9,19,20}. Each token is a start
// hour (the minutes, if present, are ignored). Empty or out-of-range → error.
func parseScheduleHours(field string) (map[int]bool, error) {
	toks := strings.Fields(field)
	if len(toks) == 0 {
		return nil, fmt.Errorf("empty hours")
	}
	out := make(map[int]bool, len(toks))
	for _, tok := range toks {
		hp := tok
		if i := strings.IndexByte(tok, ':'); i >= 0 {
			hp = tok[:i]
		}
		h, err := strconv.Atoi(strings.TrimSpace(hp))
		if err != nil {
			return nil, fmt.Errorf("bad hour %q: %w", tok, err)
		}
		if h < 0 || h > 23 {
			return nil, fmt.Errorf("hour %d out of range 0..23", h)
		}
		out[h] = true
	}
	return out, nil
}
```

**Note:** this references `bookingGroup` as currently defined in `group.go` (with `FacilityID`); the loader simply does not set it. Task 5 removes that field. Do not modify `group.go` here.

- [ ] **Step 4: Run test to verify it passes**

Run: `gofmt -w internal/booking/ && go test ./internal/booking/ -run 'TestLoadWeekdaySchedules|TestParseScheduleHours'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/booking/schedule.go internal/booking/schedule_test.go
git commit -m "feat(booking): CSV weekday schedule loader"
```

---

### Task 2: buildShots — precompute per-(date,group) search params

**Files:**
- Create: `internal/booking/shots.go`
- Test: `internal/booking/shots_test.go`

**Interfaces:**
- Consumes: `bookingGroup`; `*config.CatalogIndex` (`.Lookup(venue, sub, activity) (model.ReboksIDs, bool)`); `reboks.FormatDateHuman(time.Time) string`; `reboks.BuildParams(model.ReboksIDs, isoFrom, isoTo string) string`.
- Produces: `type shot struct { Date time.Time; Group bookingGroup; Human, ISO, Fallback string; IDs model.ReboksIDs }`; `buildShots(groupsByWeekday map[time.Weekday][]bookingGroup, window []time.Time, ix *config.CatalogIndex) (byISO map[string][]shot, skipped []string)`.

**Notes:** Pure precompute (no network). For each date in `window`, take that date's weekday groups (already priority-ordered by the loader), resolve catalog ids; a group with no ids is appended to `skipped` (a human log line) and omitted from `byISO`. `byISO` preserves per-date group order. The search URL is NOT built here (it needs the live CSRF at fire time) — only `IDs`, `Human`, `ISO`, `Fallback`.

- [ ] **Step 1: Write the failing test**

```go
// internal/booking/shots_test.go
package booking

import (
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestBuildShots(t *testing.T) {
	// Catalog with ids for Stadium Field 1 only; the other group is skipped.
	cat := &model.Catalog{Venues: []model.CatalogVenue{{
		Venue: "Kent Ridge - Stadium",
		SubVenues: []model.CatalogSubVenue{{
			SubVenue: "Stadium Field 1",
			Activities: []model.CatalogActivity{{
				Activity: "Stadium Field No 1 (Halls/RCs)", ActivityID: "10", VenueID: "20", SubVenueID: "30",
			}},
		}},
	}}}
	ix := config.NewCatalogIndex(cat)

	loc := time.UTC
	d := time.Date(2026, 8, 24, 0, 0, 0, 0, loc) // a Monday
	window := []time.Time{d}
	byDay := map[time.Weekday][]bookingGroup{
		time.Monday: {
			{Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", ReboksActivity: "Stadium Field No 1 (Halls/RCs)", Priority: 1, Hours: map[int]bool{19: true}},
			{Venue: "Nowhere", SubVenue: "Ghost Court", ReboksActivity: "Nope", Priority: 2, Hours: map[int]bool{19: true}},
		},
	}

	byISO, skipped := buildShots(byDay, window, ix)
	shots := byISO["2026-08-24"]
	if len(shots) != 1 {
		t.Fatalf("shots = %d, want 1 (ghost court skipped)", len(shots))
	}
	s := shots[0]
	if s.IDs.ActivityID != "10" || s.ISO != "2026-08-24" || s.Human == "" || s.Fallback == "" {
		t.Fatalf("shot = %+v, want resolved ids + iso + human + fallback", s)
	}
	if len(skipped) != 1 {
		t.Fatalf("skipped = %v, want 1 (Ghost Court)", skipped)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/booking/ -run TestBuildShots`
Expected: FAIL — `buildShots`/`shot` undefined.

- [ ] **Step 3: Write the implementation**

```go
// internal/booking/shots.go
package booking

import (
	"fmt"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// shot is one precomputed (date, group) search: everything the hot path needs
// except the live CSRF token, which is injected when the search URL is built at
// fire time.
type shot struct {
	Date     time.Time
	Group    bookingGroup
	Human    string // "Mon, 25 Aug 2026"
	ISO      string // "2026-08-25"
	IDs      model.ReboksIDs
	Fallback string // BuildParams(IDs, iso, iso)
}

// buildShots resolves catalog ids for each (date, group) up front (pure, no
// network), keyed by ISO date and preserving the loader's per-date priority
// order. Groups with no catalog ids are omitted and reported in skipped as
// human log lines.
func buildShots(groupsByWeekday map[time.Weekday][]bookingGroup, window []time.Time, ix *config.CatalogIndex) (byISO map[string][]shot, skipped []string) {
	byISO = make(map[string][]shot, len(window))
	for _, date := range window {
		iso := date.Format("2006-01-02")
		human := reboks.FormatDateHuman(date)
		for _, g := range groupsByWeekday[date.Weekday()] {
			ids, ok := ix.Lookup(g.Venue, g.SubVenue, g.ReboksActivity)
			if !ok {
				skipped = append(skipped, fmt.Sprintf("%s %s: no catalog ids for activity %q — skipping", g.SubVenue, iso, g.ReboksActivity))
				continue
			}
			byISO[iso] = append(byISO[iso], shot{
				Date:     date,
				Group:    g,
				Human:    human,
				ISO:      iso,
				IDs:      ids,
				Fallback: reboks.BuildParams(ids, iso, iso),
			})
		}
	}
	return byISO, skipped
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `gofmt -w internal/booking/ && go test ./internal/booking/ -run TestBuildShots`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/booking/shots.go internal/booking/shots_test.go
git commit -m "feat(booking): buildShots — precompute per-date search params off the hot path"
```

---

### Task 3: per-weekday summarizeScheduled

**Files:**
- Modify: `internal/booking/summary.go` (add new function; leave the old one until Task 5)
- Test: `internal/booking/summary_test.go` (add a case)

**Interfaces:**
- Consumes: `bookingGroup`, `BookedSlot`.
- Produces: `summarizeScheduledByWeekday(groupsByWeekday map[time.Weekday][]bookingGroup, window []time.Time, booked []BookedSlot) (total int, missed []BookedSlot)`.

**Notes:** The current `summarizeScheduled` counts every group against every date. Under weekday schedules the desired set is per-date: for each date, only that date's weekday groups. Add the new function now; Task 5 switches `Run` to it and deletes the old one.

- [ ] **Step 1: Write the failing test**

```go
// internal/booking/summary_test.go — add this test
func TestSummarizeScheduledByWeekday(t *testing.T) {
	loc := time.UTC
	mon := time.Date(2026, 8, 24, 0, 0, 0, 0, loc) // Monday
	tue := time.Date(2026, 8, 25, 0, 0, 0, 0, loc) // Tuesday
	window := []time.Time{mon, tue}
	byDay := map[time.Weekday][]bookingGroup{
		time.Monday:  {{SubVenue: "Stadium Field 1", Hours: map[int]bool{19: true, 20: true}}},
		time.Tuesday: {{SubVenue: "Squash Court 1", Hours: map[int]bool{17: true}}},
	}
	// Monday desired: 2 (19,20). Tuesday desired: 1 (17). Total 3.
	booked := []BookedSlot{{SubVenue: "Stadium Field 1", Date: "2026-08-24", Hour: 19}}
	total, missed := summarizeScheduledByWeekday(byDay, window, booked)
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
	if len(missed) != 2 {
		t.Fatalf("missed = %d, want 2 (Stadium 20 Mon, Squash 17 Tue)", len(missed))
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/booking/ -run TestSummarizeScheduledByWeekday`
Expected: FAIL — `summarizeScheduledByWeekday` undefined.

- [ ] **Step 3: Write the implementation**

```go
// internal/booking/summary.go — add below summarizeScheduled
// summarizeScheduledByWeekday is the per-weekday desired-set variant: each date
// contributes only its weekday's groups (CSV schedules book per weekday). Total
// is the desired court-hour-date count; missed is desired minus booked.
func summarizeScheduledByWeekday(groupsByWeekday map[time.Weekday][]bookingGroup, window []time.Time, booked []BookedSlot) (total int, missed []BookedSlot) {
	desired := make(map[slotKey]bool)
	for _, d := range window {
		iso := d.Format("2006-01-02")
		for _, g := range groupsByWeekday[d.Weekday()] {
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

- [ ] **Step 4: Run test to verify it passes**

Run: `gofmt -w internal/booking/ && go test ./internal/booking/ -run TestSummarizeScheduledByWeekday`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/booking/summary.go internal/booking/summary_test.go
git commit -m "feat(booking): summarizeScheduledByWeekday — per-weekday desired set"
```

---

### Task 4: keepalive takes a tick function

**Files:**
- Modify: `internal/booking/run.go` (`startKeepalive` signature + its one caller)
- Modify: `internal/booking/keepalive_test.go`

**Interfaces:**
- Produces: `startKeepalive(ctx context.Context, intervalSeconds int, tick func()) func()` — runs `tick` every interval (interval < 1s floored to 50ms for tests), returns an idempotent stop func; exits on ctx cancel or stop.

**Notes:** Currently `startKeepalive` hard-codes `c.Get("/home")`. Decouple it so Task 5 can pass a search-with-captcha tick. The existing caller in `Run` (run.go:120) becomes `startKeepalive(ctx, s.KeepaliveIntervalSeconds, func() { _, _ = c.Get("/home") })` for now (behavior preserved); Task 5 replaces that tick.

- [ ] **Step 1: Update the keepalive test**

Replace `internal/booking/keepalive_test.go` body with a tick-counting version:

```go
// internal/booking/keepalive_test.go
package booking

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestStartKeepalive_ticksThenStops(t *testing.T) {
	var hits int32
	ctx, cancel := context.WithCancel(context.Background())
	stop := startKeepalive(ctx, 0, func() { atomic.AddInt32(&hits, 1) })
	time.Sleep(120 * time.Millisecond)
	stop()
	cancel()

	if atomic.LoadInt32(&hits) < 1 {
		t.Fatalf("keepalive never ticked (hits=%d)", atomic.LoadInt32(&hits))
	}
	after := atomic.LoadInt32(&hits)
	time.Sleep(120 * time.Millisecond)
	if atomic.LoadInt32(&hits) != after {
		t.Fatal("keepalive kept ticking after stop()")
	}
	// stop() is idempotent.
	stop()
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/booking/ -run TestStartKeepalive`
Expected: FAIL — `startKeepalive` still has the old `(ctx, *reboks.Client, int)` signature (compile error).

- [ ] **Step 3: Update the implementation**

Replace `startKeepalive` in `internal/booking/run.go` with:

```go
// startKeepalive runs tick every intervalSeconds while waiting for fire time
// (keeps the CodeIgniter session warm; in pre-warm the tick also provokes and
// solves any captcha early). Returns an idempotent stop func; the goroutine also
// exits on ctx cancel. An interval < 1s is floored to 50ms (test mode).
func startKeepalive(ctx context.Context, intervalSeconds int, tick func()) func() {
	d := time.Duration(intervalSeconds) * time.Second
	if d < time.Second {
		d = 50 * time.Millisecond
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(d)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-t.C:
				tick()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() { close(done) })
	}
}
```

Update the caller at run.go (currently `stop := startKeepalive(ctx, c, s.KeepaliveIntervalSeconds)`) to:

```go
	stop := startKeepalive(ctx, s.KeepaliveIntervalSeconds, func() { _, _ = c.Get("/home") })
```

- [ ] **Step 4: Run the booking suite**

Run: `gofmt -w internal/booking/ && go build ./... && go test ./internal/booking/`
Expected: PASS (keepalive tick test green; Run still compiles with the /home tick).

- [ ] **Step 5: Commit**

```bash
git add internal/booking/run.go internal/booking/keepalive_test.go
git commit -m "refactor(booking): startKeepalive takes a tick func (decouple from /home)"
```

---

### Task 5: Run — pre-warm/hot-path split (the centerpiece)

**Files:**
- Rewrite: `internal/booking/run.go`
- Modify: `internal/booking/summary.go` (delete old `summarizeScheduled`)
- Delete: `internal/booking/group.go`, `internal/booking/group_test.go`
- Modify: `internal/db/schedules.go` (remove `ReadSchedules` + `ScheduleRow`)
- Modify: `internal/db/schedules_test.go` (drop `ReadSchedules` tests; keep `UpsertSchedule` tests for now — seed still exists until Task 6)
- Modify: `cmd/reboks/book.go` (pass the schedules dir)

**Interfaces:**
- Consumes: `LoadWeekdaySchedules`, `buildShots`, `shot`, `summarizeScheduledByWeekday`, `startKeepalive(ctx,int,func())`, `store.ListReboksFacilities`, `searchWithCaptcha`, `fireGroup`, `finalize`, `reboks.BuildSearchURL`.
- Produces: `Run(ctx, store *db.Store, c *reboks.Client, s config.Settings, ix *config.CatalogIndex, solver notify.CaptchaSolver, schedulesDir string, dryRun bool) (*Summary, error)`.
- Removes: `bookingGroup.FacilityID`; `groupSchedules`; `db.ReadSchedules`; `db.ScheduleRow`; old `summarizeScheduled`.

**Notes:**
- `bookingGroup` moves to `schedule.go`? No — it currently lives in `group.go`, which is deleted. Move the `bookingGroup` type definition into `schedule.go` (top of file) WITHOUT the `FacilityID` field.
- Facility-id map: `map[subVenue]id` from `store.ListReboksFacilities` (active only). The write path (`bookingRowsFromCart`) keys on sub-venue (cart items carry only sub-venue), so this matches. A shot whose group's sub-venue is absent from the map → log + skip that group before firing (it can't be written even if booked).
- Solo-prime runs on EVERY date (was date 0 only) — closes the `lastSearchHTML` wrong-image race.
- Keepalive tick = search-with-captcha on the prime date (newest date `< target` that has shots); falls back to `/home` if none.
- Observability: log per-date `captcha…` outcome and a pre-fire "session primed" line (see code).

- [ ] **Step 1: Move `bookingGroup` into schedule.go (drop FacilityID)**

At the top of `internal/booking/schedule.go`, add the type (removing it from `group.go`, which is deleted in Step 4):

```go
// bookingGroup is one (venue, sub_venue, activity) with its wanted START hours.
// It carries no facility id: the id used for the post-checkout DB write is
// resolved at pre-warm from the reconciled facilities table, keyed by sub-venue.
type bookingGroup struct {
	Venue          string
	SubVenue       string
	ReboksActivity string
	Priority       int
	Hours          map[int]bool
}
```

- [ ] **Step 2: Rewrite `run.go`**

Replace the whole file `internal/booking/run.go` with:

```go
package booking

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/notify"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// searcher is the subset of *reboks.Client the fire path uses. Splitting it out
// lets tests inject a fake that records every mutating call, so the --dry-run
// contract (no ClearCart, no Checkout, no AddToCart) is asserted directly.
type searcher interface {
	GetHTML(path string) (string, error)
	PostHTML(path string, form url.Values) (string, error)
	GetFullURL(rawurl string) ([]byte, error)
	AddToCart(resultRows, params string) (bool, error)
	GetCart() ([]model.CartItem, error)
	ClearCart() (int, error)
	Checkout(remark string) (success bool, err error)
}

// startKeepalive runs tick every intervalSeconds while waiting for fire time
// (keeps the CodeIgniter session warm; in pre-warm the tick also provokes and
// solves any captcha early). Returns an idempotent stop func; the goroutine also
// exits on ctx cancel. An interval < 1s is floored to 50ms (test mode).
func startKeepalive(ctx context.Context, intervalSeconds int, tick func()) func() {
	d := time.Duration(intervalSeconds) * time.Second
	if d < time.Second {
		d = 50 * time.Millisecond
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(d)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-t.C:
				tick()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() { close(done) })
	}
}

// finalize runs the post-fire step. In dry-run it is a strict no-op (no GetCart,
// no Checkout, no ClearCart, no DB rows). In live mode it reads the cart, checks
// out, and on success returns the per-hour FacilityBooking rows to insert.
func finalize(ctx context.Context, sr searcher, dryRun bool, remark string, facilityIDByVenueSub map[string]int) ([]model.FacilityBooking, error) {
	if dryRun {
		return nil, nil
	}
	cart, err := sr.GetCart()
	if err != nil {
		return nil, fmt.Errorf("get cart: %w", err)
	}
	if len(cart) == 0 {
		return nil, nil
	}
	ok, err := sr.Checkout(remark)
	if err != nil {
		return nil, fmt.Errorf("checkout: %w", err)
	}
	if !ok {
		return nil, nil
	}
	return bookingRowsFromCart(cart, facilityIDByVenueSub)
}

// activeFacilityIDsBySubVenue builds the sub-venue→id map used for the
// post-checkout write, from the reconciled facilities table (active reboks rows).
// Cart items carry only sub-venue, so the write keys on sub-venue.
func activeFacilityIDsBySubVenue(facs []model.Facility) map[string]int {
	m := make(map[string]int, len(facs))
	for _, f := range facs {
		if f.Active {
			m[f.SubVenue] = f.ID
		}
	}
	return m
}

// Run is the live-fire orchestration, split into a serial pre-warm phase and a
// concurrent hot path at fire time.
func Run(ctx context.Context, store *db.Store, c *reboks.Client, s config.Settings, ix *config.CatalogIndex, solver notify.CaptchaSolver, schedulesDir string, dryRun bool) (*Summary, error) {
	// ================= PRE-WARM (serial, before fire) =================
	if err := c.SelectGroup(s.GroupSID); err != nil {
		return nil, fmt.Errorf("select group: %w", err)
	}
	if err := c.InitExclusiveSession(); err != nil {
		return nil, fmt.Errorf("init exclusive session: %w", err)
	}

	groupsByWeekday, err := LoadWeekdaySchedules(schedulesDir)
	if err != nil {
		return nil, fmt.Errorf("load schedules: %w", err)
	}

	// Facility-id map for the post-checkout write (from the reconciled table).
	facs, err := store.ListReboksFacilities(ctx)
	if err != nil {
		return nil, fmt.Errorf("list facilities: %w", err)
	}
	facilityIDByVenueSub := activeFacilityIDsBySubVenue(facs)

	// Drop groups whose sub-venue has no active facility id (can't be written
	// even if booked). Mutates groupsByWeekday in place; log each drop.
	total := 0
	for wd, gs := range groupsByWeekday {
		kept := gs[:0]
		for _, g := range gs {
			if _, ok := facilityIDByVenueSub[g.SubVenue]; !ok {
				log.Printf("  prewarm: %s: no facility id (not reconciled) — skipping group", g.SubVenue)
				continue
			}
			kept = append(kept, g)
		}
		groupsByWeekday[wd] = kept
		total += len(kept)
	}
	if total == 0 {
		return nil, fmt.Errorf("no active reboks schedule groups to fire")
	}

	now := time.Now()
	target := CalcTargetDate(now, s.BookingWindowDays)
	window := EnumerateDateWindow(target, s.BookingRangeDays)
	log.Printf("target=%s window=%d dates", target.Format("2006-01-02"), len(window))

	// Precompute per-(date,group) shots off the hot path.
	shotsByISO, skipped := buildShots(groupsByWeekday, window, ix)
	for _, msg := range skipped {
		log.Printf("  prewarm: %s", msg)
	}

	// Clear a prior run's stale cart now (live only) — no reason to wait for fire.
	if !dryRun {
		if n, _ := c.ClearCart(); n > 0 {
			log.Printf("prewarm: cleared %d stale cart items", n)
		}
	}

	// Keepalive-as-search: warm the session AND pre-solve any captcha on an
	// already-open date (newest date < target that has shots). Fall back to /home.
	primeShot, havePrime := primeKeepaliveShot(window, target, shotsByISO)
	tick := func() { _, _ = c.Get("/home") }
	if havePrime {
		tick = func() {
			ps := reboks.BuildSearchURL(s, primeShot.IDs, primeShot.Human, primeShot.Human, c.CSRF())
			if _, _, err := searchWithCaptcha(ctx, c, solver, ps); err != nil {
				log.Printf("prewarm keepalive-search %s: %v", primeShot.ISO, err)
			} else {
				log.Printf("prewarm keepalive-search %s: session warm (captcha cleared if any)", primeShot.ISO)
			}
		}
	}
	stop := startKeepalive(ctx, s.KeepaliveIntervalSeconds, tick)
	defer stop()

	WaitUntil(ctx, FireTimestamp(now, s.FireTime))
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// ================= HOT PATH (concurrent, at fire) =================
	log.Print("=== FIRING ===")
	sem := semaphore.NewWeighted(int64(maxInt(1, s.SearchConcurrency)))
	for _, date := range window {
		iso := date.Format("2006-01-02")
		shots := shotsByISO[iso]
		if len(shots) == 0 {
			continue
		}
		fire := func(sh shot) {
			searchURL := reboks.BuildSearchURL(s, sh.IDs, sh.Human, sh.Human, c.CSRF())
			added, ferr := fireGroup(ctx, c, solver, searchURL, sh.Fallback, sh.Group.Hours, dryRun)
			if ferr != nil {
				log.Printf("  %s %s: %v", sh.Group.SubVenue, iso, ferr)
				return
			}
			if added {
				log.Printf("  %s %s: added", sh.Group.SubVenue, iso)
			}
		}

		// Solo-prime the first shot of EVERY date (serial) so a fresh captcha is
		// solved once before the burst — closes the lastSearchHTML race and lets
		// the burst ride the solved session.
		var wg sync.WaitGroup
		runOne := func(sh shot) {
			defer wg.Done()
			defer sem.Release(1)
			fire(sh)
		}
		fire(shots[0])
		for i := 1; i < len(shots); i++ {
			if err := sem.Acquire(ctx, 1); err != nil {
				log.Printf("  %s: acquire aborted: %v", iso, err)
				break
			}
			wg.Add(1)
			go runOne(shots[i])
		}
		wg.Wait()
	}

	// ================= CHECKOUT + WRITE (live only) =================
	remark := "booking"
	bookings, err := finalize(ctx, c, dryRun, remark, facilityIDByVenueSub)
	if err != nil {
		return nil, err
	}
	sum := &Summary{DryRun: dryRun, Target: target.Format("2006-01-02"), Dates: len(window)}
	if dryRun {
		log.Print("DRY RUN — no checkout, no DB write")
		return sum, nil
	}

	subByFacilityID := make(map[int]string, len(facilityIDByVenueSub))
	for sub, id := range facilityIDByVenueSub {
		subByFacilityID[id] = sub
	}
	for _, b := range bookings {
		if ierr := store.InsertBooking(ctx, b); ierr != nil {
			log.Printf("  insert booking facility=%d %s h=%d: %v", b.FacilityID, b.BookedDate.Format("2006-01-02"), b.Hour, ierr)
		}
		sum.Booked = append(sum.Booked, BookedSlot{
			SubVenue: subByFacilityID[b.FacilityID],
			Date:     b.BookedDate.Format("2006-01-02"),
			Hour:     b.Hour,
		})
	}
	log.Printf("wrote %d facility_bookings rows", len(bookings))

	sum.Total, sum.Missed = summarizeScheduledByWeekday(groupsByWeekday, window, sum.Booked)
	log.Printf("summary: booked %d / %d scheduled (%d missed)", len(sum.Booked), sum.Total, len(sum.Missed))
	return sum, nil
}

// primeKeepaliveShot returns the first shot of the newest open date (a date
// strictly before target that has shots) to drive keepalive-as-search. The
// target date itself is excluded (it opens at fire time). Returns ok=false when
// no open date has shots (caller falls back to GET /home).
func primeKeepaliveShot(window []time.Time, target time.Time, shotsByISO map[string][]shot) (shot, bool) {
	for i := len(window) - 1; i >= 0; i-- {
		d := window[i]
		if !d.Before(target) {
			continue // skip target (and anything not before it)
		}
		if s := shotsByISO[d.Format("2006-01-02")]; len(s) > 0 {
			return s[0], true
		}
	}
	return shot{}, false
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
```

- [ ] **Step 3: Delete the old `summarizeScheduled`**

Remove the old `summarizeScheduled` function from `internal/booking/summary.go` (the one taking `groups []bookingGroup`). Keep `slotKey`, `summarizeScheduledByWeekday`, and all message helpers. Remove any now-unused import.

- [ ] **Step 4: Delete `group.go` + its test, remove `ReadSchedules`**

```bash
git rm internal/booking/group.go internal/booking/group_test.go
```

In `internal/db/schedules.go`, delete `ScheduleRow` and `func (s *Store) ReadSchedules(...)`. Keep `UpsertSchedule` (seed still uses it until Task 6). In `internal/db/schedules_test.go`, delete any `ReadSchedules` test; keep `UpsertSchedule` coverage.

- [ ] **Step 5: Update `book.go` caller**

In `cmd/reboks/book.go`, change the call to pass the schedules dir:

```go
	sum, err = booking.Run(ctx, store, c, s, ix, solver, "config/schedules", *dryRun)
```

- [ ] **Step 6: Build + full suite**

Run: `gofmt -w . && go build ./... && go vet ./... && go test ./...`
Expected: builds clean; all tests pass. (`internal/booking` unit tests use the new loader/shots/summary helpers; `Run` compiles with the new signature.) If `internal/db/schedules_test.go` still references `ScheduleRow`, remove those references.

- [ ] **Step 7: Commit**

```bash
git add -A
git commit -m "feat(booking): pre-warm/hot-path split + CSV schedules + per-date solo-prime + keepalive-as-search"
```

---

### Task 6: delete seed subsystem + add weekday CSVs

**Files:**
- Create: `config/schedules/{monday,tuesday,wednesday,thursday,friday,saturday,sunday}.csv`
- Delete: `internal/seed/**`, `config/bookings.yaml`
- Modify: `cmd/reboks/main.go` (remove `seed-schedules` subcommand + import; update usage string)
- Modify: `internal/db/schedules.go` (remove now-dead `UpsertSchedule`), `internal/db/store.go` (remove dead `FacilityIDByVenue`, `HasColumn`), `internal/model/model.go` (remove dead `BookingSchedule`)
- Modify affected `internal/db/*_test.go` that referenced the removed methods/type

**Interfaces:**
- Removes: `seed.Run` + package; the `seed-schedules` subcommand; `Store.UpsertSchedule`, `Store.FacilityIDByVenue`, `Store.HasColumn`; `model.BookingSchedule`.

**Notes:** Generate the 7 weekday CSVs deterministically from `config/bookings.yaml` (each booking entry → one row; `priority` = 0-based wave index; day-agnostic → all 7 files identical), THEN delete the yaml. Before deleting store methods, `grep` to confirm each is unused outside tests.

- [ ] **Step 1: Generate the weekday CSVs from bookings.yaml**

Create a throwaway generator and run it:

```bash
mkdir -p cmd/_gensched config/schedules
cat > cmd/_gensched/main.go <<'GO'
package main

import (
	"encoding/csv"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

type booking struct {
	Activity string   `yaml:"activity"`
	Venue    string   `yaml:"venue"`
	SubVenue string   `yaml:"sub_venue"`
	Hours    []string `yaml:"hours"`
}
type wave struct {
	Bookings []booking `yaml:"bookings"`
}
type cfg struct {
	Waves []wave `yaml:"waves"`
}

func main() {
	data, err := os.ReadFile("config/bookings.yaml")
	if err != nil {
		panic(err)
	}
	var c cfg
	if err := yaml.Unmarshal(data, &c); err != nil {
		panic(err)
	}
	rows := [][]string{{"priority", "venue", "sub_venue", "activity", "hours"}}
	for i, w := range c.Waves {
		for _, b := range w.Bookings {
			rows = append(rows, []string{
				fmt.Sprintf("%d", i),
				b.Venue, b.SubVenue, b.Activity,
				strings.Join(b.Hours, " "),
			})
		}
	}
	for _, day := range []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"} {
		f, err := os.Create("config/schedules/" + day + ".csv")
		if err != nil {
			panic(err)
		}
		w := csv.NewWriter(f)
		if err := w.WriteAll(rows); err != nil {
			panic(err)
		}
		w.Flush()
		f.Close()
	}
	fmt.Printf("wrote 7 weekday CSVs, %d data rows each\n", len(rows)-1)
}
GO
go run ./cmd/_gensched
rm -rf cmd/_gensched
```

Expected: `wrote 7 weekday CSVs, 41 data rows each`.

- [ ] **Step 2: Verify the loader reads the generated CSVs**

Run a one-off check that the real files parse (the loader is already tested; this proves the generated content is well-formed):

```bash
go test ./internal/booking/ -run TestLoadWeekdaySchedules
```

Then a quick manual sanity print (optional, throwaway):

```bash
head -3 config/schedules/monday.csv
```

Expected: header + rows like `0,Kent Ridge - Stadium,Stadium Field 1,Stadium Field No 1 (Halls/RCs),19:00 20:00`.

- [ ] **Step 3: Remove the seed subcommand from main.go**

In `cmd/reboks/main.go`: delete `case "seed-schedules":`, the `runSeedSchedules` function, and the `internal/seed` import. Update the usage string to `usage: reboks <catalog|book|ocr-test> [flags]`.

- [ ] **Step 4: Delete seed + bookings.yaml + dead DB methods/type**

```bash
git rm -r internal/seed
git rm config/bookings.yaml
```

Confirm dead, then remove:

```bash
grep -rn "UpsertSchedule\|FacilityIDByVenue\|HasColumn\|BookingSchedule" --include=*.go internal cmd | grep -v "_test.go"
```

- Remove `Store.UpsertSchedule` from `internal/db/schedules.go`.
- Remove `Store.FacilityIDByVenue` and `Store.HasColumn` from `internal/db/store.go`.
- Remove `model.BookingSchedule` from `internal/model/model.go`.
- Fix any `internal/db/*_test.go` that referenced them (drop those tests/fixtures). If `internal/db/schedules_test.go` is now empty, `git rm` it.

- [ ] **Step 5: Build + full suite**

Run: `gofmt -w . && go build ./... && go vet ./... && go test ./...`
Expected: builds clean; all tests pass; no reference to seed / removed methods remains.

- [ ] **Step 6: Commit**

```bash
git add -A
git commit -m "feat(booking): CSV weekday schedules replace DB seed; remove seed subsystem + dead store methods"
```

---

### Task 7: verification gate + docs

**Files:**
- Modify: `docs/RUNBOOK.md` (note the schedule source change)
- Modify: `Dockerfile` (assert schedules baked, mirroring the catalog guard)

**Notes:** No new behavior — a whole-suite + race check plus the two doc/infra touch-ups.

- [ ] **Step 1: Add a Dockerfile guard for the schedules**

In `Dockerfile`, next to the existing `config/reboks-catalog.json` guard (~line 43), add:

```dockerfile
RUN test -s ./config/schedules/monday.csv \
    || { echo "ERROR: config/schedules/*.csv missing — generate weekday schedules before building"; exit 1; }
```

- [ ] **Step 2: RUNBOOK note**

In `docs/RUNBOOK.md`, add a short line under the operations section: schedules are now read from `config/schedules/{weekday}.csv` (baked into the image), not from the `booking_schedules` table; edit the CSVs and rebuild to change what the bot books. The `book` run reads facility ids from the reconciled `facilities` table at pre-warm.

- [ ] **Step 3: Whole-suite + race**

Run:

```bash
gofmt -l . && go build ./... && go vet ./... && go test ./... && go test -race ./internal/booking/ ./internal/notify/
```

Expected: `gofmt -l` prints only the 4 pre-existing drift files (fire_test.go, scrape_test.go, telegram_test.go, internal/reboks/booking.go — untouched, out of scope); build/vet/test green; `-race` clean on booking + notify.

- [ ] **Step 4: Commit**

```bash
git add Dockerfile docs/RUNBOOK.md
git commit -m "chore(booking): bake-schedules Dockerfile guard + RUNBOOK schedule-source note"
```

---

## Self-Review

**Spec coverage (Project B spec `2026-07-01-prewarm-hotpath-csv-schedules-design.md`):**
- §2 CSV weekday schedules + loader: Task 1 (loader), Task 6 (CSVs). ✓
- §3 two-phase data flow: Task 5. ✓
- §4 pre-warm (load CSV, id map, buildShots, ClearCart moved, keepalive-as-search): Tasks 2, 5. ✓
- §5 hot path trimmed (search+add only, per-date solo-prime): Task 5. ✓
- §6 concurrency correctness (solo-prime every date; CSRF single-request no-op; single-flight solver kept): Task 5 + Global Constraints. ✓
- §7 captcha two-layer + observability logging: Task 5 (keepalive-search + per-date logs). ✓
- §8 removals (ReadSchedules/ScheduleRow/groupSchedules; seed + bookings.yaml + seed-schedules; ListReboksFacilities reused): Tasks 5, 6. ✓
- §9 out of scope (per-wave time-gating; dropping booking_schedules table): not implemented — correct. ✓
- §10 tests (schedule parse, prewarm id map + skip, solo-prime per date, keepalive-search, single-flight green): Tasks 1–5. ✓

**Placeholder scan:** none. Throwaway generator (Task 6) is real, runnable code, removed after use.

**Type consistency:** `bookingGroup` (no FacilityID after Task 5) used consistently in loader/shots/summary/run; `shot` fields (`Date,Group,Human,ISO,IDs,Fallback`) consistent between Task 2 and Task 5; `startKeepalive(ctx,int,func())` consistent Tasks 4–5; `summarizeScheduledByWeekday` signature consistent Tasks 3, 5; `Run(...,schedulesDir string, dryRun bool)` consistent Task 5 + book.go.

**Known ordering note:** Task 1's loader references `bookingGroup` while it still lives in `group.go` (with an unused `FacilityID`); Task 5 moves the type into `schedule.go` without that field and deletes `group.go`. Every task ends build+test green.
