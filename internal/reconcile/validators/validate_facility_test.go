package validators

import (
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

func TestValidateFacility(t *testing.T) {
	cases := []struct {
		name    string
		rec     types.FacilityRecord
		wantErr bool
	}{
		{"ok", types.FacilityRecord{Venue: "V", SubVenue: "S"}, false},
		{"empty venue", types.FacilityRecord{Venue: "", SubVenue: "S"}, true},
		{"whitespace venue", types.FacilityRecord{Venue: "   ", SubVenue: "S"}, true},
		{"empty sub_venue", types.FacilityRecord{Venue: "V", SubVenue: ""}, true},
		{"whitespace sub_venue", types.FacilityRecord{Venue: "V", SubVenue: "  "}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateFacility(c.rec)
			if (err != nil) != c.wantErr {
				t.Fatalf("ValidateFacility(%+v) err=%v, wantErr=%v", c.rec, err, c.wantErr)
			}
		})
	}
}
