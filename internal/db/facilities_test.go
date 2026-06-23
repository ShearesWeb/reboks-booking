package db

import (
	"context"
	"errors"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/jackc/pgx/v5"
)

func TestInsertAndListReboksFacilities(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	want := model.Facility{Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", Type: model.FacilityReboks, Active: true}
	if err := s.InsertFacility(ctx, want); err != nil {
		t.Fatalf("InsertFacility: %v", err)
	}
	// ON CONFLICT DO NOTHING: second insert is a no-op, not an error.
	if err := s.InsertFacility(ctx, want); err != nil {
		t.Fatalf("InsertFacility (dup): %v", err)
	}
	// A non-reboks row must be excluded by ListReboksFacilities.
	if err := s.InsertFacility(ctx, model.Facility{Venue: "Sheares Hall", SubVenue: "MPH", Type: model.FacilitySheares, Active: true}); err != nil {
		t.Fatalf("InsertFacility sheares: %v", err)
	}

	got, err := s.ListReboksFacilities(ctx)
	if err != nil {
		t.Fatalf("ListReboksFacilities: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1 (reboks only): %+v", len(got), got)
	}
	if got[0].Venue != want.Venue || got[0].SubVenue != want.SubVenue ||
		got[0].Type != model.FacilityReboks || !got[0].Active || got[0].ID == 0 {
		t.Errorf("got %+v", got[0])
	}
}

func TestFacilityIDByVenueAndUpdateDeactivate(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	if err := s.InsertFacility(ctx, model.Facility{Venue: "V", SubVenue: "S", Type: model.FacilityReboks, Active: true}); err != nil {
		t.Fatalf("InsertFacility: %v", err)
	}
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

	// Update by id changes sub_venue.
	if err := s.UpdateFacility(ctx, model.Facility{ID: id, Venue: "V", SubVenue: "S2", Type: model.FacilityReboks, Active: true}); err != nil {
		t.Fatalf("UpdateFacility: %v", err)
	}
	id2, err := s.FacilityIDByVenue(ctx, "V", "S2")
	if err != nil || id2 != id {
		t.Fatalf("after update: id2=%d err=%v", id2, err)
	}

	// Deactivate by id; row drops out of ListReboksFacilities only if filtered by active.
	if err := s.DeactivateFacility(ctx, id); err != nil {
		t.Fatalf("DeactivateFacility: %v", err)
	}
	list, err := s.ListReboksFacilities(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].Active {
		t.Fatalf("expected 1 row with Active=false, got %+v", list)
	}
}
