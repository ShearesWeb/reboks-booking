package booking

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// sgt returns the Asia/Singapore location. The whole booking domain pins this
// zone so a UTC container does not shift the target date or fire wall-clock.
func sgt() *time.Location {
	loc, err := time.LoadLocation("Asia/Singapore")
	if err != nil {
		// SGT has no DST; a fixed +08:00 zone is an exact substitute if the
		// tzdata is missing from the image.
		return time.FixedZone("Asia/Singapore", 8*60*60)
	}
	return loc
}

// CalcTargetDate returns local SGT midnight of (today + windowDays). today is
// derived from now interpreted in SGT, so callers may pass any zone.
func CalcTargetDate(now time.Time, windowDays int) time.Time {
	loc := sgt()
	t := now.In(loc).AddDate(0, 0, windowDays)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// EnumerateDateWindow returns rangeDays consecutive SGT midnights ending at
// target (inclusive), oldest first. For rangeDays=7 the result is
// [target-6 .. target].
func EnumerateDateWindow(target time.Time, rangeDays int) []time.Time {
	loc := sgt()
	t := target.In(loc)
	dates := make([]time.Time, 0, rangeDays)
	for i := rangeDays - 1; i >= 0; i-- {
		d := t.AddDate(0, 0, -i)
		dates = append(dates, time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc))
	}
	return dates
}

// FireTimestamp returns the SGT wall-clock instant of today (the SGT calendar
// day of now) at fireTime ("HH:MM:SS"). A bad string falls back to 09:00:00.
func FireTimestamp(now time.Time, fireTime string) time.Time {
	loc := sgt()
	n := now.In(loc)
	h, m, s := 9, 0, 0
	parts := strings.Split(fireTime, ":")
	if len(parts) == 3 {
		if v, err := strconv.Atoi(parts[0]); err == nil {
			h = v
		}
		if v, err := strconv.Atoi(parts[1]); err == nil {
			m = v
		}
		if v, err := strconv.Atoi(parts[2]); err == nil {
			s = v
		}
	}
	return time.Date(n.Year(), n.Month(), n.Day(), h, m, s, 0, loc)
}

// parseISODate parses "YYYY-MM-DD" as SGT midnight.
func parseISODate(iso string, loc *time.Location) (time.Time, error) {
	return time.ParseInLocation("2006-01-02", iso, loc)
}

// WaitUntil blocks until target, or until ctx is cancelled, whichever first.
// It coarse-sleeps to T-200ms, then CPU busy-spins the final stretch for
// millisecond fire precision (the slot race is won on milliseconds).
func WaitUntil(ctx context.Context, target time.Time) {
	const spin = 200 * time.Millisecond
	remaining := time.Until(target)
	if remaining <= 0 {
		return
	}
	if remaining > spin {
		select {
		case <-time.After(remaining - spin):
		case <-ctx.Done():
			return
		}
	}
	for time.Now().Before(target) {
		select {
		case <-ctx.Done():
			return
		default:
		}
	}
}
