// Package catalog walks the REBOKS facility AJAX endpoints and produces the
// reboks-catalog.json artifact plus a deduped desired-state []model.Facility.
package catalog

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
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

// WriteFacilitiesCSV writes a deterministic venue,sub_venue CSV (sorted by
// venue then sub_venue) — the source of truth for the facilities reconcile.
func WriteFacilitiesCSV(path string, facs []model.Facility) error {
	sorted := make([]model.Facility, len(facs))
	copy(sorted, facs)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Venue != sorted[j].Venue {
			return sorted[i].Venue < sorted[j].Venue
		}
		return sorted[i].SubVenue < sorted[j].SubVenue
	})

	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create facilities csv: %w", err)
	}
	defer f.Close()

	w := csv.NewWriter(f)
	if err := w.Write([]string{"venue", "sub_venue"}); err != nil {
		return fmt.Errorf("write header: %w", err)
	}
	for _, fac := range sorted {
		if err := w.Write([]string{fac.Venue, fac.SubVenue}); err != nil {
			return fmt.Errorf("write row: %w", err)
		}
	}
	w.Flush()
	return w.Error()
}

// groupOneId is the REBOKS "NUS Halls & Residential Colleges" group-one filter
// id; constant for this bot. The CLI passes it into Scrape.
const groupOneId = "94"

// filterClient is the subset of *reboks.Client that Scrape needs: session
// setup plus the four nested AJAX getters. *reboks.Client satisfies it; tests
// substitute a fake.
type filterClient interface {
	SelectGroup(sid string) error
	InitExclusiveSession() error
	GetCategories(groupOneID string) ([]struct{ ID, Name string }, error)
	GetActivities(categoryID string) ([]struct{ ID, Name string }, error)
	GetVenues(activityID string) ([]struct{ ID, Name string }, error)
	GetSubVenues(venueID, activityID string) ([]struct{ ID, Name string }, error)
}

// Scrape logs the client into the group + exclusive session, then walks the
// four nested AJAX endpoints to build the full activity-grained catalog plus a
// deduped desired-state []model.Facility. sid is the supplementary group id
// used for SelectGroup.
func Scrape(ctx context.Context, c *reboks.Client, sid, groupOneID, groupOneName string) (*model.Catalog, []model.Facility, error) {
	return scrapeWith(ctx, c, sid, groupOneID, groupOneName)
}

func scrapeWith(ctx context.Context, c filterClient, sid, groupOneID, groupOneName string) (*model.Catalog, []model.Facility, error) {
	if err := c.SelectGroup(sid); err != nil {
		return nil, nil, fmt.Errorf("select group: %w", err)
	}
	if err := c.InitExclusiveSession(); err != nil {
		return nil, nil, fmt.Errorf("init exclusive session: %w", err)
	}

	cat := &model.Catalog{
		GeneratedAt:  time.Now().Format(time.RFC3339),
		GroupOneID:   groupOneID,
		GroupOneName: groupOneName,
	}

	// venueIdx[venue] -> index into cat.Venues; subIdx[venue\x00sub] -> index
	// into that venue's SubVenues. Keeps the tree merged across activities that
	// share a (venue, sub_venue).
	venueIdx := make(map[string]int)
	subIdx := make(map[string]int)

	cats, err := c.GetCategories(groupOneID)
	if err != nil {
		return nil, nil, fmt.Errorf("get categories: %w", err)
	}
	for _, category := range cats {
		acts, err := c.GetActivities(category.ID)
		if err != nil {
			return nil, nil, fmt.Errorf("get activities for category %s: %w", category.ID, err)
		}
		for _, act := range acts {
			venues, err := c.GetVenues(act.ID)
			if err != nil {
				return nil, nil, fmt.Errorf("get venues for activity %s: %w", act.ID, err)
			}
			for _, ven := range venues {
				subs, err := c.GetSubVenues(ven.ID, act.ID)
				if err != nil {
					return nil, nil, fmt.Errorf("get sub-venues for venue %s/activity %s: %w", ven.ID, act.ID, err)
				}
				for _, sub := range subs {
					vi, ok := venueIdx[ven.Name]
					if !ok {
						cat.Venues = append(cat.Venues, model.CatalogVenue{Venue: ven.Name})
						vi = len(cat.Venues) - 1
						venueIdx[ven.Name] = vi
					}
					sk := ven.Name + "\x00" + sub.Name
					si, ok := subIdx[sk]
					if !ok {
						cat.Venues[vi].SubVenues = append(cat.Venues[vi].SubVenues, model.CatalogSubVenue{SubVenue: sub.Name})
						si = len(cat.Venues[vi].SubVenues) - 1
						subIdx[sk] = si
					}
					cat.Venues[vi].SubVenues[si].Activities = append(
						cat.Venues[vi].SubVenues[si].Activities,
						model.CatalogActivity{
							Activity:   act.Name,
							ActivityID: act.ID,
							VenueID:    ven.ID,
							SubVenueID: sub.ID,
						},
					)
				}
			}
		}
	}

	return cat, deriveFacilities(cat), nil
}

// DeriveFacilities is the exported form of deriveFacilities for callers (the
// reconcile CLI) that load a catalog from disk and need its desired-state
// facility set without re-scraping.
func DeriveFacilities(cat *model.Catalog) []model.Facility {
	return deriveFacilities(cat)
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
