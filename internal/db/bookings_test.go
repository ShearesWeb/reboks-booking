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

	insertFacilityFixture(ctx, t, s, model.Facility{Venue: "V", SubVenue: "S", Type: model.FacilityReboks, Active: true})
	var id int
	if err := s.pool.QueryRow(ctx,
		`SELECT id FROM facilities WHERE venue=$1 AND sub_venue=$2`, "V", "S").Scan(&id); err != nil {
		t.Fatalf("lookup facility id: %v", err)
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
