package db

import (
	"context"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestUpsertScheduleIdempotentAndReadOrder(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	// Two reboks facilities (one active, one inactive) + one sheares.
	mustInsert := func(f model.Facility) int {
		if err := s.InsertFacility(ctx, f); err != nil {
			t.Fatalf("InsertFacility %+v: %v", f, err)
		}
		id, err := s.FacilityIDByVenue(ctx, f.Venue, f.SubVenue)
		if err != nil {
			t.Fatalf("id %+v: %v", f, err)
		}
		return id
	}
	idA := mustInsert(model.Facility{Venue: "V1", SubVenue: "S1", Type: model.FacilityReboks, Active: true})
	idB := mustInsert(model.Facility{Venue: "V2", SubVenue: "S2", Type: model.FacilityReboks, Active: true})
	idInactive := mustInsert(model.Facility{Venue: "V3", SubVenue: "S3", Type: model.FacilityReboks, Active: true})
	idSheares := mustInsert(model.Facility{Venue: "V4", SubVenue: "S4", Type: model.FacilitySheares, Active: true})

	// idB priority 0 (fires first), idA priority 2.
	for _, bs := range []model.BookingSchedule{
		{FacilityID: idA, DayOfWeek: 1, Hour: 19, Priority: 2, ReboksActivity: "A-act"},
		{FacilityID: idB, DayOfWeek: 1, Hour: 19, Priority: 0, ReboksActivity: "B-act"},
		{FacilityID: idInactive, DayOfWeek: 1, Hour: 19, Priority: 1, ReboksActivity: "I-act"},
		{FacilityID: idSheares, DayOfWeek: 1, Hour: 19, Priority: 0, ReboksActivity: "S-act"},
	} {
		if err := s.UpsertSchedule(ctx, bs); err != nil {
			t.Fatalf("UpsertSchedule %+v: %v", bs, err)
		}
	}
	// Deactivate one reboks facility -> its schedule must drop from ReadSchedules.
	if err := s.DeactivateFacility(ctx, idInactive); err != nil {
		t.Fatalf("DeactivateFacility: %v", err)
	}

	// Re-upsert idA with a new priority + activity: idempotent UPDATE, no dup row.
	if err := s.UpsertSchedule(ctx, model.BookingSchedule{
		FacilityID: idA, DayOfWeek: 1, Hour: 19, Priority: 3, ReboksActivity: "A-act-v2",
	}); err != nil {
		t.Fatalf("UpsertSchedule reupsert: %v", err)
	}

	rows, err := s.ReadSchedules(ctx)
	if err != nil {
		t.Fatalf("ReadSchedules: %v", err)
	}
	// Only idB and idA survive (active reboks). sheares + inactive excluded.
	if len(rows) != 2 {
		t.Fatalf("len = %d, want 2: %+v", len(rows), rows)
	}
	// ORDER BY priority ASC: idB (0) then idA (3).
	if rows[0].FacilityID != idB || rows[0].Priority != 0 || rows[0].Venue != "V2" || rows[0].ReboksActivity != "B-act" {
		t.Errorf("row0 = %+v", rows[0])
	}
	if rows[1].FacilityID != idA || rows[1].Priority != 3 || rows[1].ReboksActivity != "A-act-v2" {
		t.Errorf("row1 = %+v (expected updated priority 3 + A-act-v2)", rows[1])
	}
	if rows[1].DayOfWeek != 1 || rows[1].Hour != 19 {
		t.Errorf("row1 dow/hour = %d/%d", rows[1].DayOfWeek, rows[1].Hour)
	}
}
