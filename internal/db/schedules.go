package db

import (
	"context"
	"fmt"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

// UpsertSchedule inserts or updates a schedule row by its unique
// (facility_id, day_of_week, hour) key, refreshing priority + reboks_activity.
func (s *Store) UpsertSchedule(ctx context.Context, bs model.BookingSchedule) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO booking_schedules (facility_id, day_of_week, hour, priority, reboks_activity)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (facility_id, day_of_week, hour)
		DO UPDATE SET priority = EXCLUDED.priority,
		              reboks_activity = EXCLUDED.reboks_activity,
		              updated_at = now()`,
		bs.FacilityID, bs.DayOfWeek, bs.Hour, bs.Priority, bs.ReboksActivity)
	if err != nil {
		return fmt.Errorf("upsert schedule (fac=%d dow=%d hr=%d): %w", bs.FacilityID, bs.DayOfWeek, bs.Hour, err)
	}
	return nil
}
