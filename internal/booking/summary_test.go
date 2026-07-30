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
	msg := ComposeSummaryMessage(&Summary{Target: "2026-08-25", Dates: 7, Total: 644}, nil)
	if !strings.Contains(msg, "0</b>/<b>644") {
		t.Fatalf("zero-booked should show 0/644: %q", msg)
	}
	if strings.Contains(msg, "Missed (") {
		t.Fatalf("zero-booked must not list misses: %q", msg)
	}
}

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
