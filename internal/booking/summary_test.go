package booking

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestComposeSummaryMessage_failure(t *testing.T) {
	msg := ComposeSummaryMessage(nil, errors.New("login: boom <x>"))
	if !strings.Contains(msg, "failed") {
		t.Fatalf("failure msg missing 'failed': %q", msg)
	}
	// runtime error text must be HTML-escaped (sent with parse_mode=HTML).
	if !strings.Contains(msg, "&lt;x&gt;") {
		t.Fatalf("error text not HTML-escaped: %q", msg)
	}
}

func TestComposeSummaryMessage_dryRun(t *testing.T) {
	msg := ComposeSummaryMessage(&Summary{DryRun: true, Target: "2026-08-25", Dates: 7}, nil)
	if !strings.Contains(msg, "dry-run") {
		t.Fatalf("dry-run msg missing label: %q", msg)
	}
	if strings.Contains(msg, "booked") {
		t.Fatalf("dry-run must not claim a booking: %q", msg)
	}
}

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
	if !strings.Contains(msg, "Tennis Court 3 ×2") {
		t.Fatalf("booked aggregation wrong: %q", msg)
	}
	if !strings.Contains(msg, "Basketball 22 ×1") {
		t.Fatalf("missed court missing: %q", msg)
	}
	// Tennis Court 3 also appears in the Missed section (×1) — the both-sections case
	// (booked ×2 in Booked, missed ×1 in Missed; "×1" only occurs in Missed).
	if !strings.Contains(msg, "Tennis Court 3 ×1") {
		t.Fatalf("court should appear in BOTH sections (missed ×1): %q", msg)
	}
	// Booked section is alphabetical: Tennis Court 3 before Whole USC Sport Halls.
	if strings.Index(msg, "Tennis Court 3 ×2") > strings.Index(msg, "Whole USC Sport Halls") {
		t.Fatalf("booked section not alphabetical: %q", msg)
	}
}

func TestComposeSummaryMessage_sectionCap(t *testing.T) {
	sum := &Summary{
		Target: "2026-08-25", Dates: 7, Total: 100,
		Booked: []BookedSlot{{SubVenue: "Booked Court", Date: "2026-08-25", Hour: 8}},
	}
	// 42 distinct missed courts → capped at 40, with a "…and 2 more courts" tail.
	for i := 0; i < 42; i++ {
		sum.Missed = append(sum.Missed, BookedSlot{SubVenue: fmt.Sprintf("Court %02d", i), Date: "2026-08-25", Hour: 9})
	}
	msg := ComposeSummaryMessage(sum, nil)
	if !strings.Contains(msg, "…and 2 more courts") {
		t.Fatalf("expected cap tail '…and 2 more courts': %q", msg)
	}
	if n := strings.Count(msg, "• Court "); n != 40 {
		t.Fatalf("missed section shows %d court lines, want 40 (capped)", n)
	}
}

func TestComposeSummaryMessage_allBooked(t *testing.T) {
	sum := &Summary{
		Target: "2026-08-25", Dates: 7, Total: 2,
		Booked: []BookedSlot{
			{SubVenue: "Tennis 1", Date: "2026-08-25", Hour: 19},
			{SubVenue: "Tennis 1", Date: "2026-08-25", Hour: 20},
		},
	}
	msg := ComposeSummaryMessage(sum, nil)
	if !strings.Contains(msg, "all of today's slots booked") {
		t.Fatalf("all-booked line missing: %q", msg)
	}
	if strings.Contains(msg, "Missed") {
		t.Fatalf("all-booked must not have a Missed section: %q", msg)
	}
}

func TestComposeSummaryMessage_catchupSection(t *testing.T) {
	// Target day fully won (1/1); two earlier-date slots re-claimed on the same
	// court+date must render as one catch-up line tallied ×2.
	sum := &Summary{
		Target: "2026-08-25", Dates: 7, Total: 1,
		Booked: []BookedSlot{{SubVenue: "Tennis 1", Date: "2026-08-25", Hour: 19}},
		Catchup: []BookedSlot{
			{SubVenue: "Squash 2", Date: "2026-08-20", Hour: 18},
			{SubVenue: "Squash 2", Date: "2026-08-20", Hour: 19},
		},
	}
	msg := ComposeSummaryMessage(sum, nil)
	if !strings.Contains(msg, "1</b>/<b>1") {
		t.Fatalf("rate must stay target-scoped 1/1, not diluted by catch-up: %q", msg)
	}
	if !strings.Contains(msg, "Catch-up") {
		t.Fatalf("missing catch-up section: %q", msg)
	}
	if !strings.Contains(msg, "Squash 2 (2026-08-20) ×2") {
		t.Fatalf("catch-up per court+date line wrong: %q", msg)
	}
}

func TestComposeSummaryMessage_zeroBookedWithCatchup(t *testing.T) {
	// Nothing on the target day, but a released slot re-claimed on an earlier
	// date — the zero-booked message must still surface the catch-up.
	sum := &Summary{
		Target: "2026-08-25", Dates: 7, Total: 10,
		Catchup: []BookedSlot{{SubVenue: "Squash 2", Date: "2026-08-20", Hour: 18}},
	}
	msg := ComposeSummaryMessage(sum, nil)
	if !strings.Contains(msg, "0</b>/<b>10") {
		t.Fatalf("zero-booked should show 0/10: %q", msg)
	}
	if !strings.Contains(msg, "Squash 2 (2026-08-20) ×1") {
		t.Fatalf("zero-booked must still surface catch-up: %q", msg)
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

func TestSummarizeDesired(t *testing.T) {
	// Target day 2026-08-25 has 2 desired (Squash 17, Squash 18). An earlier
	// window date 2026-08-24 has 1 desired (Stadium 19). Total (the rate
	// denominator) must be the TARGET day only = 2, never diluted by back-dates.
	desired := map[slotKey]int{
		{sub: "Stadium Field 1", date: "2026-08-24", hour: 19}: 1,
		{sub: "Squash Court 1", date: "2026-08-25", hour: 17}:  2,
		{sub: "Squash Court 1", date: "2026-08-25", hour: 18}:  2,
	}
	booked := []BookedSlot{
		{SubVenue: "Squash Court 1", Date: "2026-08-25", Hour: 17},  // target day
		{SubVenue: "Stadium Field 1", Date: "2026-08-24", Hour: 19}, // earlier -> catch-up
	}
	total, bookedTarget, missed, catchup := summarizeDesired(desired, booked, "2026-08-25")
	if total != 2 {
		t.Fatalf("total = %d, want 2 (target-day desired only)", total)
	}
	if len(bookedTarget) != 1 || bookedTarget[0].SubVenue != "Squash Court 1" {
		t.Fatalf("bookedTarget = %+v, want 1 (Squash 17 on target)", bookedTarget)
	}
	if len(missed) != 1 || missed[0].Hour != 18 {
		t.Fatalf("missed = %+v, want 1 (Squash 18 on target)", missed)
	}
	if len(catchup) != 1 || catchup[0].SubVenue != "Stadium Field 1" {
		t.Fatalf("catchup = %+v, want 1 (Stadium 19, earlier date)", catchup)
	}
}
