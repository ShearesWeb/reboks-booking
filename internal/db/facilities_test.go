package db

import (
	"context"
	"errors"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/jackc/pgx/v5"
)

func TestListReboksFacilities(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	want := model.Facility{Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", Type: model.FacilityReboks, Active: true}
	insertFacilityFixture(ctx, t, s, want)
	// An inactive reboks row must still be included (ListReboksFacilities
	// returns "active or not" per its doc comment).
	insertFacilityFixture(ctx, t, s, model.Facility{Venue: "Kent Ridge - Track", SubVenue: "Track 1", Type: model.FacilityReboks, Active: false})
	// A non-reboks row must be excluded by ListReboksFacilities.
	insertFacilityFixture(ctx, t, s, model.Facility{Venue: "Sheares Hall", SubVenue: "MPH", Type: model.FacilitySheares, Active: true})

	got, err := s.ListReboksFacilities(ctx)
	if err != nil {
		t.Fatalf("ListReboksFacilities: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 (reboks only, active or not): %+v", len(got), got)
	}
	var foundActive, foundInactive bool
	for _, f := range got {
		switch f.Venue {
		case want.Venue:
			foundActive = true
			if f.SubVenue != want.SubVenue || f.Type != model.FacilityReboks || !f.Active || f.ID == 0 {
				t.Errorf("active row = %+v", f)
			}
		case "Kent Ridge - Track":
			foundInactive = true
			if f.Active {
				t.Errorf("inactive row reported active: %+v", f)
			}
		}
	}
	if !foundActive || !foundInactive {
		t.Fatalf("got %+v, want both active and inactive reboks rows", got)
	}
}

func TestFacilityIDByVenue(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	insertFacilityFixture(ctx, t, s, model.Facility{Venue: "V", SubVenue: "S", Type: model.FacilityReboks, Active: true})

	id, err := s.FacilityIDByVenue(ctx, "V", "S")
	if err != nil {
		t.Fatalf("FacilityIDByVenue: %v", err)
	}
	if id == 0 {
		t.Fatal("id == 0")
	}

	// Missing venue -> pgx.ErrNoRows.
	if _, err := s.FacilityIDByVenue(ctx, "nope", "nope"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("missing venue err = %v, want ErrNoRows", err)
	}
}
