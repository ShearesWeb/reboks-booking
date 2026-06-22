package booking

import (
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/db"
)

func TestGroupSchedules_collapsesHoursPerFacilityActivity(t *testing.T) {
	rows := []db.ScheduleRow{
		// Field 1 daytime, priority 0, hours 19 & 20 across two weekdays.
		{FacilityID: 1, Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", DayOfWeek: 1, Hour: 19, Priority: 0, ReboksActivity: "Stadium Field No 1 (Halls/RCs)"},
		{FacilityID: 1, Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", DayOfWeek: 2, Hour: 19, Priority: 0, ReboksActivity: "Stadium Field No 1 (Halls/RCs)"},
		{FacilityID: 1, Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", DayOfWeek: 1, Hour: 20, Priority: 0, ReboksActivity: "Stadium Field No 1 (Halls/RCs)"},
		// Same facility, DIFFERENT activity (after-hours) -> separate group.
		{FacilityID: 1, Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", DayOfWeek: 1, Hour: 21, Priority: 0, ReboksActivity: "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm"},
		// Lower-priority overflow court.
		{FacilityID: 9, Venue: "Kent Ridge - Sports Hall", SubVenue: "Squash 3", DayOfWeek: 1, Hour: 18, Priority: 3, ReboksActivity: "Squash Court 3 (Halls/RCs)"},
	}
	groups := groupSchedules(rows)

	if len(groups) != 3 {
		t.Fatalf("len(groups) = %d, want 3", len(groups))
	}
	// Priority ascending (0 fires first); ties broken deterministically.
	if groups[0].Priority != 0 || groups[len(groups)-1].Priority != 3 {
		t.Fatalf("groups not priority-ordered: %+v", groups)
	}
	// The daytime Field 1 group has exactly hours {19,20} (dedup across weekdays).
	var daytime *bookingGroup
	for i := range groups {
		if groups[i].FacilityID == 1 && groups[i].ReboksActivity == "Stadium Field No 1 (Halls/RCs)" {
			daytime = &groups[i]
		}
	}
	if daytime == nil {
		t.Fatal("daytime Field 1 group missing")
	}
	if len(daytime.Hours) != 2 || !daytime.Hours[19] || !daytime.Hours[20] {
		t.Fatalf("daytime hours = %v, want {19,20}", daytime.Hours)
	}
	if daytime.Hours[21] {
		t.Fatal("after-hours hour 21 leaked into the daytime group")
	}
}

func TestGroupSchedules_stableOrderWithinSamePriority(t *testing.T) {
	rows := []db.ScheduleRow{
		{FacilityID: 5, Venue: "V", SubVenue: "B", Hour: 9, Priority: 2, ReboksActivity: "ActB"},
		{FacilityID: 4, Venue: "V", SubVenue: "A", Hour: 9, Priority: 2, ReboksActivity: "ActA"},
	}
	g1 := groupSchedules(rows)
	g2 := groupSchedules(rows)
	if len(g1) != 2 || len(g2) != 2 {
		t.Fatalf("len g1=%d g2=%d, want 2,2", len(g1), len(g2))
	}
	if g1[0].FacilityID != g2[0].FacilityID || g1[1].FacilityID != g2[1].FacilityID {
		t.Fatalf("ordering not stable: %v vs %v", g1, g2)
	}
}
