package formatters

import (
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

func TestExtractFacilityKey(t *testing.T) {
	r := types.FacilityRecord{Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1"}
	got := ExtractFacilityKey(r)
	want := "Kent Ridge - Stadium\x00Stadium Field 1"
	if got != want {
		t.Fatalf("ExtractFacilityKey = %q, want %q", got, want)
	}
}

func TestFormatFacilityKey(t *testing.T) {
	got := FormatFacilityKey("Kent Ridge - Stadium\x00Stadium Field 1")
	want := "Kent Ridge - Stadium / Stadium Field 1"
	if got != want {
		t.Fatalf("FormatFacilityKey = %q, want %q", got, want)
	}
}

func TestFormatFacilityRecord(t *testing.T) {
	r := types.FacilityRecord{Venue: "V", SubVenue: "S"}
	got := FormatFacilityRecord(r)
	want := "Venue: V, SubVenue: S"
	if got != want {
		t.Fatalf("FormatFacilityRecord = %q, want %q", got, want)
	}
}
