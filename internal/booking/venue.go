package booking

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"

	"github.com/ShearesWeb/reboks-booking/internal/notify"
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

// venueResult is what one venue search did: hours put in the cart per court,
// and the parse shape for the venue-search log line.
type venueResult struct {
	Added  map[string]map[int]bool // sub-venue -> hours added to the cart
	Parsed int
	Posted int
	// RowCourts is how many distinct court names the parsed rows carry;
	// MatchedCourts is how many of those are member courts. Parsed > 0 with
	// MatchedCourts == 0 means the search-table names differ from the schedule.
	RowCourts     int
	MatchedCourts int
}

// fireVenueGroup books a venue shot's members with ONE search (court filter
// empty) and ONE add-to-cart. A response that is not a booking page at all is
// retried once, as is a fast non-context connection error; a valid page with no
// free slots is not. A non-OK add is not
// retried (it may have partly landed; checkout's prune reconciles the cart).
// In dry-run it searches and logs but never adds.
func fireVenueGroup(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL, fallbackParams string, members []shot, dryRun bool) (venueResult, error) {
	slots, serverParams, broken, err := searchWithCaptchaPage(ctx, sr, solver, searchURL)
	// One immediate retry, never more: on a non-booking page, or on a fast
	// non-context transport error (connection reset/refused). Context errors
	// mean the run is ending and are never retried.
	if (err == nil && broken) || (err != nil && ctx.Err() == nil &&
		!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)) {
		slots, serverParams, broken, err = searchWithCaptchaPage(ctx, sr, solver, searchURL)
	}
	if err != nil {
		return venueResult{}, err
	}
	wantedBySub := make(map[string]map[int]bool, len(members))
	for _, m := range members {
		w := wantedBySub[m.Group.SubVenue]
		if w == nil {
			w = map[int]bool{}
			wantedBySub[m.Group.SubVenue] = w
		}
		for h := range m.Wanted {
			w[h] = true
		}
	}
	inWin := inWindowRowsBySub(slots, members[0].ISO, wantedBySub)
	result := buildResultToken(inWin)
	params := serverParams
	if params == "" {
		params = fallbackParams
	}
	logFireDiag(searchURL, slots, inWin, result, params)
	rowCourts := map[string]bool{}
	matched := 0
	for _, sl := range slots {
		if !rowCourts[sl.SubVenue] {
			rowCourts[sl.SubVenue] = true
			if _, ok := wantedBySub[sl.SubVenue]; ok {
				matched++
			}
		}
	}
	res := venueResult{Parsed: len(slots), Posted: len(inWin), RowCourts: len(rowCourts), MatchedCourts: matched}
	if broken {
		return res, fmt.Errorf("venue search: response was not a booking page after one retry")
	}
	if len(inWin) == 0 || dryRun {
		return res, nil
	}
	ok, err := sr.AddToCart(result, params)
	if err != nil {
		return res, err
	}
	if !ok {
		return res, fmt.Errorf("add to cart: non-OK response")
	}
	res.Added = map[string]map[int]bool{}
	for _, s := range inWin {
		if h, onHour, herr := hourOf(s.TimeFrom); herr == nil && onHour {
			if res.Added[s.SubVenue] == nil {
				res.Added[s.SubVenue] = map[int]bool{}
			}
			res.Added[s.SubVenue][h] = true
		}
	}
	return res, nil
}

// applyVenueAdds crosses each added hour off every member for that court, logs
// the per-court line in the same format as the per-court path, and reports
// whether every member is now fully booked.
func applyVenueAdds(members []shot, added map[string]map[int]bool) (done bool) {
	done = true
	for _, m := range members {
		n := 0
		for h := range added[m.Group.SubVenue] {
			if m.Wanted[h] {
				delete(m.Wanted, h)
				n++
			}
		}
		if n > 0 {
			log.Printf("  %s %s: added %d hour(s), %d still wanted", m.Group.SubVenue, m.ISO, n, len(m.Wanted))
		}
		if len(m.Wanted) > 0 {
			done = false
		}
	}
	return done
}
