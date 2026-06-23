package booking

import (
	"sort"

	"github.com/ShearesWeb/reboks-booking/internal/db"
)

// bookingGroup is one (facility, reboks_activity) pair with its wanted START
// hours collapsed across all weekdays. The bot books any in-window slot whose
// start hour is in Hours, on every date in the window.
type bookingGroup struct {
	FacilityID     int
	Venue          string
	SubVenue       string
	ReboksActivity string
	Priority       int
	Hours          map[int]bool
}

// groupSchedules reduces ReadSchedules rows to per-(facility,activity) hour sets,
// ordered by Priority ascending (lower fires first) with a deterministic tie
// break on (FacilityID, ReboksActivity). The group's Priority is the minimum
// priority seen for that pair.
func groupSchedules(rows []db.ScheduleRow) []bookingGroup {
	type key struct {
		facilityID int
		activity   string
	}
	idx := map[key]*bookingGroup{}
	order := []key{}
	for _, r := range rows {
		k := key{r.FacilityID, r.ReboksActivity}
		g, ok := idx[k]
		if !ok {
			g = &bookingGroup{
				FacilityID:     r.FacilityID,
				Venue:          r.Venue,
				SubVenue:       r.SubVenue,
				ReboksActivity: r.ReboksActivity,
				Priority:       r.Priority,
				Hours:          map[int]bool{},
			}
			idx[k] = g
			order = append(order, k)
		}
		if r.Priority < g.Priority {
			g.Priority = r.Priority
		}
		g.Hours[r.Hour] = true
	}
	out := make([]bookingGroup, 0, len(order))
	for _, k := range order {
		out = append(out, *idx[k])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		if out[i].FacilityID != out[j].FacilityID {
			return out[i].FacilityID < out[j].FacilityID
		}
		return out[i].ReboksActivity < out[j].ReboksActivity
	})
	return out
}
