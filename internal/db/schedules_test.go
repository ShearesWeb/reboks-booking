package db

import (
	"context"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

// TestUpsertScheduleIdempotent exercises the unique (facility_id, day_of_week,
// hour) upsert path directly against the table: an insert followed by a
// re-upsert of the same key must UPDATE in place (no duplicate row), refreshing
// priority + reboks_activity.
func TestUpsertScheduleIdempotent(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	insertFacilityFixture(ctx, t, s, model.Facility{Venue: "V1", SubVenue: "S1", Type: model.FacilityReboks, Active: true})
	idA, err := s.FacilityIDByVenue(ctx, "V1", "S1")
	if err != nil {
		t.Fatalf("FacilityIDByVenue: %v", err)
	}

	if err := s.UpsertSchedule(ctx, model.BookingSchedule{
		FacilityID: idA, DayOfWeek: 1, Hour: 19, Priority: 2, ReboksActivity: "A-act",
	}); err != nil {
		t.Fatalf("UpsertSchedule: %v", err)
	}
	// Re-upsert the same key with a new priority + activity: idempotent UPDATE.
	if err := s.UpsertSchedule(ctx, model.BookingSchedule{
		FacilityID: idA, DayOfWeek: 1, Hour: 19, Priority: 3, ReboksActivity: "A-act-v2",
	}); err != nil {
		t.Fatalf("UpsertSchedule reupsert: %v", err)
	}

	var count int
	var priority int
	var activity string
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*), max(priority), max(reboks_activity) FROM booking_schedules
		 WHERE facility_id = $1 AND day_of_week = $2 AND hour = $3`,
		idA, 1, 19).Scan(&count, &priority, &activity); err != nil {
		t.Fatalf("query booking_schedules: %v", err)
	}
	if count != 1 {
		t.Fatalf("row count = %d, want 1 (no duplicate row on re-upsert)", count)
	}
	if priority != 3 || activity != "A-act-v2" {
		t.Errorf("priority=%d activity=%q, want 3/A-act-v2 (refreshed on re-upsert)", priority, activity)
	}
}
