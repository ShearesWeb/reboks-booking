package booking

import (
	"context"
	"testing"
	"time"
)

func TestCalcTargetDate_addsWindowDaysAtSGTMidnight(t *testing.T) {
	loc := sgt()
	// 2026-05-24 14:37 SGT -> +62 days -> 2026-07-25 00:00 SGT
	now := time.Date(2026, 5, 24, 14, 37, 12, 0, loc)
	got := CalcTargetDate(now, 62)
	want := time.Date(2026, 7, 25, 0, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("CalcTargetDate = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
	if got.Location().String() != "Asia/Singapore" {
		t.Fatalf("location = %s, want Asia/Singapore", got.Location())
	}
}

func TestCalcTargetDate_normalizesUTCInputToSGTWallClock(t *testing.T) {
	// 2026-05-24 23:30 UTC == 2026-05-25 07:30 SGT, so target is +62 from the 25th.
	now := time.Date(2026, 5, 24, 23, 30, 0, 0, time.UTC)
	got := CalcTargetDate(now, 62)
	want := time.Date(2026, 7, 26, 0, 0, 0, 0, sgt())
	if !got.Equal(want) {
		t.Fatalf("CalcTargetDate(UTC) = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
}

func TestFireTimestamp_todaySGTAtHHMMSS(t *testing.T) {
	loc := sgt()
	now := time.Date(2026, 6, 22, 3, 14, 59, 123, loc)
	got := FireTimestamp(now, "09:00:00")
	want := time.Date(2026, 6, 22, 9, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("FireTimestamp = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
}

func TestFireTimestamp_usesSGTCalendarDayFromUTCNow(t *testing.T) {
	// 2026-06-22 18:00 UTC == 2026-06-23 02:00 SGT -> fire is the 23rd 09:00 SGT.
	now := time.Date(2026, 6, 22, 18, 0, 0, 0, time.UTC)
	got := FireTimestamp(now, "09:00:00")
	want := time.Date(2026, 6, 23, 9, 0, 0, 0, sgt())
	if !got.Equal(want) {
		t.Fatalf("FireTimestamp(UTC) = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
}

func TestFireTimestamp_handlesNoonString(t *testing.T) {
	now := time.Date(2026, 6, 22, 1, 0, 0, 0, sgt())
	got := FireTimestamp(now, "12:00:00")
	if got.Hour() != 12 || got.Minute() != 0 || got.Second() != 0 {
		t.Fatalf("got %02d:%02d:%02d, want 12:00:00", got.Hour(), got.Minute(), got.Second())
	}
}

func TestWaitUntil_returnsImmediatelyWhenPast(t *testing.T) {
	start := time.Now()
	WaitUntil(context.Background(), start.Add(-time.Second))
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("returned in %s, want immediate for past target", elapsed)
	}
}

func TestWaitUntil_blocksUntilTarget(t *testing.T) {
	start := time.Now()
	target := start.Add(150 * time.Millisecond)
	WaitUntil(context.Background(), target)
	elapsed := time.Since(start)
	if elapsed < 140*time.Millisecond {
		t.Fatalf("returned too early after %s, want >= ~150ms", elapsed)
	}
	if elapsed > 400*time.Millisecond {
		t.Fatalf("returned too late after %s", elapsed)
	}
}

func TestWaitUntil_returnsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	WaitUntil(ctx, start.Add(10*time.Second))
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("did not honor cancel; waited %s", elapsed)
	}
}
