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
