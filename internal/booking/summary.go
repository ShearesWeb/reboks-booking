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
	DryRun bool
	// AllBlackedOut: every date in the run's window fell inside a blackout range,
	// so nothing was searched or booked (not an error).
	AllBlackedOut bool
	Target        string       // ISO target date (the newly-opened day; the contested race)
	Dates         int          // window size in days (context only)
	Booked        []BookedSlot // booked ON the target day
	Total         int          // denominator: attempted court-hour-dates ON the target day
	Missed        []BookedSlot // target-day attempted − target-day booked
	Catchup       []BookedSlot // bookings on earlier window dates (released slots re-claimed)
	PreBooked     int          // slot-hours skipped at collation (already in facility_single_schedules)
	Tiers         []TierStat   // target-day result grouped by priority (training vs backup)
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
	if sum.AllBlackedOut {
		return fmt.Sprintf("⏸ <b>REBOKS</b>: target %s is inside a blackout period (finals) — nothing searched or booked.",
			sum.Target)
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
	writeTiers(&sb, sum.Tiers)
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

// TierStat is one priority tier's booked/wanted tally for the target day, with
// the distinct venue name(s) that tier covers.
type TierStat struct {
	Priority int
	Venues   []string
	Booked   int
	Wanted   int
}

// trainingBandMax splits today's priority/training venues (priority < this, the
// front band from the per-day schedule) from backup venues (>=).
const trainingBandMax = 10

// shortVenue drops the campus prefix ("Kent Ridge - Outdoor Tennis Courts" ->
// "Outdoor Tennis Courts") for a compact summary label.
func shortVenue(v string) string {
	if i := strings.Index(v, " - "); i >= 0 {
		return v[i+3:]
	}
	return v
}

// tierStats groups the target-day result by priority: wanted from the desired
// (sub,date,hour)->facility map keys, booked from the target-day booked slots,
// with distinct venue labels per tier. prioBySlot / venueBySlot are the pre-fire
// snapshots keyed the same as desired. Sorted ascending by priority.
func tierStats(desired map[slotKey]int, booked []BookedSlot, prioBySlot map[slotKey]int, venueBySlot map[slotKey]string, targetISO string) []TierStat {
	type acc struct {
		booked, wanted int
		venues         map[string]bool
	}
	byPrio := map[int]*acc{}
	at := func(p int) *acc {
		if byPrio[p] == nil {
			byPrio[p] = &acc{venues: map[string]bool{}}
		}
		return byPrio[p]
	}
	for k := range desired {
		if k.date != targetISO {
			continue
		}
		a := at(prioBySlot[k])
		a.wanted++
		if v := venueBySlot[k]; v != "" {
			a.venues[shortVenue(v)] = true
		}
	}
	for _, b := range booked {
		if b.Date != targetISO {
			continue
		}
		at(prioBySlot[slotKey{sub: b.SubVenue, date: b.Date, hour: b.Hour}]).booked++
	}
	out := make([]TierStat, 0, len(byPrio))
	for p, a := range byPrio {
		venues := make([]string, 0, len(a.venues))
		for v := range a.venues {
			venues = append(venues, v)
		}
		sort.Strings(venues)
		out = append(out, TierStat{Priority: p, Venues: venues, Booked: a.booked, Wanted: a.wanted})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Priority < out[j].Priority })
	return out
}

// writeTiers renders the priority breakdown: today's priority venues (front
// band) then backup, each with a booked/wanted subtotal.
func writeTiers(sb *strings.Builder, tiers []TierStat) {
	var train, backup []TierStat
	for _, t := range tiers {
		if t.Priority < trainingBandMax {
			train = append(train, t)
		} else {
			backup = append(backup, t)
		}
	}
	writeTierGroup(sb, "🎯 Priority venues (today)", train)
	writeTierGroup(sb, "🔁 Backup", backup)
}

func writeTierGroup(sb *strings.Builder, title string, tiers []TierStat) {
	if len(tiers) == 0 {
		return
	}
	b, w := 0, 0
	for _, t := range tiers {
		b += t.Booked
		w += t.Wanted
	}
	fmt.Fprintf(sb, "\n%s: %d/%d\n", title, b, w)
	for _, t := range tiers {
		fmt.Fprintf(sb, "• P%d %s — %d/%d\n", t.Priority, escapeHTML(strings.Join(t.Venues, ", ")), t.Booked, t.Wanted)
	}
}
