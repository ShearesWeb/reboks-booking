package db

import (
	"context"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestListReboksFacilities(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	want := model.Facility{Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", Type: model.FacilityReboks}
	insertFacilityFixture(ctx, t, s, want)
	insertFacilityFixture(ctx, t, s, model.Facility{Venue: "Kent Ridge - Track", SubVenue: "Track 1", Type: model.FacilityReboks})
	// A non-reboks row must be excluded by ListReboksFacilities.
	insertFacilityFixture(ctx, t, s, model.Facility{Venue: "Sheares Hall", SubVenue: "MPH", Type: model.FacilitySheares})

	got, err := s.ListReboksFacilities(ctx)
	if err != nil {
		t.Fatalf("ListReboksFacilities: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 (reboks only): %+v", len(got), got)
	}
	for _, f := range got {
		if f.Type != model.FacilityReboks {
			t.Errorf("non-reboks row leaked in: %+v", f)
		}
		if f.ID == 0 {
			t.Errorf("row missing DB id: %+v", f)
		}
		if f.Venue == "Sheares Hall" {
			t.Errorf("sheares row leaked in: %+v", f)
		}
	}
}
