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
// The success rate is scoped to the booking day (Target); slots claimed on the
// earlier window dates (released-slot re-checks) are reported separately.
type Summary struct {
	DryRun   bool
	Target   string       // ISO booking-day date (today + booking_window_days)
	Dates    int          // window size in days (context only)
	Booked   []BookedSlot // booked ON the target (booking) day
	Total    int          // denominator: scheduled court-hours for the target day
	Missed   []BookedSlot // scheduled-for-target − booked-on-target
	Released []BookedSlot // slots claimed on the earlier window dates (bonus)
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
	var sb strings.Builder

	if len(sum.Booked) == 0 {
		// Nothing on the booking day: concise line (don't dump the whole ~92-court
		// miss list). Still surface any released-slot catches.
		fmt.Fprintf(&sb, "⚠️ <b>REBOKS</b>: booked <b>0</b>/<b>%d</b> for %s — nothing secured on the day.",
			sum.Total, sum.Target)
		if len(sum.Released) > 0 {
			fmt.Fprintf(&sb, "\n\n🎁 But claimed <b>%d</b> released slot(s):\n", len(sum.Released))
			writeReleasedSection(&sb, sum.Released)
		}
		return strings.TrimRight(sb.String(), "\n")
	}

	fmt.Fprintf(&sb, "✅ <b>REBOKS</b>: booked <b>%d</b>/<b>%d</b> for %s (the booking day)\n",
		len(sum.Booked), sum.Total, sum.Target)

	sb.WriteString("\nBooked:\n")
	writeSection(&sb, sum.Booked, sortAlpha)

	if len(sum.Missed) == 0 {
		sb.WriteString("🎉 all scheduled slots booked\n")
	} else {
		fmt.Fprintf(&sb, "Missed (%d):\n", len(sum.Missed))
		writeSection(&sb, sum.Missed, sortByCountDesc)
	}

	if len(sum.Released) > 0 {
		fmt.Fprintf(&sb, "\n🎁 Released slots also claimed (%d):\n", len(sum.Released))
		writeReleasedSection(&sb, sum.Released)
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

// writeReleasedSection writes "• <court> (<date>) ×<count>" lines for the
// released-slot catches, aggregated per (court, date) and sorted by court then
// date. Caps at maxSectionLines with a "…and N more" tail.
func writeReleasedSection(sb *strings.Builder, slots []BookedSlot) {
	type courtDate struct{ court, date string }
	counts := map[courtDate]int{}
	keys := make([]courtDate, 0)
	for _, s := range slots {
		k := courtDate{s.SubVenue, s.Date}
		if _, seen := counts[k]; !seen {
			keys = append(keys, k)
		}
		counts[k]++
	}
	sort.SliceStable(keys, func(i, j int) bool {
		if keys[i].court != keys[j].court {
			return keys[i].court < keys[j].court
		}
		return keys[i].date < keys[j].date
	})
	shown, extra := keys, 0
	if len(keys) > maxSectionLines {
		shown, extra = keys[:maxSectionLines], len(keys)-maxSectionLines
	}
	for _, k := range shown {
		fmt.Fprintf(sb, "• %s (%s) ×%d\n", escapeHTML(k.court), k.date, counts[k])
	}
	if extra > 0 {
		fmt.Fprintf(sb, "…and %d more\n", extra)
	}
}

// slotKey identifies one scheduled court-hour on one date. date is ISO
// "2006-01-02" to match BookedSlot.Date.
type slotKey struct {
	sub  string
	date string
	hour int
}

// summarizeScheduled scopes the success rate to the booking day (target). It
// returns the target-day scheduled count, the slots booked on the target day,
// the target-day misses (scheduled-for-target − booked-on-target), and the
// released-slot catches (slots booked on any other window date). Pure +
// deterministic (missed/released slice order is unspecified; callers aggregate).
func summarizeScheduled(groups []bookingGroup, target time.Time, booked []BookedSlot) (total int, bookedTarget, missed, released []BookedSlot) {
	targetISO := target.Format("2006-01-02")

	desired := make(map[slotKey]bool)
	for _, g := range groups {
		for h := range g.Hours {
			desired[slotKey{sub: g.SubVenue, date: targetISO, hour: h}] = true
		}
	}
	total = len(desired)

	bookedKeys := make(map[slotKey]bool, len(booked))
	for _, b := range booked {
		if b.Date == targetISO {
			bookedTarget = append(bookedTarget, b)
			bookedKeys[slotKey{sub: b.SubVenue, date: b.Date, hour: b.Hour}] = true
		} else {
			released = append(released, b)
		}
	}
	for k := range desired {
		if !bookedKeys[k] {
			missed = append(missed, BookedSlot{SubVenue: k.sub, Date: k.date, Hour: k.hour})
		}
	}
	return total, bookedTarget, missed, released
}
