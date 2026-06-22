package db

import (
	"context"
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestInsertBookingIdempotent(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	if err := s.InsertFacility(ctx, model.Facility{Venue: "V", SubVenue: "S", Type: model.FacilityReboks, Active: true}); err != nil {
		t.Fatalf("InsertFacility: %v", err)
	}
	id, err := s.FacilityIDByVenue(ctx, "V", "S")
	if err != nil {
		t.Fatalf("FacilityIDByVenue: %v", err)
	}

	d := time.Date(2026, 8, 25, 0, 0, 0, 0, time.UTC)
	b := model.FacilityBooking{FacilityID: id, BookedDate: d, Hour: 19}
	if err := s.InsertBooking(ctx, b); err != nil {
		t.Fatalf("InsertBooking: %v", err)
	}
	// ON CONFLICT DO NOTHING: re-insert is a no-op.
	if err := s.InsertBooking(ctx, b); err != nil {
		t.Fatalf("InsertBooking dup: %v", err)
	}

	// Verify exactly one row, status DB-defaulted to 'available'.
	var count int
	var status string
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*), max(status::text) FROM facility_bookings WHERE facility_id=$1 AND booked_date=$2 AND hour=$3`,
		id, d, 19).Scan(&count, &status); err != nil {
		t.Fatalf("verify query: %v", err)
	}
	if count != 1 {
		t.Errorf("count = %d, want 1", count)
	}
	if status != string(model.StatusAvailable) {
		t.Errorf("status = %q, want available (DB default)", status)
	}
}

func TestHasColumn(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	ok, err := s.HasColumn(ctx, "booking_schedules", "priority")
	if err != nil {
		t.Fatalf("HasColumn priority: %v", err)
	}
	if !ok {
		t.Error("priority column should exist")
	}
	ok, err = s.HasColumn(ctx, "booking_schedules", "reboks_activity")
	if err != nil {
		t.Fatalf("HasColumn reboks_activity: %v", err)
	}
	if !ok {
		t.Error("reboks_activity column should exist")
	}
	ok, err = s.HasColumn(ctx, "booking_schedules", "does_not_exist")
	if err != nil {
		t.Fatalf("HasColumn missing: %v", err)
	}
	if ok {
		t.Error("does_not_exist should be absent")
	}
}
