// Package db is the pgxpool-backed store for facilities and
// facility_single_schedules. Connect as the Postgres owner role (bypasses RLS,
// and the bot is the only writer of dated availability). All methods take ctx
// first and are goroutine-safe (pool, not single conn).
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

// ListReboksFacilities returns every type='reboks' facility.
func (s *Store) ListReboksFacilities(ctx context.Context) ([]model.Facility, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, venue, sub_venue, type FROM facilities WHERE type = 'reboks' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("query reboks facilities: %w", err)
	}
	defer rows.Close()
	var out []model.Facility
	for rows.Next() {
		var f model.Facility
		if err := rows.Scan(&f.ID, &f.Venue, &f.SubVenue, &f.Type); err != nil {
			return nil, fmt.Errorf("scan facility: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
