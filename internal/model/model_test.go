package model

import (
	"testing"
)

func TestEnumValues(t *testing.T) {
	// The string values must match the intranet enum.* Postgres types exactly
	// so pgx scan/cast works.
	if FacilitySheares != "sheares" || FacilityReboks != "reboks" {
		t.Errorf("FacilityType values = %q/%q, want sheares/reboks", FacilitySheares, FacilityReboks)
	}
	if StatusAvailable != "available" {
		t.Errorf("StatusAvailable = %q, want available", StatusAvailable)
	}
}

func TestStructsConstruct(t *testing.T) {
	f := Facility{ID: 1, Venue: "V", SubVenue: "S", Type: FacilityReboks}
	fb := FacilityBooking{FacilityID: 1, Hour: 19}
	cat := Catalog{GeneratedAt: "t", GroupOneID: "94", GroupOneName: "N", Venues: []CatalogVenue{{
		Venue: "V", SubVenues: []CatalogSubVenue{{SubVenue: "S", Activities: []CatalogActivity{
			{Activity: "A", ActivityID: "260", VenueID: "9", SubVenueID: "73"}}}}}}}
	ids := ReboksIDs{ActivityID: "260", VenueID: "9", SubVenueID: "73"}
	sl := Slot{RowNum: 1, Venue: "V", SubVenue: "S", Date: "2026-08-25", TimeFrom: "19:00", TimeTo: "20:00"}
	ci := CartItem{Activity: "A", SubVenue: "S", Date: "2026-08-25", TimeFrom: "19:00", TimeTo: "20:00"}
	if f.Type != FacilityReboks || fb.FacilityID != 1 ||
		cat.Venues[0].SubVenues[0].Activities[0].ActivityID != "260" ||
		ids.VenueID != "9" || sl.RowNum != 1 || ci.Activity != "A" {
		t.Fatal("struct field wiring mismatch")
	}
}
