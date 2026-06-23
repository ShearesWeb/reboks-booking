package reconcile

import (
	"context"
	"errors"
	"sync"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

// fakeStore is an in-memory storeIface for reconcile tests. It is safe under
// the planear worker pool (mutex-guarded). failOnInsertVenue, if non-empty,
// makes InsertFacility return an error for that venue to exercise report.Failure.
type fakeStore struct {
	mu                sync.Mutex
	existing          []model.Facility
	inserted          []model.Facility
	updated           []model.Facility
	deactivated       []int
	failOnInsertVenue string
	nextID            int
}

func (s *fakeStore) ListReboksFacilities(ctx context.Context) ([]model.Facility, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.Facility, len(s.existing))
	copy(out, s.existing)
	return out, nil
}

func (s *fakeStore) InsertFacility(ctx context.Context, f model.Facility) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failOnInsertVenue != "" && f.Venue == s.failOnInsertVenue {
		return errors.New("boom: insert failed for " + f.Venue)
	}
	s.inserted = append(s.inserted, f)
	return nil
}

func (s *fakeStore) UpdateFacility(ctx context.Context, f model.Facility) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updated = append(s.updated, f)
	return nil
}

func (s *fakeStore) DeactivateFacility(ctx context.Context, id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deactivated = append(s.deactivated, id)
	return nil
}
