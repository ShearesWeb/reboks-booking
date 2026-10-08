# One Search Per Venue (Tennis) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Collapse the 13 per-court tennis searches in the 09:00 fire into one search with an empty court filter plus one multi-row add-to-cart, behind an env switch.

**Architecture:** Keep per-court `shot`s as the unit of booking. Just before a date is fired (and before the second pass), `mergeVenueShots` groups same-date, same-venue, same-activity shots of switched-on venues into one "venue shot" that carries its member shots. Firing a venue shot does one captcha-aware search (one retry only if the response is not a booking page), filters rows per member court and wanted hour, sends one add-to-cart, and crosses hours off each member's shared `Wanted` map. Everything downstream (prune, checkout, DB write, summary, #52 re-queue) is untouched.

**Tech Stack:** Go (module `github.com/ShearesWeb/reboks-booking`), standard `testing`, Terraform for `infra/ecs.tf`.

**Spec:** `docs/superpowers/specs/2026-09-29-one-search-per-venue-design.md`

## Global Constraints

- Env var name: `REBOKS_VENUE_SEARCH` — comma-separated exact catalog venue names; whitespace trimmed; empty entries ignored.
- Code default is empty ⇒ behaviour identical to today. Every existing test must pass **unmodified**.
- `infra/ecs.tf` sets `REBOKS_VENUE_SEARCH` to exactly `Kent Ridge - Outdoor Tennis Courts`.
- Only venues listed in the switch are merged, only groups of ≥ 2 shots with the same venue **and** activity on the same date.
- One immediate retry, venue shots only, and only when the response is not a booking page (no rows, no `#params`, and `reboks.IsGroupBookingPage` false). A valid page with no free slots is not retried.
- No immediate retry after a non-OK add-to-cart.
- The per-court log line format stays exactly `  %s %s: added %d hour(s), %d still wanted` (sub-venue, ISO date, added, still wanted).
- Dry-run searches and logs but never adds to the cart.
- Do not run anything that talks to live REBOKS between 08:50–10:05 or 11:50–12:10 SGT (the fire windows).
- `internal/booking/fire.go`'s `searchWithCaptcha` is also being changed on a separate branch (captcha retry). If that has landed on `main` before Task 4, rebase first and apply Task 4's mechanical transform to the current body.

## Review Focus

1. A switch value with a typo or wrong case matches no venue and silently does nothing — a person expects to be told. Pinned by Task 2 (`unmatchedVenues`) and logged in Task 6.
2. The same court listed twice in one day's schedule (duplicate CSV rows) — both member shots must have the hour crossed off, not just the first. Pinned by Task 5 (`TestApplyVenueAdds_duplicateCourtBothCrossedOff`).
3. A retry or the second pass re-firing a partly booked venue shot must send only hours still wanted, never re-add booked ones. Pinned by Task 5 (`TestFireVenueGroup_sendsOnlyStillWantedHours`).
4. Rows the bot never wanted — courts not in the schedule (tennis 1–3, 9–13 on some days) and after-hours 9:30pm starts — must never be sent. Pinned by Task 5's fixture (rows 4 and 5).
5. The court-aware filter must select exactly what today's per-court filter selects for a single court (including its lack of date filtering), so switching off really is a rollback. Pinned by Task 3 (`TestInWindowRowsBySub_matchesPerCourtFilterForOneCourt`).

---

## File Structure

- Create `internal/booking/venue.go` — the switch, grouping (`mergeVenueShots`, `newVenueShot`, `unmatchedVenues`), venue firing (`fireVenueGroup`, `venueResult`), and applying adds (`applyVenueAdds`).
- Create `internal/booking/venue_test.go` — tests for all of the above, plus the `scriptedSearcher` fake.
- Modify `internal/booking/shots.go` — add `Members []shot` to `shot`.
- Modify `internal/booking/rows.go` — add `inWindowRowsBySub`.
- Modify `internal/booking/rows_test.go` — its tests.
- Modify `internal/booking/fire.go` — split `searchWithCaptcha` into `searchWithCaptchaPage` (also reports a broken page) plus a thin wrapper.
- Modify `internal/booking/fire_test.go` — broken-page detection tests.
- Modify `internal/booking/run.go` — wire the switch, merging, and venue firing into `Run`.
- Modify `infra/ecs.tf` — set the env var.

---

### Task 1: The switch

**Files:**
- Create: `internal/booking/venue.go`
- Create: `internal/booking/venue_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces: `func venueSearchVenues() map[string]bool` — venues switched on (never nil).

- [ ] **Step 1: Write the failing test**

Create `internal/booking/venue_test.go`:

```go
package booking

import "testing"

func TestVenueSearchVenues_emptyByDefault(t *testing.T) {
	t.Setenv("REBOKS_VENUE_SEARCH", "")
	if got := venueSearchVenues(); len(got) != 0 {
		t.Fatalf("got %v, want empty (switch off by default)", got)
	}
}

