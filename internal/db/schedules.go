package db

import (
	"context"
	"fmt"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

// ScheduleRow is a booking_schedules row joined with its facility's venue.
type ScheduleRow struct {
	FacilityID     int
	Venue          string
	SubVenue       string
	DayOfWeek      int
	Hour           int
	Priority       int
	ReboksActivity string
}

// ReadSchedules returns the live-fire recipe: active reboks schedules,
// priority-ascending (lower fires first). reboks_activity may be NULL in the
// table; COALESCE to "" so the scan target is a plain string.
func (s *Store) ReadSchedules(ctx context.Context) ([]ScheduleRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT bs.facility_id, f.venue, f.sub_venue, bs.day_of_week, bs.hour,
		       bs.priority, COALESCE(bs.reboks_activity, '')
		FROM booking_schedules bs
		JOIN facilities f ON f.id = bs.facility_id
		WHERE f.type = 'reboks' AND f.active = true
		ORDER BY bs.priority ASC, bs.facility_id, bs.day_of_week, bs.hour`)
	if err != nil {
		return nil, fmt.Errorf("query schedules: %w", err)
	}
	defer rows.Close()
	var out []ScheduleRow
	for rows.Next() {
		var r ScheduleRow
		if err := rows.Scan(&r.FacilityID, &r.Venue, &r.SubVenue, &r.DayOfWeek, &r.Hour, &r.Priority, &r.ReboksActivity); err != nil {
			return nil, fmt.Errorf("scan schedule: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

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
