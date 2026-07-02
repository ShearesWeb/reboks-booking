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