func TestVenueSearchVenues_trimsAndSplits(t *testing.T) {
	t.Setenv("REBOKS_VENUE_SEARCH", " Kent Ridge - Outdoor Tennis Courts ,, Kent Ridge - Squash Courts ")
	got := venueSearchVenues()
	if len(got) != 2 || !got["Kent Ridge - Outdoor Tennis Courts"] || !got["Kent Ridge - Squash Courts"] {
		t.Fatalf("got %v, want the two venues, trimmed, empty entry dropped", got)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/booking/ -run VenueSearchVenues -v`
Expected: build failure, `undefined: venueSearchVenues`.

- [ ] **Step 3: Write minimal implementation**

Create `internal/booking/venue.go`:

```go
package booking

import (
	"os"
	"strings"
)

// venueSearchVenues reads REBOKS_VENUE_SEARCH: a comma-separated list of exact
// catalog venue names whose courts are searched with ONE empty-court-filter
// search and booked with ONE add-to-cart, instead of one search per court.
// Empty (the default) keeps today's per-court behaviour everywhere.
func venueSearchVenues() map[string]bool {
	out := map[string]bool{}
	for _, v := range strings.Split(os.Getenv("REBOKS_VENUE_SEARCH"), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out[v] = true
		}
	}
	return out
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/booking/ -run VenueSearchVenues -v`
Expected: both PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/booking/venue.go internal/booking/venue_test.go
git commit -m "feat(booking): REBOKS_VENUE_SEARCH switch for one-search-per-venue"
```

---

### Task 2: Grouping shots into venue shots

**Files:**
- Modify: `internal/booking/shots.go` (the `shot` struct)
- Modify: `internal/booking/venue.go`
- Modify: `internal/booking/venue_test.go`

**Interfaces:**
- Consumes: `venueSearchVenues()` (Task 1) only indirectly via callers.
- Produces:
  - `shot.Members []shot` — non-empty only on a venue shot.
  - `func mergeVenueShots(shots []shot, venues map[string]bool) []shot`
  - `func newVenueShot(members []shot) shot`
  - `func unmatchedVenues(venues map[string]bool, shotsByISO map[string][]shot) []string` — sorted list of switched-on venues no scheduled shot uses.

- [ ] **Step 1: Write the failing tests**

Append to `internal/booking/venue_test.go` (and change its import block to the one shown):

```go
import (
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

const (
	tennisVenue = "Kent Ridge - Outdoor Tennis Courts"
	tennisAct   = "Tennis Court 1 to 13 (Halls/RCs)"
	testISO     = "2026-11-20"
)

// vshot builds a per-court shot. subID is the court's REBOKS subvenue id.
func vshot(iso, venue, act, sub, subID string, prio int, hours ...int) shot {
	w := map[int]bool{}
	gh := map[int]bool{}
	for _, h := range hours {
		w[h] = true
		gh[h] = true
	}
	return shot{
		ISO:   iso,
		Human: "Fri, 20 Nov 2026",
		Group: bookingGroup{Venue: venue, SubVenue: sub, ReboksActivity: act, Priority: prio, Hours: gh},
		IDs:   model.ReboksIDs{ActivityID: "266", VenueID: "6", SubVenueID: subID},
		Wanted: w,
	}
}

func TestMergeVenueShots_emptySwitchIsIdentity(t *testing.T) {
	in := []shot{
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19, 20),
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 5", "53", 4, 19, 20),
	}
	out := mergeVenueShots(in, map[string]bool{})
	if len(out) != 2 || len(out[0].Members) != 0 || len(out[1].Members) != 0 {
		t.Fatalf("empty switch changed the shots: %+v", out)
	}
}

func TestMergeVenueShots_mergesListedVenueKeepsPosition(t *testing.T) {
	in := []shot{
		vshot(testISO, "Kent Ridge - Stadium", "Stadium Field No 1 (Halls/RCs)", "Stadium Field 1", "62", 0, 19),
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19, 20),
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 5", "53", 4, 19, 20),
		vshot(testISO, "Kent Ridge - Squash Courts", "Squash Court 1-4 (Halls/RCs)", "Squash Court 1", "141", 5, 17),
	}
	out := mergeVenueShots(in, map[string]bool{tennisVenue: true})
	if len(out) != 3 {
		t.Fatalf("got %d shots, want 3 (stadium, one tennis venue shot, squash)", len(out))
	}
	if out[0].Group.SubVenue != "Stadium Field 1" || out[2].Group.SubVenue != "Squash Court 1" {
		t.Fatalf("other venues moved or changed: %+v", out)
	}
	v := out[1]
	if len(v.Members) != 2 || v.Group.Venue != tennisVenue || v.Group.ReboksActivity != tennisAct || v.Group.Priority != 4 {
		t.Fatalf("venue shot = %+v", v)
	}
	if v.IDs.SubVenueID != "" || v.IDs.ActivityID != "266" || v.IDs.VenueID != "6" {
		t.Fatalf("venue shot IDs = %+v, want empty subvenue id", v.IDs)
	}
	if v.Fallback != "732|266|6|2026-11-20|2026-11-20||5|||" {
		t.Fatalf("fallback params = %q", v.Fallback)
	}
}

func TestMergeVenueShots_leavesSingleCourtAndOtherActivities(t *testing.T) {
	in := []shot{
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19),
		vshot(testISO, tennisVenue, "Tennis (Halls/RCs) - After Hours (Start 9.30pm)", "Tennis Court 5", "53", 4, 21),
	}
	out := mergeVenueShots(in, map[string]bool{tennisVenue: true})
	if len(out) != 2 || len(out[0].Members) != 0 || len(out[1].Members) != 0 {
		t.Fatalf("merged a single-court group or across activities: %+v", out)
	}
}

func TestMergeVenueShots_groupsPerDate(t *testing.T) {
	in := []shot{
		vshot("2026-11-20", tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19),
		vshot("2026-11-20", tennisVenue, tennisAct, "Tennis Court 5", "53", 4, 19),
		vshot("2026-11-19", tennisVenue, tennisAct, "Tennis Court 4", "52", 14, 19),
		vshot("2026-11-19", tennisVenue, tennisAct, "Tennis Court 5", "53", 14, 19),
	}
	out := mergeVenueShots(in, map[string]bool{tennisVenue: true})
	if len(out) != 2 || out[0].ISO != "2026-11-20" || out[1].ISO != "2026-11-19" || len(out[0].Members) != 2 || len(out[1].Members) != 2 {
		t.Fatalf("got %+v, want one venue shot per date", out)
	}
}

func TestMergeVenueShots_membersShareWanted(t *testing.T) {
	a := vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19, 20)
	b := vshot(testISO, tennisVenue, tennisAct, "Tennis Court 5", "53", 4, 19, 20)
	out := mergeVenueShots([]shot{a, b}, map[string]bool{tennisVenue: true})
	delete(out[0].Members[0].Wanted, 19)
	if a.Wanted[19] {
		t.Fatal("crossing an hour off a member did not reach the original shot's Wanted")
	}
}

func TestMergeVenueShots_doesNotReMergeVenueShots(t *testing.T) {
	a := vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19)
	b := vshot(testISO, tennisVenue, tennisAct, "Tennis Court 5", "53", 4, 19)
	once := mergeVenueShots([]shot{a, b}, map[string]bool{tennisVenue: true})
	twice := mergeVenueShots(once, map[string]bool{tennisVenue: true})
	if len(twice) != 1 || len(twice[0].Members) != 2 {
		t.Fatalf("second merge changed the venue shot: %+v", twice)
	}
}

func TestUnmatchedVenues_reportsTypos(t *testing.T) {
	byISO := map[string][]shot{testISO: {vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19)}}
	got := unmatchedVenues(map[string]bool{tennisVenue: true, "Kent Ridge - outdoor tennis courts": true}, byISO)
	if len(got) != 1 || got[0] != "Kent Ridge - outdoor tennis courts" {
		t.Fatalf("got %v, want only the mis-cased name", got)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/booking/ -run 'MergeVenueShots|UnmatchedVenues' -v`
Expected: build failure, `undefined: mergeVenueShots` / `shot has no field Members`.

- [ ] **Step 3: Write minimal implementation**

In `internal/booking/shots.go`, add the field to `shot` (after `Wanted`):

```go
	// Members is set only on a venue shot (see mergeVenueShots): the per-court
	// shots it searches and books for in one request. Their Wanted maps are the
	// same maps as the original shots', so crossing an hour off here is visible
	// everywhere else (collectMissedShots, requeueUncheckedOut, the summary).
	Members []shot
```

Append to `internal/booking/venue.go` (and extend its import block to include `"sort"` and `"github.com/ShearesWeb/reboks-booking/internal/reboks"`):

```go
// mergeVenueShots replaces each same-date, same-venue, same-activity group of
// per-court shots for a switched-on venue with ONE venue shot, placed where the
// group's first shot was (so priority order is unchanged). Groups of one, other
// venues, and shots that are already venue shots pass through untouched. An
// empty switch returns shots as-is.
func mergeVenueShots(shots []shot, venues map[string]bool) []shot {
	if len(venues) == 0 {
		return shots
	}
	type key struct{ iso, venue, activity string }
	keyOf := func(sh shot) key { return key{sh.ISO, sh.Group.Venue, sh.Group.ReboksActivity} }
	eligible := func(sh shot) bool { return venues[sh.Group.Venue] && len(sh.Members) == 0 }
	groups := map[key][]shot{}
	for _, sh := range shots {
		if eligible(sh) {
			groups[keyOf(sh)] = append(groups[keyOf(sh)], sh)
		}
	}
	out := make([]shot, 0, len(shots))
	emitted := map[key]bool{}
	for _, sh := range shots {
		k := keyOf(sh)
		if !eligible(sh) || len(groups[k]) < 2 {
			out = append(out, sh)
			continue
		}
		if emitted[k] {
			continue
		}
		emitted[k] = true
		out = append(out, newVenueShot(groups[k]))
	}
	return out
}

// newVenueShot builds the venue shot for a group of per-court shots: same date,
// venue and activity; the lowest member priority; the members' ids with an
// EMPTY subvenue id (REBOKS then returns every court); and the matching
// blank-court add-to-cart params as the fallback token.
func newVenueShot(members []shot) shot {
	first := members[0]
	ids := first.IDs
	ids.SubVenueID = ""
	g := bookingGroup{Venue: first.Group.Venue, ReboksActivity: first.Group.ReboksActivity, Priority: first.Group.Priority}
	for _, m := range members[1:] {
		if m.Group.Priority < g.Priority {
			g.Priority = m.Group.Priority
		}
	}
	return shot{
		Date:     first.Date,
		Group:    g,
		Human:    first.Human,
		ISO:      first.ISO,
		IDs:      ids,
		Fallback: reboks.BuildParams(ids, first.ISO, first.ISO),
		Members:  members,
	}
}

// unmatchedVenues lists switched-on venues that no scheduled shot uses — almost
// always a typo or wrong case in REBOKS_VENUE_SEARCH, which would otherwise
// silently keep that venue on per-court searches.
func unmatchedVenues(venues map[string]bool, shotsByISO map[string][]shot) []string {
	used := map[string]bool{}
	for _, shots := range shotsByISO {
		for _, sh := range shots {
			used[sh.Group.Venue] = true
		}
	}
	var out []string
	for v := range venues {
		if !used[v] {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/booking/ -run 'MergeVenueShots|UnmatchedVenues|VenueSearchVenues' -v`
Expected: all PASS. Then `go test ./internal/booking/` — all existing tests still PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/booking/shots.go internal/booking/venue.go internal/booking/venue_test.go
git commit -m "feat(booking): group per-court shots into venue shots for switched-on venues"
```

---

### Task 3: Court-aware in-window filter

**Files:**
- Modify: `internal/booking/rows.go`
- Modify: `internal/booking/rows_test.go`

**Interfaces:**
- Consumes: `hourOf` (existing, `rows.go`).
- Produces: `func inWindowRowsBySub(slots []model.Slot, wantedBySub map[string]map[int]bool) []model.Slot`

- [ ] **Step 1: Write the failing tests**

Append to `internal/booking/rows_test.go` (add `"github.com/ShearesWeb/reboks-booking/internal/model"` to its imports if not already present):

```go
func TestInWindowRowsBySub_keepsOnlyMemberCourtsAtWantedHours(t *testing.T) {
	slots := []model.Slot{
		{RowNum: 1, SubVenue: "Tennis Court 4", TimeFrom: "7:00 pm"},
		{RowNum: 2, SubVenue: "Tennis Court 4", TimeFrom: "8:00 pm"},
		{RowNum: 3, SubVenue: "Tennis Court 5", TimeFrom: "7:00 pm"},
		{RowNum: 4, SubVenue: "Tennis Court 9", TimeFrom: "7:00 pm"},  // not a member
		{RowNum: 5, SubVenue: "Tennis Court 5", TimeFrom: "9:30 pm"},  // off the hour
		{RowNum: 6, SubVenue: "Tennis Court 5", TimeFrom: "10:00 am"}, // not wanted
	}
	wanted := map[string]map[int]bool{
		"Tennis Court 4": {19: true, 20: true},
		"Tennis Court 5": {19: true, 20: true, 21: true},
	}
	got := inWindowRowsBySub(slots, wanted)
	var rows []int
	for _, s := range got {
		rows = append(rows, s.RowNum)
	}
	if len(rows) != 3 || rows[0] != 1 || rows[1] != 2 || rows[2] != 3 {
		t.Fatalf("kept rows %v, want [1 2 3]", rows)
	}
}

// Switching a venue off must be a true rollback: for a single court, the
// court-aware filter selects exactly what today's per-court filter selects.
func TestInWindowRowsBySub_matchesPerCourtFilterForOneCourt(t *testing.T) {
	slots := []model.Slot{
		{RowNum: 1, SubVenue: "Stadium Field 1", Date: "2026-11-27", TimeFrom: "9:00 pm"},
		{RowNum: 2, SubVenue: "Stadium Field 1", Date: "2026-11-28", TimeFrom: "10:00 pm"},
		{RowNum: 3, SubVenue: "Stadium Field 1", Date: "2026-11-27", TimeFrom: "7:00 am"},
		{RowNum: 4, SubVenue: "Stadium Field 1", Date: "2026-11-27", TimeFrom: "9:30 pm"},
	}
	wanted := map[int]bool{21: true, 22: true}
	a := inWindowRows(slots, wanted)
	b := inWindowRowsBySub(slots, map[string]map[int]bool{"Stadium Field 1": wanted})
	if len(a) != len(b) {
		t.Fatalf("per-court kept %d rows, court-aware kept %d", len(a), len(b))
	}
	for i := range a {
		if a[i].RowNum != b[i].RowNum {
			t.Fatalf("row %d differs: per-court %d vs court-aware %d", i, a[i].RowNum, b[i].RowNum)
		}
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/booking/ -run InWindowRowsBySub -v`
Expected: build failure, `undefined: inWindowRowsBySub`.

- [ ] **Step 3: Write minimal implementation**

Append to `internal/booking/rows.go`:

```go
// inWindowRowsBySub is inWindowRows for a venue search that returns every
// court: a row is kept only if its court is one we asked for AND its real start
// hour is on the hour and still wanted by that court. Like inWindowRows it does
// not filter by date, so a single-court call selects exactly what the per-court
// path selects.
func inWindowRowsBySub(slots []model.Slot, wantedBySub map[string]map[int]bool) []model.Slot {
	out := make([]model.Slot, 0, len(slots))
	for _, s := range slots {
		h, onHour, err := hourOf(s.TimeFrom)
		if err == nil && onHour && wantedBySub[s.SubVenue][h] {
			out = append(out, s)
		}
	}
	return out
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/booking/ -run 'InWindowRows' -v`
Expected: all PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/booking/rows.go internal/booking/rows_test.go
git commit -m "feat(booking): court-aware in-window filter for venue searches"
```

---

### Task 4: Report broken search pages

**Files:**
- Modify: `internal/booking/fire.go` (`searchWithCaptcha`)
- Modify: `internal/booking/fire_test.go`

**Interfaces:**
- Consumes: nothing new.
- Produces: `func searchWithCaptchaPage(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL string) (slots []reboksSlot, paramsToken string, broken bool, err error)` — `broken` is true when the response has no rows, no `#params`, and is not a booking page. `searchWithCaptcha` keeps its exact signature and behaviour.

- [ ] **Step 1: Write the failing tests**

Append to `internal/booking/fire_test.go`:

```go
func TestSearchWithCaptchaPage_flagsBrokenPage(t *testing.T) {
	f := &fakeSearcher{searchHTML: `""`}
	_, _, broken, err := searchWithCaptchaPage(context.Background(), f, noopSolver{}, "/search?x=1")
	if err != nil || !broken {
		t.Fatalf("broken=%v err=%v, want broken=true for an empty body", broken, err)
	}
}

func TestSearchWithCaptchaPage_validEmptyBookingPageIsNotBroken(t *testing.T) {
	f := &fakeSearcher{searchHTML: `<html><select name="group_activity_filter"></select><table></table></html>`}
	slots, _, broken, err := searchWithCaptchaPage(context.Background(), f, noopSolver{}, "/search?x=1")
	if err != nil || broken || len(slots) != 0 {
		t.Fatalf("broken=%v rows=%d err=%v, want a valid page with no slots", broken, len(slots), err)
	}
}

func TestSearchWithCaptchaPage_pageWithRowsIsNotBroken(t *testing.T) {
	f := &fakeSearcher{searchHTML: oneRowSearchHTML}
	slots, params, broken, err := searchWithCaptchaPage(context.Background(), f, noopSolver{}, "/search?x=1")
	if err != nil || broken || len(slots) != 1 || params == "" {
		t.Fatalf("broken=%v rows=%d params=%q err=%v", broken, len(slots), params, err)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/booking/ -run SearchWithCaptchaPage -v`
Expected: build failure, `undefined: searchWithCaptchaPage`.

- [ ] **Step 3: Implement (mechanical transform)**

In `internal/booking/fire.go`:

1. Rename `func searchWithCaptcha(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL string) (slots []reboksSlot, paramsToken string, err error) {` to:

```go
func searchWithCaptchaPage(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL string) (slots []reboksSlot, paramsToken string, broken bool, err error) {
```

2. Inside that function only, change every `return nil, "", X` to `return nil, "", false, X` (six sites today: the `ctx.Done()` select, the `GetHTML` error, the captcha-loop `cerr`, the `captcha solve` error, the `PostHTML` error, and `captcha still present`).

3. Replace the function's tail — from `s, tok := reboks.ParseSearchResults(html)` to the closing `return s, tok, nil` — with:

```go
	s, tok := reboks.ParseSearchResults(html)
	// No rows AND no #params: distinguish a genuine no-availability result (still a
	// valid booking page — normal for courts that don't offer this activity
	// directly, e.g. tennis 1-3 / squash 4) from an actual interstitial / markup
	// change (login, error, an empty "" body). Only the latter is "broken".
	broken = len(s) == 0 && tok == "" && !reboks.IsGroupBookingPage(html)
	if broken {
		log.Printf("  search %s: no rows, no #params, and not a booking page — possible interstitial or markup change", searchURL)
	}
	return s, tok, broken, nil
}

// searchWithCaptcha is searchWithCaptchaPage for callers that do not care
// whether the page was broken (the per-court path treats it as no rows).
func searchWithCaptcha(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL string) (slots []reboksSlot, paramsToken string, err error) {
	s, tok, _, err := searchWithCaptchaPage(ctx, sr, solver, searchURL)
	return s, tok, err
```

(The final `}` of the wrapper is the function's existing closing brace.)

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/booking/ -v -run 'SearchWithCaptcha|FireGroup'` then `go test ./internal/booking/`
Expected: all PASS, including every existing test, unmodified.

- [ ] **Step 5: Commit**

```bash
git add internal/booking/fire.go internal/booking/fire_test.go
git commit -m "refactor(booking): searchWithCaptchaPage reports broken (non-booking) pages"
```

---

### Task 5: Firing a venue shot

**Files:**
- Modify: `internal/booking/venue.go`
- Modify: `internal/booking/venue_test.go`

**Interfaces:**
- Consumes: `searchWithCaptchaPage` (Task 4), `inWindowRowsBySub` (Task 3), `buildResultToken`, `logFireDiag`, `hourOf` (existing), `shot.Members` (Task 2).
- Produces:
  - `type venueResult struct { Added map[string]map[int]bool; Parsed, Posted int }`
  - `func fireVenueGroup(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL, fallbackParams string, members []shot, dryRun bool) (venueResult, error)`
  - `func applyVenueAdds(members []shot, added map[string]map[int]bool) (done bool)`

- [ ] **Step 1: Write the failing tests**

Append to `internal/booking/venue_test.go` (extend imports to include `"context"`, `"sync/atomic"`):

```go
// scriptedSearcher returns pages[i] on the i-th search (the last page repeats)
// and records the add-to-cart call.
type scriptedSearcher struct {
	fakeSearcher
	pages     []string
	gets      int
	addOK     bool
	addResult string
	addParams string
}

func (s *scriptedSearcher) GetHTML(path string) (string, error) {
	p := s.pages[len(s.pages)-1]
	if s.gets < len(s.pages) {
		p = s.pages[s.gets]
	}
	s.gets++
	return p, nil
}

func (s *scriptedSearcher) AddToCart(result, params string) (bool, error) {
	atomic.AddInt32(&s.addCalls, 1)
	s.addResult, s.addParams = result, params
	return s.addOK, nil
}

// Row 4 is a court we did not ask for; row 5 is a 9:30pm (off the hour) start.
const tennisVenueHTML = `<html><body>
<select name="group_activity_filter"></select>
<input type="hidden" id="params" value="732|266|6|2026-11-20|2026-11-20||5|||"/>
<table>
<tr><td>1</td><td>Kent Ridge - Outdoor Tennis Courts</td><td>Tennis Court 4</td><td>2026-11-20</td><td>7:00 pm</td><td>8:00 pm</td></tr>
<tr><td>2</td><td>Kent Ridge - Outdoor Tennis Courts</td><td>Tennis Court 4</td><td>2026-11-20</td><td>8:00 pm</td><td>9:00 pm</td></tr>
<tr><td>3</td><td>Kent Ridge - Outdoor Tennis Courts</td><td>Tennis Court 5</td><td>2026-11-20</td><td>7:00 pm</td><td>8:00 pm</td></tr>
<tr><td>4</td><td>Kent Ridge - Outdoor Tennis Courts</td><td>Tennis Court 9</td><td>2026-11-20</td><td>7:00 pm</td><td>8:00 pm</td></tr>
<tr><td>5</td><td>Kent Ridge - Outdoor Tennis Courts</td><td>Tennis Court 5</td><td>2026-11-20</td><td>9:30 pm</td><td>10:30 pm</td></tr>
</table></body></html>`

const emptyBookingPageHTML = `<html><select name="group_activity_filter"></select><table></table></html>`

func tennisMembers() []shot {
	return []shot{
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19, 20),
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 5", "53", 4, 19, 20),
	}
}

func TestFireVenueGroup_oneSearchOneAddAcrossCourts(t *testing.T) {
	s := &scriptedSearcher{pages: []string{tennisVenueHTML}, addOK: true}
	res, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false)
	if err != nil {
		t.Fatal(err)
	}
	if s.gets != 1 || s.addCalls != 1 {
		t.Fatalf("searches=%d adds=%d, want exactly 1 and 1", s.gets, s.addCalls)
	}
	if s.addResult != "1|2|3" {
		t.Fatalf("add result %q, want \"1|2|3\" (never the unwanted court or the 9:30pm row)", s.addResult)
	}
	if s.addParams != "732|266|6|2026-11-20|2026-11-20||5|||" {
		t.Fatalf("add params %q, want the server's blank-court token", s.addParams)
	}
	if !res.Added["Tennis Court 4"][19] || !res.Added["Tennis Court 4"][20] || !res.Added["Tennis Court 5"][19] || res.Added["Tennis Court 5"][20] {
		t.Fatalf("added = %v", res.Added)
	}
	if res.Parsed != 5 || res.Posted != 3 {
		t.Fatalf("parsed=%d posted=%d, want 5 and 3", res.Parsed, res.Posted)
	}
}

func TestFireVenueGroup_retriesOnceOnBrokenPage(t *testing.T) {
	s := &scriptedSearcher{pages: []string{`""`, tennisVenueHTML}, addOK: true}
	if _, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false); err != nil {
		t.Fatal(err)
	}
	if s.gets != 2 || s.addCalls != 1 {
		t.Fatalf("searches=%d adds=%d, want one retry then one add", s.gets, s.addCalls)
	}
}

func TestFireVenueGroup_doesNotRetryValidEmptyPage(t *testing.T) {
	s := &scriptedSearcher{pages: []string{emptyBookingPageHTML, tennisVenueHTML}, addOK: true}
	res, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false)
	if err != nil || s.gets != 1 || s.addCalls != 0 || res.Added != nil {
		t.Fatalf("err=%v searches=%d adds=%d added=%v, want one search and nothing added", err, s.gets, s.addCalls, res.Added)
	}
}

func TestFireVenueGroup_brokenTwiceIsError(t *testing.T) {
	s := &scriptedSearcher{pages: []string{`""`, `""`}, addOK: true}
	_, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false)
	if err == nil || s.gets != 2 || s.addCalls != 0 {
		t.Fatalf("err=%v searches=%d adds=%d, want an error after exactly one retry and no add", err, s.gets, s.addCalls)
	}
}

func TestFireVenueGroup_addNotOKAddsNothing(t *testing.T) {
	s := &scriptedSearcher{pages: []string{tennisVenueHTML}, addOK: false}
	res, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), false)
	if err == nil || res.Added != nil || s.addCalls != 1 {
		t.Fatalf("err=%v added=%v adds=%d, want an error, nothing added, no retry", err, res.Added, s.addCalls)
	}
}

