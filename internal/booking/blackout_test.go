package booking

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/config"
)

func day(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02", s, sgt())
	if err != nil {
		panic(err)
	}
	return t
}

func rng(from, to, reason string) config.BlackoutRange {
	return config.BlackoutRange{From: day(from), To: day(to), Reason: reason}
}

func TestFilterBlackout(t *testing.T) {
	window := []time.Time{day("2026-11-27"), day("2026-11-26"), day("2026-11-20"), day("2026-11-19")}
	kept, skipped := filterBlackout(window, []config.BlackoutRange{rng("2026-11-21", "2026-11-27", "exams")})
	if len(kept) != 2 || !kept[0].Equal(day("2026-11-20")) || !kept[1].Equal(day("2026-11-19")) {
		t.Errorf("kept = %v", kept)
	}
	if len(skipped) != 2 || !skipped[0].Date.Equal(day("2026-11-27")) || skipped[0].Reason != "exams" {
		t.Errorf("skipped = %+v", skipped)
	}
}

func TestFilterBlackoutInclusiveBounds(t *testing.T) {
	window := []time.Time{day("2026-11-21"), day("2026-11-22"), day("2026-11-23")}
	kept, skipped := filterBlackout(window, []config.BlackoutRange{rng("2026-11-21", "2026-11-23", "x")})
	if len(kept) != 0 || len(skipped) != 3 {
		t.Errorf("both endpoints must be blacked out: kept=%v skipped=%v", kept, skipped)
	}
}

func TestFilterBlackoutNoRangesKeepsEverythingInOrder(t *testing.T) {
	window := []time.Time{day("2026-11-27"), day("2026-11-26")}
	kept, skipped := filterBlackout(window, nil)
	if len(kept) != 2 || !kept[0].Equal(window[0]) || !kept[1].Equal(window[1]) || len(skipped) != 0 {
		t.Errorf("kept=%v skipped=%v", kept, skipped)
	}
}

func TestFilterBlackoutFirstMatchingRangeWins(t *testing.T) {
	window := []time.Time{day("2026-12-01")}
	_, skipped := filterBlackout(window, []config.BlackoutRange{rng("2026-12-01", "2026-12-02", "first"), rng("2026-11-01", "2026-12-31", "later")})
	if len(skipped) != 1 || skipped[0].Reason != "first" {
		t.Errorf("skipped = %+v", skipped)
	}
}

// A run whose whole window is blacked out exits cleanly BEFORE touching REBOKS
// (a nil client would panic) and without the "no active schedule groups" error.
func TestRunAllDatesBlackedOutExitsCleanly(t *testing.T) {
	s := config.Settings{
		BookingWindowDays: 62,
		CatchupDays:       7,
		BlackoutDates:     []config.BlackoutRange{rng("2000-01-01", "2999-12-31", "test")},
	}
	sum, err := Run(context.Background(), nil, nil, s, nil, nil, t.TempDir(), true)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if sum == nil || !sum.AllBlackedOut {
		t.Fatalf("sum = %+v, want AllBlackedOut", sum)
	}
}

func TestComposeSummaryAllBlackedOut(t *testing.T) {
	msg := ComposeSummaryMessage(&Summary{Target: "2026-12-01", AllBlackedOut: true}, nil)
	if !strings.Contains(msg, "blackout") || strings.Contains(msg, "booked 0") {
		t.Errorf("msg = %q", msg)
	}
}

// The caller decides a fully blacked-out run before any login or DB setup, so
// an outage during finals can't turn a deliberately skipped run into a failure
// (Codex P2 on #55).
func TestBlackedOutSummary(t *testing.T) {
	now := time.Date(2026, 10, 1, 8, 55, 0, 0, sgt())
	all := config.Settings{BookingWindowDays: 62, CatchupDays: 7,
		BlackoutDates: []config.BlackoutRange{rng("2000-01-01", "2999-12-31", "exams")}}
	sum := BlackedOutSummary(now, all, false)
	if sum == nil || !sum.AllBlackedOut || sum.Target != "2026-12-02" {
		t.Fatalf("summary = %+v, want AllBlackedOut for target 2026-12-02", sum)
	}

	partial := all
	partial.BlackoutDates = []config.BlackoutRange{rng("2026-12-01", "2026-12-02", "exams")}
	if sum := BlackedOutSummary(now, partial, false); sum != nil {
		t.Fatalf("summary = %+v, want nil: some window dates are bookable", sum)
	}
}
