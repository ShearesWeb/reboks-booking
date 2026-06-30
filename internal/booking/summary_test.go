package booking

import (
	"errors"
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
	msg := ComposeSummaryMessage(&Summary{Target: "2026-08-25", Dates: 7}, nil)
	if !strings.Contains(msg, "0") {
		t.Fatalf("zero-booked msg should report 0: %q", msg)
	}
}

func TestComposeSummaryMessage_success(t *testing.T) {
	sum := &Summary{
		Target: "2026-08-25",
		Dates:  7,
		Booked: []BookedSlot{
			{SubVenue: "Tennis Court 3", Date: "2026-08-19", Hour: 19},
			{SubVenue: "Tennis Court 3", Date: "2026-08-19", Hour: 20},
			{SubVenue: "Whole USC Sport Halls", Date: "2026-08-25", Hour: 21},
		},
	}
	msg := ComposeSummaryMessage(sum, nil)
	if !strings.Contains(msg, "3") {
		t.Fatalf("success msg should report total 3: %q", msg)
	}
	if !strings.Contains(msg, "Tennis Court 3") || !strings.Contains(msg, "Whole USC Sport Halls") {
		t.Fatalf("success msg missing court names: %q", msg)
	}
	// Tennis Court 3 has two slots — should be aggregated, not listed twice.
	if strings.Count(msg, "Tennis Court 3") != 1 {
		t.Fatalf("per-court line not aggregated: %q", msg)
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
