package booking

import (
	"context"
	"log"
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

// BuildWindow returns the dates this run fires, NEWEST FIRST: the target date
// (t-0), then t-1 ... t-catchupDays. The 09:00 wave runs catchupDays=0 (only
// the newly-opened date); the 12:00 catch-up wave runs catchupDays=7 to re-fire
// the trailing week for anything the morning waves missed.
func BuildWindow(target time.Time, catchupDays int) []time.Time {
	window := make([]time.Time, 0, catchupDays+1)
	for i := 0; i <= catchupDays; i++ {
		window = append(window, target.AddDate(0, 0, -i))
	}
	return window
}

// FireTimestamp returns the SGT wall-clock instant of today (the SGT calendar
// day of now) at fireTime ("HH:MM:SS"). The string must parse as a whole; a bad
// value falls back to 09:00:00 with a log line rather than silently merging
// parseable fragments over the default (e.g. "xx:30:00" must not fire at 9:30).
func FireTimestamp(now time.Time, fireTime string) time.Time {
	loc := sgt()
	n := now.In(loc)
	t, err := time.Parse("15:04:05", fireTime)
	if err != nil {
		log.Printf("bad fire time %q (%v) — falling back to 09:00:00", fireTime, err)
		t = time.Date(0, 1, 1, 9, 0, 0, 0, time.UTC)
	}
	return time.Date(n.Year(), n.Month(), n.Day(), t.Hour(), t.Minute(), t.Second(), 0, loc)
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
