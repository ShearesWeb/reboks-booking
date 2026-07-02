package booking

import (
	"fmt"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// shot is one precomputed (date, group) search: everything the hot path needs
// except the live CSRF token, which is injected when the search URL is built at
// fire time.
type shot struct {
	Date     time.Time
	Group    bookingGroup
	Human    string // "Mon, 25 Aug 2026"
	ISO      string // "2026-08-25"
	IDs      model.ReboksIDs
	Fallback string // BuildParams(IDs, iso, iso)
}

// buildShots resolves catalog ids for each (date, group) up front (pure, no
// network), keyed by ISO date and preserving the loader's per-date priority
// order. Groups with no catalog ids are omitted and reported in skipped as
// human log lines.
func buildShots(groupsByWeekday map[time.Weekday][]bookingGroup, window []time.Time, ix *config.CatalogIndex) (byISO map[string][]shot, skipped []string) {
	byISO = make(map[string][]shot, len(window))
	for _, date := range window {
		iso := date.Format("2006-01-02")
		human := reboks.FormatDateHuman(date)
		for _, g := range groupsByWeekday[date.Weekday()] {
			ids, ok := ix.Lookup(g.Venue, g.SubVenue, g.ReboksActivity)
			if !ok {
				skipped = append(skipped, fmt.Sprintf("%s %s: no catalog ids for activity %q — skipping", g.SubVenue, iso, g.ReboksActivity))
				continue
			}
			byISO[iso] = append(byISO[iso], shot{
				Date:     date,
				Group:    g,
				Human:    human,
				ISO:      iso,
				IDs:      ids,
				Fallback: reboks.BuildParams(ids, iso, iso),
			})
		}
	}
	return byISO, skipped
}
