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
	Fallback string       // BuildParams(IDs, iso, iso)
	Wanted   map[int]bool // per-(date,group) hours still needed; own copy, never the shared Group.Hours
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
			wanted := make(map[int]bool, len(g.Hours))
			for h := range g.Hours {
				wanted[h] = true
			}
			byISO[iso] = append(byISO[iso], shot{
				Date:     date,
				Group:    g,
				Human:    human,
				ISO:      iso,
				IDs:      ids,
				Fallback: reboks.BuildParams(ids, iso, iso),
				Wanted:   wanted,
			})
		}
	}
	return byISO, skipped
}

// collateKey identifies one scheduled court-hour on one date, venue-qualified:
// sub-venue names repeat across venues (e.g. the same swimming-lane names exist
// under both pool venues), so collation must not key on sub-venue alone.
type collateKey struct {
	venue string
	sub   string
	date  string // ISO "2006-01-02"
	hour  int
}

// collateShots drops hours already secured (rows in facility_single_schedules)
// from each shot's Wanted set and removes shots left with nothing to book.
// Returns the filtered map plus how many (shot,hour) pairs were skipped as
// already booked.
func collateShots(byISO map[string][]shot, booked map[collateKey]bool) (map[string][]shot, int) {
	if len(booked) == 0 {
		return byISO, 0
	}
	skipped := 0
	out := make(map[string][]shot, len(byISO))
	for iso, shots := range byISO {
		var kept []shot
		for _, sh := range shots {
			for h := range sh.Wanted {
				if booked[collateKey{venue: sh.Group.Venue, sub: sh.Group.SubVenue, date: iso, hour: h}] {
					delete(sh.Wanted, h)
					skipped++
				}
			}
			if len(sh.Wanted) > 0 {
				kept = append(kept, sh)
			}
		}
		if len(kept) > 0 {
			out[iso] = kept
		}
	}
	return out, skipped
}

// wavesByPriority partitions a date's priority-sorted shots into firing waves:
// one wave per distinct Priority value, in ascending order. Wave N+1 dispatches
// only after every goroutine of wave N has returned.
func wavesByPriority(shots []shot) [][]shot {
	var waves [][]shot
	for _, sh := range shots {
		if n := len(waves); n == 0 || waves[n-1][0].Group.Priority != sh.Group.Priority {
			waves = append(waves, []shot{sh})
			continue
		}
		waves[len(waves)-1] = append(waves[len(waves)-1], sh)
	}
	return waves
}
