package booking

import (
	"errors"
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
