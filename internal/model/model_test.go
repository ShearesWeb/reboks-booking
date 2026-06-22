package model

import (
	"reflect"
	"testing"
)

func TestFacilityTypeValues(t *testing.T) {
	cases := map[FacilityType]string{
		FacilitySheares:  "sheares",
		FacilityReboks:   "reboks",
		FacilityNUS:      "nus",
		FacilityExternal: "external",
	}
	for got, want := range cases {
		if string(got) != want {
			t.Errorf("FacilityType = %q, want %q", got, want)
		}
	}
}

func TestBookingStatusValues(t *testing.T) {
	cases := map[BookingStatus]string{
		StatusAvailable:  "available",
		StatusPending:    "pending",
		StatusConflicted: "conflicted",
		StatusConfirmed:  "confirmed",
	}
	for got, want := range cases {
		if string(got) != want {
			t.Errorf("BookingStatus = %q, want %q", got, want)
		}
	}
}

func TestFacilityCSVTags(t *testing.T) {
	want := map[string]string{
		"ID": "-", "Venue": "venue", "SubVenue": "sub_venue",
		"Type": "type", "Active": "active",
	}
	rt := reflect.TypeOf(Facility{})
	for name, tag := range want {
		f, ok := rt.FieldByName(name)
		if !ok {
			t.Fatalf("Facility missing field %s", name)
		}
		if got := f.Tag.Get("csv"); got != tag {
			t.Errorf("Facility.%s csv tag = %q, want %q", name, got, tag)
		}
	}
}

func TestStructsConstruct(t *testing.T) {
	f := Facility{ID: 1, Venue: "V", SubVenue: "S", Type: FacilityReboks, Active: true}
	bs := BookingSchedule{FacilityID: 1, DayOfWeek: 0, Hour: 19, Priority: 0, ReboksActivity: "A"}
	fb := FacilityBooking{FacilityID: 1, Hour: 19}
	cat := Catalog{GeneratedAt: "t", GroupOneID: "94", GroupOneName: "N", Venues: []CatalogVenue{{
		Venue: "V", SubVenues: []CatalogSubVenue{{SubVenue: "S", Activities: []CatalogActivity{
			{Activity: "A", ActivityID: "260", VenueID: "9", SubVenueID: "73"}}}}}}}
	ids := ReboksIDs{ActivityID: "260", VenueID: "9", SubVenueID: "73"}
	sl := Slot{RowNum: 1, Venue: "V", SubVenue: "S", Date: "2026-08-25", TimeFrom: "19:00", TimeTo: "20:00"}
	ci := CartItem{Activity: "A", SubVenue: "S", Date: "2026-08-25", TimeFrom: "19:00", TimeTo: "20:00"}
	if f.Type != FacilityReboks || bs.Hour != 19 || fb.FacilityID != 1 ||
		cat.Venues[0].SubVenues[0].Activities[0].ActivityID != "260" ||
		ids.VenueID != "9" || sl.RowNum != 1 || ci.Activity != "A" {
		t.Fatal("struct field wiring mismatch")
	}
}
