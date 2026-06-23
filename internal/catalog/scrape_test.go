package catalog

import (
	"context"
	"fmt"
	"testing"
)

// fakeFilters is a deterministic in-memory stand-in for the REBOKS AJAX
// endpoints, exercising the 4-level walk. Activity names embed the deliberate
// typo to assert it survives the walk.
type fakeFilters struct {
	selectGroupCalls int
	initSessionCalls int
}

func (f *fakeFilters) SelectGroup(sid string) error      { f.selectGroupCalls++; return nil }
func (f *fakeFilters) InitExclusiveSession() error       { f.initSessionCalls++; return nil }

func (f *fakeFilters) GetCategories(groupOneID string) ([]struct{ ID, Name string }, error) {
	if groupOneID != "94" {
		return nil, fmt.Errorf("unexpected groupOneID %q", groupOneID)
	}
	return []struct{ ID, Name string }{{ID: "10", Name: "Other Sports Activity"}}, nil
}

func (f *fakeFilters) GetActivities(categoryID string) ([]struct{ ID, Name string }, error) {
	if categoryID != "10" {
		return nil, fmt.Errorf("unexpected categoryID %q", categoryID)
	}
	return []struct{ ID, Name string }{
		{ID: "260", Name: "Stadium Field No 1 (Halls/RCs)"},
		{ID: "249", Name: "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm"},
	}, nil
}

func (f *fakeFilters) GetVenues(activityID string) ([]struct{ ID, Name string }, error) {
	switch activityID {
	case "260", "249":
		return []struct{ ID, Name string }{{ID: "9", Name: "Kent Ridge - Stadium"}}, nil
	}
	return nil, fmt.Errorf("unexpected activityID %q", activityID)
}

func (f *fakeFilters) GetSubVenues(venueID, activityID string) ([]struct{ ID, Name string }, error) {
	if venueID != "9" {
		return nil, fmt.Errorf("unexpected venueID %q", venueID)
	}
	return []struct{ ID, Name string }{{ID: "73", Name: "Stadium Field 1"}}, nil
}

func TestScrapeWith_BuildsCatalogAndFacilities(t *testing.T) {
	ff := &fakeFilters{}
	cat, facs, err := scrapeWith(context.Background(), ff, "5456-104358", "94", "NUS Halls & Residential Colleges")
	if err != nil {
		t.Fatalf("scrapeWith: %v", err)
	}
	if ff.selectGroupCalls != 1 || ff.initSessionCalls != 1 {
		t.Fatalf("session setup calls = select:%d init:%d, want 1/1", ff.selectGroupCalls, ff.initSessionCalls)
	}
	if cat.GroupOneID != "94" || cat.GroupOneName != "NUS Halls & Residential Colleges" {
		t.Fatalf("group one mismatch: %+v", cat)
	}
	if cat.GeneratedAt == "" {
		t.Fatalf("GeneratedAt not set")
	}
	if len(cat.Venues) != 1 {
		t.Fatalf("venues = %d, want 1", len(cat.Venues))
	}
	acts := cat.Venues[0].SubVenues[0].Activities
	if len(acts) != 2 {
		t.Fatalf("activities = %d, want 2", len(acts))
	}
	if acts[1].Activity != "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm" {
		t.Fatalf("typo activity name corrupted: %q", acts[1].Activity)
	}
	if acts[1].ActivityID != "249" || acts[1].VenueID != "9" || acts[1].SubVenueID != "73" {
		t.Fatalf("activity IDs mismatch: %+v", acts[1])
	}
	// Two activities collapse to one distinct (venue, sub_venue) facility.
	if len(facs) != 1 || facs[0].Venue != "Kent Ridge - Stadium" || facs[0].SubVenue != "Stadium Field 1" {
		t.Fatalf("facilities mismatch: %+v", facs)
	}
}
