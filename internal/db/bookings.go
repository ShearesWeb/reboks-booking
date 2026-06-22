package db

import (
	"context"
	"fmt"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

// InsertBooking writes one secured hour. status is left to the DB DEFAULT
// ('available'); the claims trigger owns it downstream (§6). Idempotent on
// (facility_id, booked_date, hour).
func (s *Store) InsertBooking(ctx context.Context, b model.FacilityBooking) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO facility_bookings (facility_id, booked_date, hour)
		VALUES ($1, $2, $3)
		ON CONFLICT (facility_id, booked_date, hour) DO NOTHING`,
		b.FacilityID, b.BookedDate, b.Hour)
	if err != nil {
		return fmt.Errorf("insert booking (fac=%d hr=%d): %w", b.FacilityID, b.Hour, err)
	}
	return nil
}

// HasColumn reports whether table.column exists in the current schema.
// Used by seed-schedules as a fail-fast preflight before the migration lands.
func (s *Store) HasColumn(ctx context.Context, table, column string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_name = $1 AND column_name = $2
		)`, table, column).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("has column %s.%s: %w", table, column, err)
	}
	return exists, nil
}
