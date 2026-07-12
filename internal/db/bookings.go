package db

import (
	"context"
	"fmt"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

// ListBookedSlots returns the facility_bookings rows for the given dates, used
// by the catch-up wave to collate the still-needed set (desired minus already
// secured) before firing.
func (s *Store) ListBookedSlots(ctx context.Context, dates []time.Time) ([]model.FacilityBooking, error) {
	if len(dates) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx,
		`SELECT facility_id, booked_date, hour FROM facility_bookings WHERE booked_date = ANY($1)`, dates)
	if err != nil {
		return nil, fmt.Errorf("query booked slots: %w", err)
	}
	defer rows.Close()
	var out []model.FacilityBooking
	for rows.Next() {
		var b model.FacilityBooking
		if err := rows.Scan(&b.FacilityID, &b.BookedDate, &b.Hour); err != nil {
			return nil, fmt.Errorf("scan booked slot: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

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
