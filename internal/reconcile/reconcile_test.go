package reconcile

import (
	"context"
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
