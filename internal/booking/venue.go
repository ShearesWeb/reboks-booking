package booking

import (
	"os"
	"sort"
	"strings"

	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// venueSearchVenues reads REBOKS_VENUE_SEARCH: a comma-separated list of exact
// catalog venue names whose courts are searched with ONE empty-court-filter
// search and booked with ONE add-to-cart, instead of one search per court.
// Empty (the default) keeps today's per-court behaviour everywhere.
func venueSearchVenues() map[string]bool {
	out := map[string]bool{}
	for _, v := range strings.Split(os.Getenv("REBOKS_VENUE_SEARCH"), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out[v] = true
		}
	}
	return out
}

// mergeVenueShots replaces each same-date, same-venue, same-activity group of
// per-court shots for a switched-on venue with ONE venue shot, placed where the
// group's first shot was (so priority order is unchanged). Groups of one, other
// venues, and shots that are already venue shots pass through untouched. An
// empty switch returns shots as-is.
func mergeVenueShots(shots []shot, venues map[string]bool) []shot {
	if len(venues) == 0 {
		return shots
	}
	type key struct{ iso, venue, activity string }
	keyOf := func(sh shot) key { return key{sh.ISO, sh.Group.Venue, sh.Group.ReboksActivity} }
	eligible := func(sh shot) bool { return venues[sh.Group.Venue] && len(sh.Members) == 0 }
	groups := map[key][]shot{}
	for _, sh := range shots {
		if eligible(sh) {
			groups[keyOf(sh)] = append(groups[keyOf(sh)], sh)
		}
	}
	out := make([]shot, 0, len(shots))
	emitted := map[key]bool{}
	for _, sh := range shots {
		k := keyOf(sh)
		if !eligible(sh) || len(groups[k]) < 2 {
			out = append(out, sh)
			continue
		}
		if emitted[k] {
			continue
		}
		emitted[k] = true
		out = append(out, newVenueShot(groups[k]))
	}
	return out
}

// newVenueShot builds the venue shot for a group of per-court shots: same date,
// venue and activity; the lowest member priority; the members' ids with an
// EMPTY subvenue id (REBOKS then returns every court); and the matching
// blank-court add-to-cart params as the fallback token.
func newVenueShot(members []shot) shot {
	first := members[0]
	ids := first.IDs
	ids.SubVenueID = ""
	g := bookingGroup{Venue: first.Group.Venue, ReboksActivity: first.Group.ReboksActivity, Priority: first.Group.Priority}
	for _, m := range members[1:] {
		if m.Group.Priority < g.Priority {
			g.Priority = m.Group.Priority
		}
	}
	return shot{
		Date:     first.Date,
		Group:    g,
		Human:    first.Human,
		ISO:      first.ISO,
		IDs:      ids,
		Fallback: reboks.BuildParams(ids, first.ISO, first.ISO),
		Members:  members,
	}
}

// unmatchedVenues lists switched-on venues that no scheduled shot uses — almost
// always a typo or wrong case in REBOKS_VENUE_SEARCH, which would otherwise
// silently keep that venue on per-court searches.
func unmatchedVenues(venues map[string]bool, shotsByISO map[string][]shot) []string {
	used := map[string]bool{}
	for _, shots := range shotsByISO {
		for _, sh := range shots {
			used[sh.Group.Venue] = true
		}
	}
	var out []string
	for v := range venues {
		if !used[v] {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}
