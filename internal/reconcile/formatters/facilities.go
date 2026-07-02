package formatters

import (
	"fmt"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

// ExtractFacilityKey is the planear map key: venue + NUL + sub_venue. The NUL
// separator cannot appear inside a venue name, so the key is unambiguous.
func ExtractFacilityKey(r types.FacilityRecord) string {
	return r.Venue + "\x00" + r.SubVenue
}

// FormatFacilityKey renders a key for human-readable plan output.
func FormatFacilityKey(key string) string {
	venue, subVenue := key, ""
	for i := 0; i < len(key); i++ {
		if key[i] == '\x00' {
			venue, subVenue = key[:i], key[i+1:]
			break
		}
	}
	return fmt.Sprintf("%s / %s", venue, subVenue)
}

// FormatFacilityRecord renders a record for human-readable plan output.
func FormatFacilityRecord(r types.FacilityRecord) string {
	return fmt.Sprintf("Venue: %s, SubVenue: %s", r.Venue, r.SubVenue)
}
