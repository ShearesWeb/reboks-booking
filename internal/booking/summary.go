package booking

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// BookedSlot is one secured hour, name-resolved for the run summary.
type BookedSlot struct {
	SubVenue string
	Date     string // ISO "YYYY-MM-DD"
	Hour     int
}

// Summary is the outcome of a book run, used to build the Telegram notification.
type Summary struct {
	DryRun bool
	Target string // ISO target date (far edge of the window)
	Dates  int    // window size in days
	Booked []BookedSlot
	Total  int          // denominator: |scheduled| (court-hour-dates across the window)
	Missed []BookedSlot // scheduled − booked
}

func escapeHTML(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// ComposeSummaryMessage builds the Telegram summary for a completed book run.
// A non-nil runErr yields a failure message; otherwise it reports the dry-run,
// zero-booked, or per-court success summary. Text is HTML (parse_mode=HTML), so
// dynamic values are escaped.
func ComposeSummaryMessage(sum *Summary, runErr error) string {
	if runErr != nil {
		return "❌ <b>REBOKS booking failed</b>\n" + escapeHTML(runErr.Error())
	}
	if sum == nil {
		return "⚠️ <b>REBOKS</b>: booking run finished with no result."
	}
	if sum.DryRun {
		return fmt.Sprintf("🧪 <b>REBOKS dry-run OK</b> — searches ran, no booking made (target %s, %d-day window).",
			sum.Target, sum.Dates)
	}
	if len(sum.Booked) == 0 {
		return fmt.Sprintf("⚠️ <b>REBOKS</b>: ran but secured <b>0</b>/<b>%d</b> slots — nothing available (target %s, %d-day window).",
			sum.Total, sum.Target, sum.Dates)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "✅ <b>REBOKS</b>: booked <b>%d</b>/<b>%d</b> slots (target %s, %d-day window)\n",
		len(sum.Booked), sum.Total, sum.Target, sum.Dates)

	sb.WriteString("\nBooked:\n")
	writeSection(&sb, sum.Booked, sortAlpha)

	if len(sum.Missed) == 0 {
		sb.WriteString("🎉 all scheduled slots booked\n")
	} else {
		fmt.Fprintf(&sb, "Missed (%d):\n", len(sum.Missed))
		writeSection(&sb, sum.Missed, sortByCountDesc)
	}
	return strings.TrimRight(sb.String(), "\n")
}

const maxSectionLines = 40

// countBySubVenue tallies how many slots each sub-venue has.
func countBySubVenue(slots []BookedSlot) map[string]int {
	counts := map[string]int{}
	for _, s := range slots {
		counts[s.SubVenue]++
	}
	return counts
}

// writeSection writes "• <court> ×<count>" lines for slots, aggregated per
// sub-venue and ordered by `order`. Caps at maxSectionLines with a tail.
func writeSection(sb *strings.Builder, slots []BookedSlot, order func(courts []string, counts map[string]int)) {
	counts := countBySubVenue(slots)
	courts := make([]string, 0, len(counts))
	for c := range counts {
		courts = append(courts, c)
	}
	order(courts, counts)
	shown, extra := courts, 0
	if len(courts) > maxSectionLines {
		shown, extra = courts[:maxSectionLines], len(courts)-maxSectionLines
	}
	for _, c := range shown {
		fmt.Fprintf(sb, "• %s ×%d\n", escapeHTML(c), counts[c])
	}
	if extra > 0 {
		fmt.Fprintf(sb, "…and %d more courts\n", extra)
	}
}

// sortAlpha orders courts alphabetically (the Booked section).
func sortAlpha(courts []string, _ map[string]int) {
	sort.Strings(courts)
}

// sortByCountDesc orders courts by count descending, then name (the Missed
// section — biggest gaps first).
func sortByCountDesc(courts []string, counts map[string]int) {
	sort.SliceStable(courts, func(i, j int) bool {
		if counts[courts[i]] != counts[courts[j]] {
			return counts[courts[i]] > counts[courts[j]]
		}
		return courts[i] < courts[j]
	})
}

// slotKey identifies one scheduled court-hour on one date. date is ISO
// "2006-01-02" to match BookedSlot.Date.
type slotKey struct {
	sub  string
	date string
	hour int
}

// summarizeScheduled enumerates the desired (sub_venue, date, hour) set from the
// schedule groups across the window and returns the total count and the slots
// that were scheduled but not booked. Pure + deterministic (the missed slice
// order is unspecified; callers aggregate it).
func summarizeScheduled(groups []bookingGroup, window []time.Time, booked []BookedSlot) (total int, missed []BookedSlot) {
	desired := make(map[slotKey]bool)
	for _, g := range groups {
		for _, d := range window {
			iso := d.Format("2006-01-02")
			for h := range g.Hours {
				desired[slotKey{sub: g.SubVenue, date: iso, hour: h}] = true
			}
		}
	}
	total = len(desired)

	bookedKeys := make(map[slotKey]bool, len(booked))
	for _, b := range booked {
		bookedKeys[slotKey{sub: b.SubVenue, date: b.Date, hour: b.Hour}] = true
	}
	for k := range desired {
		if !bookedKeys[k] {
			missed = append(missed, BookedSlot{SubVenue: k.sub, Date: k.date, Hour: k.hour})
		}
	}
	return total, missed
}

// summarizeScheduledByWeekday is the per-weekday desired-set variant: each date
// contributes only its weekday's groups (CSV schedules book per weekday). Total
// is the desired court-hour-date count; missed is desired minus booked.
func summarizeScheduledByWeekday(groupsByWeekday map[time.Weekday][]bookingGroup, window []time.Time, booked []BookedSlot) (total int, missed []BookedSlot) {
	desired := make(map[slotKey]bool)
	for _, d := range window {
		iso := d.Format("2006-01-02")
		for _, g := range groupsByWeekday[d.Weekday()] {
			for h := range g.Hours {
				desired[slotKey{sub: g.SubVenue, date: iso, hour: h}] = true
			}
		}
	}
	total = len(desired)

	bookedKeys := make(map[slotKey]bool, len(booked))
	for _, b := range booked {
		bookedKeys[slotKey{sub: b.SubVenue, date: b.Date, hour: b.Hour}] = true
	}
	for k := range desired {
		if !bookedKeys[k] {
			missed = append(missed, BookedSlot{SubVenue: k.sub, Date: k.date, Hour: k.hour})
		}
	}
	return total, missed
}
