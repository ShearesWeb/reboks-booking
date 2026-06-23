package reconcile

import (
	"context"
	"errors"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestFacilityKey(t *testing.T) {
	got := facilityKey("Kent Ridge - Stadium", "Stadium Field 1")
	want := "Kent Ridge - Stadium\x00Stadium Field 1"
	if got != want {
		t.Fatalf("facilityKey = %q, want %q", got, want)
	}
	// NUL separator avoids ambiguity that a plain "/" or "|" would create
	// (real venue names never contain NUL, so the separator is unambiguous).
	a := facilityKey("a/b", "c")
	b := facilityKey("a", "b/c")
	if a == b {
		t.Fatalf("expected distinct keys for ambiguous concat, both = %q", a)
	}
}

func TestReportZeroValue(t *testing.T) {
	var r Report
	if r.Added != 0 || r.Updated != 0 || r.Deactivated != 0 || r.Failed != 0 {
		t.Fatalf("zero Report not all-zero: %+v", r)
	}
}

func reboksFac(id int, venue, sub string, active bool) model.Facility {
	return model.Facility{ID: id, Venue: venue, SubVenue: sub, Type: model.FacilityReboks, Active: active}
}

func TestRun_PlanOnly_NoWrites(t *testing.T) {
	fs := &fakeStore{
		existing: []model.Facility{reboksFac(1, "V1", "S1", true)},
	}
	desired := []model.Facility{
		reboksFac(0, "V1", "S1", true), // unchanged
		reboksFac(0, "V2", "S2", true), // would-be add
	}
	rep, err := run(context.Background(), fs, desired, false /* apply */)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if rep.Added != 1 {
		t.Fatalf("Added = %d, want 1 (planned)", rep.Added)
	}
	if len(fs.inserted) != 0 || len(fs.updated) != 0 || len(fs.deactivated) != 0 {
		t.Fatalf("plan-only must not write: inserted=%d updated=%d deactivated=%d",
			len(fs.inserted), len(fs.updated), len(fs.deactivated))
	}
}

func TestRun_Apply_AddUpdateDeactivate(t *testing.T) {
	fs := &fakeStore{
		existing: []model.Facility{
			reboksFac(1, "V1", "S1", true),  // will be updated (active flips)
			reboksFac(2, "Gone", "X", true), // not in desired -> deactivate
		},
	}
	desired := []model.Facility{
		reboksFac(0, "V1", "S1", true),  // present; but actual is active=true too...
		reboksFac(0, "V3", "S3", true),  // add
	}
	// Force an update: make actual V1 differ (active=false) so the diff fires.
	fs.existing[0].Active = false

	rep, err := run(context.Background(), fs, desired, true /* apply */)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if rep.Added != 1 {
		t.Errorf("Added = %d, want 1", rep.Added)
	}
	if rep.Updated != 1 {
		t.Errorf("Updated = %d, want 1", rep.Updated)
	}
	if rep.Deactivated != 1 {
		t.Errorf("Deactivated = %d, want 1", rep.Deactivated)
	}
	if rep.Failed != 0 {
		t.Errorf("Failed = %d, want 0", rep.Failed)
	}
	// Verify the right DB calls happened.
	if len(fs.inserted) != 1 || fs.inserted[0].Venue != "V3" || !fs.inserted[0].Active || fs.inserted[0].Type != model.FacilityReboks {
		t.Errorf("inserted = %+v", fs.inserted)
	}
	if len(fs.updated) != 1 || fs.updated[0].ID != 1 || !fs.updated[0].Active {
		t.Errorf("updated = %+v (want id=1 active=true)", fs.updated)
	}
	if len(fs.deactivated) != 1 || fs.deactivated[0] != 2 {
		t.Errorf("deactivated = %+v (want [2])", fs.deactivated)
	}
}

func TestRun_Apply_SurfacesFailure(t *testing.T) {
	fs := &fakeStore{
		existing:          nil,
		failOnInsertVenue: "BAD",
	}
	desired := []model.Facility{
		reboksFac(0, "GOOD", "S", true),
		reboksFac(0, "BAD", "S", true),
	}
	rep, err := run(context.Background(), fs, desired, true)
	if !errors.Is(err, ErrPartialFailure) {
		t.Fatalf("run returned err = %v, want ErrPartialFailure", err)
	}
	// rep is still non-nil even when err is non-nil (partial success + failure).
	if rep.Failed != 1 {
		t.Fatalf("Failed = %d, want 1 (the BAD insert)", rep.Failed)
	}
	if rep.Added != 1 {
		t.Fatalf("Added = %d, want 1 (the GOOD insert)", rep.Added)
	}
}
