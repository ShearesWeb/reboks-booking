package validators

import (
	"errors"
	"strings"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

// ValidateFacility checks a facilities row has non-empty venue and sub_venue.
func ValidateFacility(r types.FacilityRecord) error {
	if strings.TrimSpace(r.Venue) == "" {
		return errors.New("invalid venue: must not be empty")
	}
	if strings.TrimSpace(r.SubVenue) == "" {
		return errors.New("invalid sub_venue: must not be empty")
	}
	return nil
}
