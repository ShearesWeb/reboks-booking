package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func sampleCatalog() *model.Catalog {
	return &model.Catalog{
		GeneratedAt:  "2026-06-22T09:00:00+08:00",
		GroupOneID:   "94",
		GroupOneName: "NUS Halls & Residential Colleges",
		Venues: []model.CatalogVenue{
			{
				Venue: "Kent Ridge - Stadium",
				SubVenues: []model.CatalogSubVenue{
					{
						SubVenue: "Stadium Field 1",
						Activities: []model.CatalogActivity{
							{Activity: "Stadium Field No 1 (Halls/RCs)", ActivityID: "260", VenueID: "9", SubVenueID: "73"},
							{Activity: "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm", ActivityID: "249", VenueID: "9", SubVenueID: "73"},
						},
					},
				},
			},
		},
	}
}

func TestWriteCatalogJSON_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "reboks-catalog.json")
	if err := WriteCatalogJSON(path, sampleCatalog()); err != nil {
		t.Fatalf("WriteCatalogJSON: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	// INVARIANT: the typo'd activity name must survive byte-for-byte.
	if !strings.Contains(string(raw), `Field No 1 (Halls/RCs) - After Hours (Start 9.30pm`) {
		t.Fatalf("typo activity name not preserved in JSON:\n%s", raw)
	}
	if !strings.Contains(string(raw), "\n") {
		t.Fatalf("expected indented JSON, got single line")
	}

	got, err := config.LoadCatalog(path)
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	if got.GroupOneID != "94" {
		t.Fatalf("GroupOneID = %q, want 94", got.GroupOneID)
	}
	if len(got.Venues) != 1 || len(got.Venues[0].SubVenues) != 1 {
		t.Fatalf("venue/subvenue shape mismatch: %+v", got.Venues)
	}
	acts := got.Venues[0].SubVenues[0].Activities
	if len(acts) != 2 || acts[1].ActivityID != "249" {
		t.Fatalf("activities mismatch: %+v", acts)
	}
}

func TestDeriveFacilities_DedupesAndMarksReboks(t *testing.T) {
	cat := sampleCatalog()
	// Add a second subVenue under the same venue, and a duplicate (venue,sub)
	// reachable via a different activity to prove dedupe.
	cat.Venues[0].SubVenues = append(cat.Venues[0].SubVenues, model.CatalogSubVenue{
		SubVenue: "Stadium Field 1", // same key as the first sub-venue
		Activities: []model.CatalogActivity{
			{Activity: "Some Other Activity", ActivityID: "999", VenueID: "9", SubVenueID: "73"},
		},
	})
	cat.Venues = append(cat.Venues, model.CatalogVenue{
		Venue: "University Sports Centre - Sports Hall",
		SubVenues: []model.CatalogSubVenue{
			{SubVenue: "Whole USC Sport Halls", Activities: []model.CatalogActivity{
				{Activity: "USC Hall (Halls/RCs) - After Hours (Start 9.30pm)", ActivityID: "296", VenueID: "40", SubVenueID: "163"},
			}},
		},
	})

	facs := deriveFacilities(cat)
	if len(facs) != 2 {
		t.Fatalf("expected 2 distinct facilities, got %d: %+v", len(facs), facs)
	}
	for _, f := range facs {
		if f.Type != model.FacilityReboks {
			t.Errorf("facility %q/%q type = %q, want reboks", f.Venue, f.SubVenue, f.Type)
		}
		if !f.Active {
			t.Errorf("facility %q/%q not active", f.Venue, f.SubVenue)
		}
		if f.ID != 0 {
			t.Errorf("facility %q/%q ID = %d, want 0 (catalog carries no DB id)", f.Venue, f.SubVenue, f.ID)
		}
	}
	// Deterministic order: first-seen wins.
	if facs[0].Venue != "Kent Ridge - Stadium" || facs[0].SubVenue != "Stadium Field 1" {
		t.Fatalf("facs[0] = %+v, want Kent Ridge - Stadium / Stadium Field 1", facs[0])
	}
	if facs[1].Venue != "University Sports Centre - Sports Hall" {
		t.Fatalf("facs[1] = %+v, want USC venue", facs[1])
	}
}
