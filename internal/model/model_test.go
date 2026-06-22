package model

import "testing"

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
