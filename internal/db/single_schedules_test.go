package db

import (
	"context"
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestInsertSingleScheduleIdempotent(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	insertFacilityFixture(ctx, t, s, model.Facility{Venue: "V", SubVenue: "S", Type: model.FacilityReboks})
	var id int
	if err := s.pool.QueryRow(ctx,
		`SELECT id FROM facilities WHERE venue=$1 AND sub_venue=$2`, "V", "S").Scan(&id); err != nil {
		t.Fatalf("lookup facility id: %v", err)
	}

	d := time.Date(2026, 8, 25, 0, 0, 0, 0, time.UTC)
	b := model.FacilitySingleSchedule{FacilityID: id, Date: d, Hour: 19}
	if err := s.InsertSingleSchedule(ctx, b); err != nil {
		t.Fatalf("InsertSingleSchedule: %v", err)
	}
	// ON CONFLICT DO NOTHING: re-insert is a no-op.
	if err := s.InsertSingleSchedule(ctx, b); err != nil {
		t.Fatalf("InsertSingleSchedule dup: %v", err)
	}

	var count int
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*) FROM facility_single_schedules WHERE facility_id=$1 AND date=$2 AND hour=$3`,
		id, d, 19).Scan(&count); err != nil {
		t.Fatalf("verify query: %v", err)
	}
	if count != 1 {
		t.Errorf("count = %d, want 1", count)
	}
}
