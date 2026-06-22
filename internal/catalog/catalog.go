// Package catalog walks the REBOKS facility AJAX endpoints and produces the
// reboks-catalog.json artifact plus a deduped desired-state []model.Facility.
package catalog

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

// WriteCatalogJSON serializes cat to path as indented JSON. The JSON struct
// tags on model.Catalog (set in Phase 1) drive the on-disk field names so the
// file matches config.LoadCatalog's expectations.
func WriteCatalogJSON(path string, cat *model.Catalog) error {
	b, err := json.MarshalIndent(cat, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal catalog: %w", err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// deriveFacilities collapses the activity-grained catalog into distinct
// (venue, sub_venue) pairs, each tagged type=reboks, active=true. Order is
// first-seen so the output is deterministic for tests and diffs. ID stays 0:
// the numeric REBOKS IDs live in the JSON, not the Facility row.
func deriveFacilities(cat *model.Catalog) []model.Facility {
	seen := make(map[string]bool)
	var out []model.Facility
	for _, v := range cat.Venues {
		for _, sv := range v.SubVenues {
			key := v.Venue + "\x00" + sv.SubVenue
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, model.Facility{
				Venue:    v.Venue,
				SubVenue: sv.SubVenue,
				Type:     model.FacilityReboks,
				Active:   true,
			})
		}
	}
	return out
}
