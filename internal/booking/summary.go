package booking

import (
	"fmt"
	"sort"
	"strings"
)

// BookedSlot is one secured hour, name-resolved for the run summary.
type BookedSlot struct {
	SubVenue string
	Date     string // ISO "YYYY-MM-DD"
	Hour     int
}

// Summary is the outcome of a book run, used to build the Telegram notification.
type Summary struct {
	DryRun    bool
	Target    string // ISO target date (far edge of the window)
	Dates     int    // window size in days
	Booked    []BookedSlot
	Total     int          // denominator: |attempted| (court-hour-dates after collation)
	Missed    []BookedSlot // attempted − booked
	PreBooked int          // slot-hours skipped at collation (already in facility_single_schedules)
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
		return fmt.Sprintf("🧪 <b>REBOKS dry-run OK</b> — searches ran, no booking made (target %s, %d-date window).",
			sum.Target, sum.Dates)
	}
	preNote := ""
	if sum.PreBooked > 0 {
		preNote = fmt.Sprintf(", %d already booked", sum.PreBooked)
	}
	if len(sum.Booked) == 0 {
		return fmt.Sprintf("⚠️ <b>REBOKS</b>: ran but secured <b>0</b>/<b>%d</b> slots — nothing available (target %s, %d-date window%s).",
			sum.Total, sum.Target, sum.Dates, preNote)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "✅ <b>REBOKS</b>: booked <b>%d</b>/<b>%d</b> slots (target %s, %d-date window%s)\n",
		len(sum.Booked), sum.Total, sum.Target, sum.Dates, preNote)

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

// summarizeDesired computes the run outcome against the attempted set: desired
// is the pre-fire (sub, date, hour)→facility map (already-booked hours were
// removed at collation and are reported separately via Summary.PreBooked);
// total is its size and missed is desired minus booked. It must be the PRE-fire
// snapshot: fireShot deletes hours from shot.Wanted as they are secured, so the
// shots themselves no longer describe what this run attempted.
func summarizeDesired(desired map[slotKey]int, booked []BookedSlot) (total int, missed []BookedSlot) {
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
