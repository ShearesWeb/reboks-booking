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
}
