package db

import (
	"context"
	"fmt"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

// ListSingleSchedules returns the facility_single_schedules rows for the given
// dates, used by the catch-up wave to collate the still-needed set (desired
// minus already secured) before firing.
func (s *Store) ListSingleSchedules(ctx context.Context, dates []time.Time) ([]model.FacilitySingleSchedule, error) {
	if len(dates) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx,
		`SELECT facility_id, date, hour FROM facility_single_schedules WHERE date = ANY($1)`, dates)
	if err != nil {
		return nil, fmt.Errorf("query single schedules: %w", err)
	}
	defer rows.Close()
	var out []model.FacilitySingleSchedule
	for rows.Next() {
		var b model.FacilitySingleSchedule
		if err := rows.Scan(&b.FacilityID, &b.Date, &b.Hour); err != nil {
			return nil, fmt.Errorf("scan single schedule: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// InsertSingleSchedule publishes one secured hour as dated availability. The bot
// connects as the table owner; authenticated has SELECT only, so this is the sole
// write path. Idempotent on (facility_id, date, hour).
func (s *Store) InsertSingleSchedule(ctx context.Context, b model.FacilitySingleSchedule) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO facility_single_schedules (facility_id, date, hour)
		VALUES ($1, $2, $3)
		ON CONFLICT (facility_id, date, hour) DO NOTHING`,
		b.FacilityID, b.Date, b.Hour)
	if err != nil {
		return fmt.Errorf("insert single schedule (fac=%d hr=%d): %w", b.FacilityID, b.Hour, err)
	}
	return nil
}
