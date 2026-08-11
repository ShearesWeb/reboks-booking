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

func TestListSingleSchedulesFiltersByDate(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	insertFacilityFixture(ctx, t, s, model.Facility{Venue: "V", SubVenue: "S", Type: model.FacilityReboks})
	var id int
	if err := s.pool.QueryRow(ctx,
		`SELECT id FROM facilities WHERE venue=$1 AND sub_venue=$2`, "V", "S").Scan(&id); err != nil {
		t.Fatalf("lookup facility id: %v", err)
	}

	inWindow := time.Date(2026, 8, 25, 0, 0, 0, 0, time.UTC)
	outWindow := time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC)
	for _, r := range []model.FacilitySingleSchedule{
		{FacilityID: id, Date: inWindow, Hour: 19},
		{FacilityID: id, Date: inWindow, Hour: 20},
		{FacilityID: id, Date: outWindow, Hour: 19},
	} {
		if err := s.InsertSingleSchedule(ctx, r); err != nil {
			t.Fatalf("InsertSingleSchedule %+v: %v", r, err)
		}
	}

	got, err := s.ListSingleSchedules(ctx, []time.Time{inWindow})
	if err != nil {
		t.Fatalf("ListSingleSchedules: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 (the out-of-window date must not leak in): %+v", len(got), got)
	}
	for _, r := range got {
		if !r.Date.Equal(inWindow) {
			t.Errorf("Date = %s, want %s", r.Date.Format(time.RFC3339), inWindow.Format(time.RFC3339))
		}
	}

	// An empty date slice short-circuits without touching the DB.
	empty, err := s.ListSingleSchedules(ctx, nil)
	if err != nil || empty != nil {
		t.Errorf("ListSingleSchedules(nil) = %+v, %v; want nil, nil", empty, err)
	}
}