func TestFireVenueGroup_dryRunNeverAdds(t *testing.T) {
	s := &scriptedSearcher{pages: []string{tennisVenueHTML}, addOK: true}
	res, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", tennisMembers(), true)
	if err != nil || s.addCalls != 0 || res.Added != nil || res.Posted != 3 {
		t.Fatalf("err=%v adds=%d added=%v posted=%d", err, s.addCalls, res.Added, res.Posted)
	}
}

// A retry or the second pass re-fires a partly booked venue shot: only hours
// still wanted may be sent.
func TestFireVenueGroup_sendsOnlyStillWantedHours(t *testing.T) {
	m := tennisMembers()
	delete(m[0].Wanted, 19) // Court 4 19:00 already booked
	s := &scriptedSearcher{pages: []string{tennisVenueHTML}, addOK: true}
	if _, err := fireVenueGroup(context.Background(), s, noopSolver{}, "/search?x=1", "fallback", m, false); err != nil {
		t.Fatal(err)
	}
	if s.addResult != "2|3" {
		t.Fatalf("add result %q, want \"2|3\"", s.addResult)
	}
}

func TestApplyVenueAdds_crossesOffPerCourt(t *testing.T) {
	m := tennisMembers()
	done := applyVenueAdds(m, map[string]map[int]bool{"Tennis Court 4": {19: true, 20: true}, "Tennis Court 5": {19: true}})
	if done || len(m[0].Wanted) != 0 || len(m[1].Wanted) != 1 || !m[1].Wanted[20] {
		t.Fatalf("done=%v wanted4=%v wanted5=%v", done, m[0].Wanted, m[1].Wanted)
	}
	if !applyVenueAdds(m, map[string]map[int]bool{"Tennis Court 5": {20: true}}) {
		t.Fatal("want done once every member's Wanted is empty")
	}
}

