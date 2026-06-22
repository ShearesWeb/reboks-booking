package booking

import (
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

func TestEnumerateDateWindow_oldestFirstTargetLast(t *testing.T) {
	loc := sgt()
	target := time.Date(2026, 7, 10, 0, 0, 0, 0, loc)
	dates := EnumerateDateWindow(target, 7)
	if len(dates) != 7 {
		t.Fatalf("len = %d, want 7", len(dates))
	}
	if got := dates[0].Format("2006-01-02"); got != "2026-07-04" {
		t.Fatalf("dates[0] = %s, want 2026-07-04", got)
	}
	if got := dates[6].Format("2006-01-02"); got != "2026-07-10" {
		t.Fatalf("dates[6] = %s, want 2026-07-10", got)
	}
}

func TestEnumerateDateWindow_rangeOneIsJustTarget(t *testing.T) {
	target := time.Date(2026, 7, 10, 0, 0, 0, 0, sgt())
	dates := EnumerateDateWindow(target, 1)
	if len(dates) != 1 || dates[0].Format("2006-01-02") != "2026-07-10" {
		t.Fatalf("got %v, want single 2026-07-10", dates)
	}
}
