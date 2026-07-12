package booking

import (
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestBuildShots(t *testing.T) {
	// Catalog with ids for Stadium Field 1 only; the other group is skipped.
	cat := &model.Catalog{Venues: []model.CatalogVenue{{
		Venue: "Kent Ridge - Stadium",
		SubVenues: []model.CatalogSubVenue{{
			SubVenue: "Stadium Field 1",
			Activities: []model.CatalogActivity{{
				Activity: "Stadium Field No 1 (Halls/RCs)", ActivityID: "10", VenueID: "20", SubVenueID: "30",
			}},
		}},
	}}}
	ix := config.NewCatalogIndex(cat)

	loc := time.UTC
	d := time.Date(2026, 8, 24, 0, 0, 0, 0, loc) // a Monday
	window := []time.Time{d}
	byDay := map[time.Weekday][]bookingGroup{
		time.Monday: {
			{Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", ReboksActivity: "Stadium Field No 1 (Halls/RCs)", Priority: 1, Hours: map[int]bool{19: true}},
			{Venue: "Nowhere", SubVenue: "Ghost Court", ReboksActivity: "Nope", Priority: 2, Hours: map[int]bool{19: true}},
		},
	}

	byISO, skipped := buildShots(byDay, window, ix)
	shots := byISO["2026-08-24"]
	if len(shots) != 1 {
		t.Fatalf("shots = %d, want 1 (ghost court skipped)", len(shots))
	}
	s := shots[0]
	if s.IDs.ActivityID != "10" || s.ISO != "2026-08-24" || s.Human == "" || s.Fallback == "" {
		t.Fatalf("shot = %+v, want resolved ids + iso + human + fallback", s)
	}
	if len(skipped) != 1 {
		t.Fatalf("skipped = %v, want 1 (Ghost Court)", skipped)
	}
	// Wanted must be a COPY of the group hours: collation deletes from it, and a
	// shared map would corrupt the same group's shots on other dates.
	if !s.Wanted[19] {
		t.Fatalf("Wanted = %v, want {19}", s.Wanted)
	}
	delete(s.Wanted, 19)
	if !byDay[time.Monday][0].Hours[19] {
		t.Fatal("mutating shot.Wanted leaked into the shared group Hours map")
	}
}

func TestBuildWindow_singleDate(t *testing.T) {
	target := time.Date(2026, 9, 12, 0, 0, 0, 0, time.UTC)
	w := BuildWindow(target, 0)
	if len(w) != 1 || !w[0].Equal(target) {
		t.Fatalf("window = %v, want [target] only", w)
	}
}

func TestBuildWindow_weekCatchupNewestFirst(t *testing.T) {
	target := time.Date(2026, 9, 12, 0, 0, 0, 0, time.UTC)
	w := BuildWindow(target, 7)
	if len(w) != 8 {
		t.Fatalf("window size = %d, want 8 (t-0..t-7)", len(w))
	}
	if !w[0].Equal(target) {
		t.Fatalf("w[0] = %s, want target (newest first)", w[0])
	}
	for i := 1; i < len(w); i++ {
		if !w[i].Equal(target.AddDate(0, 0, -i)) {
			t.Fatalf("w[%d] = %s, want target-%d", i, w[i], i)
		}
	}
}

func TestCollateShots_dropsBookedHoursAndEmptyShots(t *testing.T) {
	byISO := map[string][]shot{
		"2026-09-12": {
			{Group: bookingGroup{Venue: "V", SubVenue: "Field 1"}, Wanted: map[int]bool{19: true, 20: true}},
			{Group: bookingGroup{Venue: "V", SubVenue: "Court 2"}, Wanted: map[int]bool{21: true}},
		},
	}
	booked := map[collateKey]bool{
		{venue: "V", sub: "Field 1", date: "2026-09-12", hour: 19}: true,
		{venue: "V", sub: "Court 2", date: "2026-09-12", hour: 21}: true,
	}
	out, skipped := collateShots(byISO, booked)
	if skipped != 2 {
		t.Fatalf("skipped = %d, want 2", skipped)
	}
	shots := out["2026-09-12"]
	if len(shots) != 1 || shots[0].Group.SubVenue != "Field 1" {
		t.Fatalf("shots = %+v, want only Field 1 (Court 2 fully booked, dropped)", shots)
	}
	if !shots[0].Wanted[20] || shots[0].Wanted[19] {
		t.Fatalf("Field 1 wanted = %v, want only hour 20 left", shots[0].Wanted)
	}
}

func TestCollateShots_sameSubOtherVenueNotSkipped(t *testing.T) {
	// A booked slot under the OUTDOOR pool must not suppress the same-named
	// lane under the INDOOR pool (sub-venue names repeat across venues).
	byISO := map[string][]shot{
		"2026-09-12": {{Group: bookingGroup{Venue: "Indoor Pool", SubVenue: "Swimming Lane 4"}, Wanted: map[int]bool{19: true}}},
	}
	booked := map[collateKey]bool{
		{venue: "Outdoor Pool", sub: "Swimming Lane 4", date: "2026-09-12", hour: 19}: true,
	}
	out, skipped := collateShots(byISO, booked)
	if skipped != 0 || len(out["2026-09-12"]) != 1 {
		t.Fatalf("cross-venue collision: skipped=%d out=%+v", skipped, out)
	}
}

func TestCollateShots_noBookedIsPassthrough(t *testing.T) {
	byISO := map[string][]shot{
		"2026-09-12": {{Group: bookingGroup{SubVenue: "Field 1"}, Wanted: map[int]bool{19: true}}},
	}
	out, skipped := collateShots(byISO, nil)
	if skipped != 0 || len(out["2026-09-12"]) != 1 {
		t.Fatalf("passthrough failed: skipped=%d out=%+v", skipped, out)
	}
}

func TestWavesByPriority_partitionsTiersInOrder(t *testing.T) {
	mk := func(p int, sub string) shot {
		return shot{Group: bookingGroup{Priority: p, SubVenue: sub}}
	}
	// Loader order: priority-sorted.
	shots := []shot{mk(0, "a"), mk(0, "b"), mk(1, "c"), mk(2, "d"), mk(2, "e"), mk(2, "f")}
	waves := wavesByPriority(shots)
	if len(waves) != 3 {
		t.Fatalf("waves = %d, want 3", len(waves))
	}
	if len(waves[0]) != 2 || len(waves[1]) != 1 || len(waves[2]) != 3 {
		t.Fatalf("wave sizes = %d/%d/%d, want 2/1/3", len(waves[0]), len(waves[1]), len(waves[2]))
	}
	if waves[0][0].Group.SubVenue != "a" || waves[2][0].Group.SubVenue != "d" {
		t.Fatalf("wave contents out of order: %+v", waves)
	}
}

func TestWavesByPriority_empty(t *testing.T) {
	if waves := wavesByPriority(nil); len(waves) != 0 {
		t.Fatalf("waves = %+v, want none", waves)
	}
}
