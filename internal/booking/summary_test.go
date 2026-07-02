package booking

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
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

func TestSummarizeScheduled_targetDaySplit(t *testing.T) {
	target := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC) // the booking day
	groups := []bookingGroup{
		{SubVenue: "Tennis 1", Hours: map[int]bool{19: true, 20: true}},
		{SubVenue: "Basketball 22", Hours: map[int]bool{9: true}},
	}
	// target-day scheduled = Tennis1@{19,20} (2) + Basketball22@9 (1) = 3
	booked := []BookedSlot{
		{SubVenue: "Tennis 1", Date: "2026-09-02", Hour: 19},     // on target
		{SubVenue: "Basketball 22", Date: "2026-09-02", Hour: 9}, // on target
		{SubVenue: "Tennis 1", Date: "2026-08-28", Hour: 20},     // earlier date → released
	}
	total, bookedTarget, missed, released := summarizeScheduled(groups, target, booked)
	if total != 3 {
		t.Fatalf("total = %d, want 3 (target-day scheduled)", total)
	}
	if len(bookedTarget) != 2 {
		t.Fatalf("bookedTarget = %d, want 2", len(bookedTarget))
	}
	if len(released) != 1 || released[0].SubVenue != "Tennis 1" || released[0].Date != "2026-08-28" {
		t.Fatalf("released = %+v, want 1 (Tennis 1 on 2026-08-28)", released)
	}
	// missed = target scheduled (3) − bookedTarget (2) = 1 → Tennis 1 @20 on target
	if len(missed) != 1 {
		t.Fatalf("missed = %d, want 1", len(missed))
	}
	if len(bookedTarget)+len(missed) != total {
		t.Fatalf("bookedTarget(%d)+missed(%d) != total(%d)", len(bookedTarget), len(missed), total)
	}
	if missed[0].SubVenue != "Tennis 1" || missed[0].Hour != 20 || missed[0].Date != "2026-09-02" {
		t.Fatalf("missed[0] = %+v, want Tennis 1 @20 on target", missed[0])
	}
}

func TestSummarizeScheduled_courtSplitAcrossActivities(t *testing.T) {
	target := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)
	groups := []bookingGroup{
		{SubVenue: "Stadium Field 1", ReboksActivity: "Daytime", Hours: map[int]bool{9: true}},
		{SubVenue: "Stadium Field 1", ReboksActivity: "After Hours", Hours: map[int]bool{21: true}},
	}
	total, bookedTarget, missed, released := summarizeScheduled(groups, target, nil)
	if total != 2 {
		t.Fatalf("total = %d, want 2", total)
	}
	if len(bookedTarget) != 0 || len(released) != 0 {
		t.Fatalf("nothing booked → bookedTarget=%d released=%d, want 0/0", len(bookedTarget), len(released))
	}
	if len(missed) != 2 {
		t.Fatalf("missed = %d, want 2 (nothing booked)", len(missed))
	}
}

func TestComposeSummaryMessage_releasedSection(t *testing.T) {
	sum := &Summary{
		Target: "2026-09-02", Dates: 7, Total: 3,
		Booked: []BookedSlot{{SubVenue: "Tennis 1", Date: "2026-09-02", Hour: 19}},
		Missed: []BookedSlot{{SubVenue: "Tennis 1", Date: "2026-09-02", Hour: 20}},
		Released: []BookedSlot{
			{SubVenue: "Multipurpose Field 3", Date: "2026-08-28", Hour: 21},
			{SubVenue: "Tennis 4", Date: "2026-08-27", Hour: 19},
		},
	}
	msg := ComposeSummaryMessage(sum, nil)
	if !strings.Contains(msg, "for 2026-09-02 (the booking day)") {
		t.Fatalf("header missing booking-day date: %q", msg)
	}
	if !strings.Contains(msg, "Released slots also claimed (2)") {
		t.Fatalf("missing released section: %q", msg)
	}
	if !strings.Contains(msg, "Multipurpose Field 3 (2026-08-28) ×1") {
		t.Fatalf("released line missing court+date: %q", msg)
	}
}

func TestComposeSummaryMessage_zeroBookedWithReleased(t *testing.T) {
	sum := &Summary{
		Target: "2026-09-02", Dates: 7, Total: 92,
		Released: []BookedSlot{{SubVenue: "Tennis 4", Date: "2026-08-27", Hour: 19}},
	}
	msg := ComposeSummaryMessage(sum, nil)
	if !strings.Contains(msg, "0</b>/<b>92") {
		t.Fatalf("should show 0/92 on the day: %q", msg)
	}
	if !strings.Contains(msg, "released slot(s)") || !strings.Contains(msg, "Tennis 4 (2026-08-27) ×1") {
		t.Fatalf("0-booked should still surface released: %q", msg)
	}
	if strings.Contains(msg, "Missed (") {
		t.Fatalf("0-booked must not dump the miss list: %q", msg)
	}
}
