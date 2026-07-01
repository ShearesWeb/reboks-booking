package db

import (
	"database/sql"
	"fmt"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/formatters"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

// FacilitiesTableExists reports whether public.facilities exists.
func FacilitiesTableExists(db *sql.DB) (bool, error) {
	var exists bool
	err := db.QueryRow(`SELECT to_regclass('public.facilities') IS NOT NULL;`).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("error checking if facilities table exists: %w", err)
	}
	return exists, nil
}

// GetAllFacilities returns active type='reboks' facilities keyed by identity.
// Active-only means a re-appearing deactivated facility is seen as an addition,
// which UpsertFacility reactivates via ON CONFLICT.
func GetAllFacilities(db *sql.DB) (types.FacilityMap, error) {
	exists, err := FacilitiesTableExists(db)
	if err != nil {
		return nil, err
	}
	if !exists {
		return make(types.FacilityMap), nil
	}

	rows, err := db.Query(
		`SELECT venue, sub_venue FROM facilities WHERE type='reboks' AND active=true`)
	if err != nil {
		return nil, fmt.Errorf("error fetching facilities: %w", err)
	}
	defer rows.Close()

	out := make(types.FacilityMap)
	for rows.Next() {
		var r types.FacilityRecord
		if err := rows.Scan(&r.Venue, &r.SubVenue); err != nil {
			return nil, fmt.Errorf("error scanning facility row: %w", err)
		}
		out[formatters.ExtractFacilityKey(r)] = r
	}
	return out, rows.Err()
}

// UpsertFacility inserts a facility (type=reboks, active=true) or, on conflict,
// reactivates it. Handles both first insert and reactivation.
//
// The (venue, sub_venue) UNIQUE key is global — it spans all facility types
// (this table also holds 'sheares' rows, unlike intranet's single-domain ccas).
// So the conflict update is scoped `WHERE facilities.type = 'reboks'` and does
// NOT re-assert type: reboks reconcile must never flip a non-reboks row. If a
// (venue, sub_venue) is already owned by another type, the conflict update is a
// no-op and that row is left untouched.
func UpsertFacility(db *sql.DB, r types.FacilityRecord) error {
	_, err := db.Exec(
		`INSERT INTO facilities (venue, sub_venue, type, active)
		 VALUES ($1, $2, 'reboks', true)
		 ON CONFLICT (venue, sub_venue)
		 DO UPDATE SET active = true, updated_at = now()
		 WHERE facilities.type = 'reboks'`,
		r.Venue, r.SubVenue)
	if err != nil {
		return fmt.Errorf("upsert facility (%s / %s): %w", r.Venue, r.SubVenue, err)
	}
	return nil
}

// DeactivateFacility soft-deletes a facility by identity (active=false). Hard
// delete is never used: FK cascades would wipe schedules + bookings.
func DeactivateFacility(db *sql.DB, venue, subVenue string) error {
	_, err := db.Exec(
		`UPDATE facilities SET active=false, updated_at=now()
		 WHERE venue=$1 AND sub_venue=$2 AND type='reboks'`,
		venue, subVenue)
	if err != nil {
		return fmt.Errorf("deactivate facility (%s / %s): %w", venue, subVenue, err)
	}
	return nil
}
