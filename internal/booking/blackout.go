package booking

import (
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/config"
)

// blackoutSkip is one window date dropped because it fell in a blackout range.
type blackoutSkip struct {
	Date   time.Time
	Reason string
}

// filterBlackout splits window (order preserved) into the dates to book and the
// dates inside any inclusive blackout range. Comparison is by calendar date
// (YYYY-MM-DD), so the range's UTC-parsed bounds and the window's SGT dates
// agree. The first matching range supplies the reason. Pure.
func filterBlackout(window []time.Time, ranges []config.BlackoutRange) (kept []time.Time, skipped []blackoutSkip) {
	for _, date := range window {
		iso := date.Format("2006-01-02")
		matched := false
		for _, r := range ranges {
			if iso >= r.From.Format("2006-01-02") && iso <= r.To.Format("2006-01-02") {
				skipped = append(skipped, blackoutSkip{Date: date, Reason: r.Reason})
				matched = true
				break
			}
		}
		if !matched {
			kept = append(kept, date)
		}
	}
	return kept, skipped
}

// blackoutReason is the log text for a range with no reason configured.
func blackoutReason(reason string) string {
	if reason == "" {
		return "no reason given"
	}
	return reason
}
