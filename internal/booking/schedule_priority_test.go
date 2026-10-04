package booking

import (
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/config"
)

// loadDayPriorities returns sub-venue -> set of priorities for one weekday CSV,
// via the real loader (so it exercises the same parsing the bot uses).
func loadDayPriorities(t *testing.T, wd time.Weekday) map[string]map[int]bool {
	t.Helper()
	groups, err := LoadWeekdaySchedules("../../config/schedules")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[int]bool{}
	for _, g := range groups[wd] {
		if out[g.SubVenue] == nil {
			out[g.SubVenue] = map[int]bool{}
		}
		out[g.SubVenue][g.Priority] = true
	}
	return out
}

func TestScheduleRowsResolveAgainstCatalog(t *testing.T) {
	cat, err := config.LoadCatalog("../../config/reboks-catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	ix := config.NewCatalogIndex(cat)
	groups, err := LoadWeekdaySchedules("../../config/schedules")
	if err != nil {
		t.Fatal(err)
	}
	total, unresolved := 0, 0
	for wd, gs := range groups {
		for _, g := range gs {
			total++
			if _, ok := ix.Lookup(g.Venue, g.SubVenue, g.ReboksActivity); !ok {
				t.Errorf("UNRESOLVED [%s] %q | %q | %q", wd, g.Venue, g.SubVenue, g.ReboksActivity)
				unresolved++
			}
		}
	}
	if total == 0 {
		t.Fatal("no schedule rows loaded")
	}
	t.Logf("checked %d rows, %d unresolved", total, unresolved)
}

func TestSchedulePrioritiesFollowTimetable(t *testing.T) {
	only := func(m map[int]bool, want int, name string) {
		if len(m) != 1 || !m[want] {
			t.Errorf("%s priorities = %v, want exactly {%d}", name, m, want)
		}
	}
	mon := loadDayPriorities(t, time.Monday)
	only(mon["Stadium Field 1"], 0, "Mon Stadium F1")
	only(mon["Outdoor Handball Court 1"], 2, "Mon Handball 1")
	only(loadDayPriorities(t, time.Wednesday)["Outdoor Handball Court 1"], 12, "Wed Handball now backup (F moved to Thu)")
	only(loadDayPriorities(t, time.Thursday)["Outdoor Handball Court 1"], 2, "Thu Handball still training")
	only(mon["Basketball Court 22"], 3, "Mon Basketball 22")
	only(mon["Basketball Court 24"], 13, "Mon Basketball 24 (backup)")
	only(loadDayPriorities(t, time.Thursday)["Basketball Court 22"], 3, "Thu Basketball 22 (men's training added)")
	only(loadDayPriorities(t, time.Thursday)["Basketball Court 24"], 13, "Thu Basketball 24 (backup)")
	only(mon["Tennis Court 1"], 4, "Mon Tennis 1")
	only(mon["Tennis Court 10"], 4, "Mon Tennis 10 (all 13 courts promoted under training)")
	only(loadDayPriorities(t, time.Wednesday)["Tennis Court 10"], 4, "Wed Tennis 10 (all 13 courts promoted)")
	only(mon["Squash Court 1"], 5, "Mon Squash 1")
	only(mon["Squash Court 3"], 15, "Mon Squash 3 (backup court)")
	only(loadDayPriorities(t, time.Wednesday)["Squash Court 1"], 5, "Wed Squash 1 (Wed now a training day)")
	only(loadDayPriorities(t, time.Wednesday)["Squash Court 3"], 15, "Wed Squash 3 (backup court)")
	only(mon["Multipurpose Field 2"], 11, "Mon MP Field 2 (backup)")
	only(mon["Swimming Lane 4"], 20, "Mon Swim (demoted)")
	only(mon["Badminton Court 3"], 21, "Mon Badminton")
	only(mon["Whole Sports Hall 2"], 25, "Mon UTSH2")

	only(loadDayPriorities(t, time.Wednesday)["Whole USC Sport Halls"], 3, "Wed USC Hall (basketball alt)")
	only(loadDayPriorities(t, time.Thursday)["Whole USC Sport Halls"], 24, "Thu USC Hall (backup)")

	sat := loadDayPriorities(t, time.Saturday)
	only(sat["Multipurpose Field 2"], 0, "Sat softball MP Field 2")
}

// Weekend policy (coordinator request): Saturday books ONLY the multipurpose
// fields 2-3 in the morning; Sunday books nothing.
func TestWeekendSchedulePolicy(t *testing.T) {
	groups, err := LoadWeekdaySchedules("../../config/schedules")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(groups[time.Sunday]); n != 0 {
		t.Errorf("Sunday groups = %d, want 0", n)
	}
	sat := groups[time.Saturday]
	if len(sat) != 2 {
		t.Fatalf("Saturday groups = %d, want 2 (fields 2 and 3)", len(sat))
	}
	for i, wantSub := range []string{"Multipurpose Field 2", "Multipurpose Field 3"} {
		g := sat[i]
		if g.Venue != "Kent Ridge - Multi-purpose Fields" || g.SubVenue != wantSub ||
			g.ReboksActivity != "Multipurpose Field 2-3 (Halls/RCs)" || g.Priority != 0 {
			t.Errorf("Saturday[%d] = %+v", i, g)
		}
		if len(g.Hours) != 3 || !g.Hours[9] || !g.Hours[10] || !g.Hours[11] {
			t.Errorf("Saturday[%d] hours = %v, want exactly {9,10,11}", i, g.Hours)
		}
	}
}
