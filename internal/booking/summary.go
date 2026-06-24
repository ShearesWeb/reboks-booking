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
	DryRun bool
	Target string // ISO target date (far edge of the window)
	Dates  int    // window size in days
	Booked []BookedSlot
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
		return fmt.Sprintf("⚠️ <b>REBOKS</b>: ran but secured <b>0</b> slots — nothing available (target %s, %d-day window).",
			sum.Target, sum.Dates)
	}

	counts := map[string]int{}
	order := []string{}
	for _, b := range sum.Booked {
		if _, seen := counts[b.SubVenue]; !seen {
			order = append(order, b.SubVenue)
		}
		counts[b.SubVenue]++
	}
	sort.Strings(order)

	var sb strings.Builder
	fmt.Fprintf(&sb, "✅ <b>REBOKS</b>: booked <b>%d</b> slots (target %s, %d-day window)\n",
		len(sum.Booked), sum.Target, sum.Dates)
	for _, sv := range order {
		fmt.Fprintf(&sb, "• %s ×%d\n", escapeHTML(sv), counts[sv])
	}
	return strings.TrimRight(sb.String(), "\n")
}
