package config

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

// LoadCatalog reads config/reboks-catalog.json into a *model.Catalog.
func LoadCatalog(path string) (*model.Catalog, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read catalog %q: %w", path, err)
	}
	var c model.Catalog
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("parse catalog %q: %w", path, err)
	}
	return &c, nil
}

// CatalogIndex resolves (venue, subVenue, activity) -> numeric REBOKS IDs.
// The key uses NUL separators because venue/sub-venue strings never contain NUL.
type CatalogIndex struct {
	byKey map[string]model.ReboksIDs
}

func catalogKey(venue, subVenue, activity string) string {
	return venue + "\x00" + subVenue + "\x00" + activity
}

// NewCatalogIndex flattens the nested catalog into a lookup map.
func NewCatalogIndex(c *model.Catalog) *CatalogIndex {
	ix := &CatalogIndex{byKey: make(map[string]model.ReboksIDs)}
	for _, v := range c.Venues {
		for _, sv := range v.SubVenues {
			for _, a := range sv.Activities {
				ix.byKey[catalogKey(v.Venue, sv.SubVenue, a.Activity)] = model.ReboksIDs{
					ActivityID: a.ActivityID,
					VenueID:    a.VenueID,
					SubVenueID: a.SubVenueID,
				}
			}
		}
	}
	return ix
}

// Lookup returns the IDs for an exact (venue, subVenue, activity) triple.
// Match is exact-string per the REBOKS findByName INVARIANT (§1).
func (ix *CatalogIndex) Lookup(venue, subVenue, activity string) (model.ReboksIDs, bool) {
	ids, ok := ix.byKey[catalogKey(venue, subVenue, activity)]
	return ids, ok
}
