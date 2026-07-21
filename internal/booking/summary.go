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
//
// The success rate (Booked/Total/Missed) is scoped to the TARGET day only — the
// date that newly opened at fire time and is the actual contest. Bookings landed
// on earlier window dates (slots that were taken at release but freed up since,
// re-claimed on this run) are reported separately as Catchup, so a fully-won
// target day reads "20/20" instead of being diluted by unwinnable back-dates.
type Summary struct {
	DryRun    bool
	Target    string       // ISO target date (the newly-opened day; the contested race)
	Dates     int          // window size in days (context only)
	Booked    []BookedSlot // booked ON the target day
	Total     int          // denominator: attempted court-hour-dates ON the target day
	Missed    []BookedSlot // target-day attempted − target-day booked
	Catchup   []BookedSlot // bookings on earlier window dates (released slots re-claimed)
	PreBooked int          // slot-hours skipped at collation (already in facility_bookings)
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
		var sb strings.Builder
		fmt.Fprintf(&sb, "⚠️ <b>REBOKS</b>: booked <b>0</b>/<b>%d</b> for %s — nothing new secured%s.",
			sum.Total, sum.Target, preNote)
		writeCatchup(&sb, sum.Catchup)
		return strings.TrimRight(sb.String(), "\n")
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "✅ <b>REBOKS</b>: booked <b>%d</b>/<b>%d</b> for %s (today's release%s)\n",
		len(sum.Booked), sum.Total, sum.Target, preNote)

	sb.WriteString("\nBooked:\n")
	writeSection(&sb, sum.Booked, sortAlpha)

	if len(sum.Missed) == 0 {
		sb.WriteString("🎉 all of today's slots booked\n")
	} else {
		fmt.Fprintf(&sb, "Missed (%d):\n", len(sum.Missed))
		writeSection(&sb, sum.Missed, sortByCountDesc)
	}
	writeCatchup(&sb, sum.Catchup)
	return strings.TrimRight(sb.String(), "\n")
}

// writeCatchup appends the catch-up section (bookings on earlier window dates,
// re-claimed released slots) when any exist, tallied per court+date so each line
// names both which court and which back-date was recovered. No-op when empty, so
// a run that only booked the target day stays clean.
func writeCatchup(sb *strings.Builder, catchup []BookedSlot) {
	if len(catchup) == 0 {
		return
	}
	fmt.Fprintf(sb, "\n🎁 Catch-up — re-claimed %d released slot(s) on earlier dates:\n", len(catchup))
	type courtDate struct{ court, date string }
	counts := map[courtDate]int{}
	keys := make([]courtDate, 0)
	for _, s := range catchup {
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

// summarizeDesired computes the run outcome, scoping the success rate to the
// target day and bucketing earlier-date wins as catch-up. desired is the
// pre-fire (sub, date, hour)→facility map (already-booked hours were removed at
// collation and are reported separately via Summary.PreBooked). It must be the
// PRE-fire snapshot: fireShot deletes hours from shot.Wanted as they are
// secured, so the shots themselves no longer describe what this run attempted.
//
// Returns: total = attempted court-hours ON the target day (the rate
// denominator); bookedTarget = booked on the target day; missed = target-day
// attempted minus booked; catchup = booked on any earlier window date. The
// target day is the only real contest (it opened at fire time); back-dates that
// were open for days and are booked now are freed-up slots re-claimed, not a
// fair-race denominator, so they never dilute the rate.
func summarizeDesired(desired map[slotKey]int, booked []BookedSlot, targetISO string) (total int, bookedTarget, missed, catchup []BookedSlot) {
	targetDesired := make(map[slotKey]bool)
	for k := range desired {
		if k.date == targetISO {
			targetDesired[k] = true
		}
	}
	total = len(targetDesired)

	bookedKeys := make(map[slotKey]bool, len(booked))
	for _, b := range booked {
		if b.Date == targetISO {
			bookedTarget = append(bookedTarget, b)
			bookedKeys[slotKey{sub: b.SubVenue, date: b.Date, hour: b.Hour}] = true
		} else {
			catchup = append(catchup, b)
		}
	}
	for k := range targetDesired {
		if !bookedKeys[k] {
			missed = append(missed, BookedSlot{SubVenue: k.sub, Date: k.date, Hour: k.hour})
		}
	}
	return total, bookedTarget, missed, catchup
}
