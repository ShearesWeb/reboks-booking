package booking

import (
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