func TestApplyVenueAdds_duplicateCourtBothCrossedOff(t *testing.T) {
	m := []shot{
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19),
		vshot(testISO, tennisVenue, tennisAct, "Tennis Court 4", "52", 4, 19),
	}
	if !applyVenueAdds(m, map[string]map[int]bool{"Tennis Court 4": {19: true}}) {
		t.Fatalf("both duplicate members must be crossed off: %v %v", m[0].Wanted, m[1].Wanted)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/booking/ -run 'FireVenueGroup|ApplyVenueAdds' -v`
Expected: build failure, `undefined: fireVenueGroup` / `applyVenueAdds`.

- [ ] **Step 3: Write minimal implementation**

Append to `internal/booking/venue.go` (extend imports with `"context"`, `"fmt"`, `"log"`, and `"github.com/ShearesWeb/reboks-booking/internal/notify"`):

```go
// venueResult is what one venue search did: hours put in the cart per court,
// and the parse shape for the venue-search log line.
type venueResult struct {
	Added  map[string]map[int]bool // sub-venue -> hours added to the cart
	Parsed int
	Posted int
}

// fireVenueGroup books a venue shot's members with ONE search (court filter
// empty) and ONE add-to-cart. A response that is not a booking page at all is
// retried once; a valid page with no free slots is not. A non-OK add is not
// retried (it may have partly landed; checkout's prune reconciles the cart).
// In dry-run it searches and logs but never adds.
func fireVenueGroup(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL, fallbackParams string, members []shot, dryRun bool) (venueResult, error) {
	slots, serverParams, broken, err := searchWithCaptchaPage(ctx, sr, solver, searchURL)
	if err == nil && broken {
		slots, serverParams, broken, err = searchWithCaptchaPage(ctx, sr, solver, searchURL)
	}
	if err != nil {
		return venueResult{}, err
	}
	wantedBySub := make(map[string]map[int]bool, len(members))
	for _, m := range members {
		w := wantedBySub[m.Group.SubVenue]
		if w == nil {
			w = map[int]bool{}
			wantedBySub[m.Group.SubVenue] = w
		}
		for h := range m.Wanted {
			w[h] = true
		}
	}
	inWin := inWindowRowsBySub(slots, wantedBySub)
	result := buildResultToken(inWin)
	params := serverParams
	if params == "" {
		params = fallbackParams
	}
	logFireDiag(searchURL, slots, inWin, result, params)
	res := venueResult{Parsed: len(slots), Posted: len(inWin)}
	if broken {
		return res, fmt.Errorf("venue search: response was not a booking page after one retry")
	}
	if len(inWin) == 0 || dryRun {
		return res, nil
	}
	ok, err := sr.AddToCart(result, params)
	if err != nil {
		return res, err
	}
	if !ok {
		return res, fmt.Errorf("add to cart: non-OK response")
	}
	res.Added = map[string]map[int]bool{}
	for _, s := range inWin {
		if h, onHour, herr := hourOf(s.TimeFrom); herr == nil && onHour {
			if res.Added[s.SubVenue] == nil {
				res.Added[s.SubVenue] = map[int]bool{}
			}
			res.Added[s.SubVenue][h] = true
		}
	}
	return res, nil
}

// applyVenueAdds crosses each added hour off every member for that court, logs
// the per-court line in the same format as the per-court path, and reports
// whether every member is now fully booked.
func applyVenueAdds(members []shot, added map[string]map[int]bool) (done bool) {
	done = true
	for _, m := range members {
		n := 0
		for h := range added[m.Group.SubVenue] {
			if m.Wanted[h] {
				delete(m.Wanted, h)
				n++
			}
		}
		if n > 0 {
			log.Printf("  %s %s: added %d hour(s), %d still wanted", m.Group.SubVenue, m.ISO, n, len(m.Wanted))
		}
		if len(m.Wanted) > 0 {
			done = false
		}
	}
	return done
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/booking/ -run 'FireVenueGroup|ApplyVenueAdds' -v` then `go test ./internal/booking/`
Expected: all PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/booking/venue.go internal/booking/venue_test.go
git commit -m "feat(booking): fire a venue shot with one search and one multi-court add"
```

---

### Task 6: Wire it into the run

**Files:**
- Modify: `internal/booking/run.go` (`Run`: before the `fireShot` closure, inside it, the fire loop, and the second-pass call)

**Interfaces:**
- Consumes: `venueSearchVenues`, `unmatchedVenues`, `mergeVenueShots` (Tasks 1–2), `fireVenueGroup`, `applyVenueAdds` (Task 5).
- Produces: runtime behaviour only.

- [ ] **Step 1: Read the switch once and warn on typos**

In `Run`, immediately before the line `fireShot := func(sh shot) bool {`, insert:

```go
	venues := venueSearchVenues()
	if len(venues) > 0 {
		names := make([]string, 0, len(venues))
		for v := range venues {
			names = append(names, v)
		}
		sort.Strings(names)
		log.Printf("venue-search: one search per venue for %q", names)
		for _, v := range unmatchedVenues(venues, shotsByISO) {
			log.Printf("venue-search: %q is switched on but no scheduled group uses it (typo or wrong case?)", v)
		}
	}
	fireAt := FireTimestamp(now, s.FireTime)
```

(Add `"sort"` to `run.go`'s imports if it is not already there.)

- [ ] **Step 2: Fire venue shots**

As the first statement inside `fireShot := func(sh shot) bool {`, insert:

```go
		if len(sh.Members) > 0 {
			searchURL := reboks.BuildSearchURL(s, sh.IDs, sh.Human, sh.Human, c.CSRF())
			res, ferr := fireVenueGroup(ctx, c, solver, searchURL, sh.Fallback, sh.Members, dryRun)
			log.Printf("  venue-search [%s %s]: %d court(s), parsed %d row(s), posting %d, +%.1fs after fire",
				sh.Group.Venue, sh.ISO, len(sh.Members), res.Parsed, res.Posted, time.Since(fireAt).Seconds())
			if ferr != nil {
				log.Printf("  %s %s: %v", sh.Group.Venue, sh.ISO, ferr)
				return false
			}
			if applyVenueAdds(sh.Members, res.Added) {
				return true
			}
			return dryRun || sh.ISO != targetISO
		}
```

- [ ] **Step 3: Merge before each date fires and before the second pass**

In the fire loop, change `fireDate(shots, fireShot, retries)` to:

```go
		fireDate(mergeVenueShots(shots, venues), fireShot, retries)
```

In the second-pass block, change:

```go
			if bookings2, serr := secondPass(ctx, c, missed, fireShot, checkoutRemark, idBySlot); serr != nil {
```

to:

```go
			if bookings2, serr := secondPass(ctx, c, mergeVenueShots(missed, venues), fireShot, checkoutRemark, idBySlot); serr != nil {
```

- [ ] **Step 4: Verify the whole suite**

Run: `gofmt -l internal/booking/venue.go internal/booking/venue_test.go internal/booking/run.go internal/booking/rows.go internal/booking/shots.go && go vet ./... && go test ./...`
Expected: no gofmt output for these files, vet clean, all packages PASS.

- [ ] **Step 5: End-to-end dry run against live REBOKS (off-peak only)**

Only outside 08:50–10:05 and 11:50–12:10 SGT. Read-only (`--dry-run` never adds, `--no-db` skips the database):

```bash
REBOKS_VENUE_SEARCH="Kent Ridge - Outdoor Tennis Courts" FIRE_TIME="00:00:01" \
  go run ./cmd/reboks book --dry-run --no-db 2>&1 | grep -E "venue-search|act=266" | head
```

Expected:
- `venue-search: one search per venue for ["Kent Ridge - Outdoor Tennis Courts"]`
- exactly **one** tennis `fire-diag [act=266 ven=6 sub=]` line per fired date (empty `sub=`), and no per-court `act=266 ... sub=5x` fire-diag lines;
- one `venue-search [Kent Ridge - Outdoor Tennis Courts <date>]: 13 court(s), parsed N row(s), posting K, +X.Xs after fire` line (13 if all courts are scheduled that weekday).

Then run the same command without `REBOKS_VENUE_SEARCH` and confirm the per-court `act=266 ... sub=49..61` lines return (switch off ⇒ old behaviour).

- [ ] **Step 6: Commit**

```bash
git add internal/booking/run.go
git commit -m "feat(booking): wire one-search-per-venue into the fire and second pass"
```

---

### Task 7: Switch tennis on in prod

**Files:**
- Modify: `infra/ecs.tf` (bot container `environment` list)

**Interfaces:**
- Consumes: the `REBOKS_VENUE_SEARCH` switch (Task 1).
- Produces: prod runs with tennis merged after the next deploy.

- [ ] **Step 1: Add the variable**

In `infra/ecs.tf`, directly after the line `{ name = "REBOKS_FIRE_WARM_COUNT", value = "0" },`, insert:

```hcl
        # One search per venue (docs/superpowers/specs/2026-09-29-one-search-per-venue-design.md):
        # these venues' courts are searched with ONE empty-court-filter search and
        # booked with ONE add-to-cart. Empty = per-court everywhere (rollback).
        { name = "REBOKS_VENUE_SEARCH", value = "Kent Ridge - Outdoor Tennis Courts" },
```

- [ ] **Step 2: Validate**

Run: `cd infra && terraform fmt -check ecs.tf && terraform validate && terraform init -backend-config=config/prd.tfbackend -input=false >/dev/null && terraform plan -var-file=config/prd.tfvars -input=false -no-color | grep -E "^  # |^Plan:"`
Expected: fmt clean, validate passes; plan shows the task definition being replaced/updated to add the variable. (The `aws_security_group.task` in-place update is known pre-existing drift — ignore it.)

- [ ] **Step 3: Commit**

```bash
git add infra/ecs.tf
git commit -m "feat(infra): switch tennis to one search per venue"
```
