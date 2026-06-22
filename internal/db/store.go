// Package db is the pgxpool-backed store for facilities, booking_schedules,
// and facility_bookings. Connect as the Postgres owner role (bypasses RLS).
// All methods take ctx first and are goroutine-safe (pool, not single conn).
package db

import (
	"context"
	"fmt"

	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store wraps a pgxpool.Pool.
type Store struct {
	pool *pgxpool.Pool
}

// New opens a pool and verifies connectivity.
func New(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("pgxpool.New: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases the pool.
func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

// ApplySchema executes arbitrary DDL against the pool. It is intended for test
// helpers that need to bootstrap a throwaway database (e.g. integration tests
// in other packages that cannot access the unexported testSchemaDDL constant).
func (s *Store) ApplySchema(ctx context.Context, ddl string) error {
	if _, err := s.pool.Exec(ctx, ddl); err != nil {
		return fmt.Errorf("apply schema: %w", err)
	}
	return nil
}

// ListReboksFacilities returns every type='reboks' facility (active or not).
func (s *Store) ListReboksFacilities(ctx context.Context) ([]model.Facility, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, venue, sub_venue, type, active FROM facilities WHERE type = 'reboks' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("query reboks facilities: %w", err)
	}
	defer rows.Close()
	var out []model.Facility
	for rows.Next() {
		var f model.Facility
		if err := rows.Scan(&f.ID, &f.Venue, &f.SubVenue, &f.Type, &f.Active); err != nil {
			return nil, fmt.Errorf("scan facility: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// InsertFacility inserts a catalog row; idempotent on (venue, sub_venue).
func (s *Store) InsertFacility(ctx context.Context, f model.Facility) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO facilities (venue, sub_venue, type, active)
		 VALUES ($1, $2, $3, $4)
		 ON CONFLICT (venue, sub_venue) DO NOTHING`,
		f.Venue, f.SubVenue, f.Type, f.Active)
	if err != nil {
		return fmt.Errorf("insert facility: %w", err)
	}
	return nil
}

// UpdateFacility updates the mutable columns of a facility by id.
func (s *Store) UpdateFacility(ctx context.Context, f model.Facility) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE facilities SET venue=$1, sub_venue=$2, type=$3, active=$4, updated_at=now() WHERE id=$5`,
		f.Venue, f.SubVenue, f.Type, f.Active, f.ID)
	if err != nil {
		return fmt.Errorf("update facility %d: %w", f.ID, err)
	}
	return nil
}

// DeactivateFacility soft-deletes by id (active=false). Hard delete is never
// used: FK ON DELETE CASCADE would wipe schedules + bookings (§4).
func (s *Store) DeactivateFacility(ctx context.Context, id int) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE facilities SET active=false, updated_at=now() WHERE id=$1`, id)
	if err != nil {
		return fmt.Errorf("deactivate facility %d: %w", id, err)
	}
	return nil
}

// FacilityIDByVenue resolves a facility id; pgx.ErrNoRows if absent.
func (s *Store) FacilityIDByVenue(ctx context.Context, venue, subVenue string) (int, error) {
	var id int
	err := s.pool.QueryRow(ctx,
		`SELECT id FROM facilities WHERE venue=$1 AND sub_venue=$2`, venue, subVenue).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}
