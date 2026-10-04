package booking

import (
	"os"
	"strings"
)

// venueSearchVenues reads REBOKS_VENUE_SEARCH: a comma-separated list of exact
// catalog venue names whose courts are searched with ONE empty-court-filter
// search and booked with ONE add-to-cart, instead of one search per court.
// Empty (the default) keeps today's per-court behaviour everywhere.
func venueSearchVenues() map[string]bool {
	out := map[string]bool{}
	for _, v := range strings.Split(os.Getenv("REBOKS_VENUE_SEARCH"), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out[v] = true
		}
	}
	return out
}
