// Package reconcile syncs the scraped REBOKS catalog into the intranet
// facilities table (type='reboks') via the planear diff/apply engine.
package reconcile

import (
	"context"

	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/algebananazzzzz/planear/pkg/core/apply"
	"github.com/algebananazzzzz/planear/pkg/core/diff"
	"github.com/algebananazzzzz/planear/pkg/types"
)

var _ = apply.ExecuteOperations[model.Facility]

// Report summarizes a reconcile run.
type Report struct {
	Added       int
	Updated     int
	Deactivated int
	Failed      int
}

// facilityKey is the planear map key for a Facility: venue + NUL + sub_venue.
// The NUL separator is unambiguous (it cannot appear inside a venue name).
func facilityKey(venue, subVenue string) string {
	return venue + "\x00" + subVenue
}

// storeIface is the subset of *db.Store reconcile needs. *db.Store satisfies it.
type storeIface interface {
	ListReboksFacilities(ctx context.Context) ([]model.Facility, error)
	InsertFacility(ctx context.Context, f model.Facility) error
	UpdateFacility(ctx context.Context, f model.Facility) error
	DeactivateFacility(ctx context.Context, id int) error
}

// Run reconciles desired facilities into the facilities table (type='reboks').
// When apply is false it computes the plan and reports counts without writing.
func Run(ctx context.Context, store *db.Store, desired []model.Facility, apply bool) (*Report, error) {
	return run(ctx, store, desired, apply)
}

func run(ctx context.Context, store storeIface, desired []model.Facility, applyChanges bool) (*Report, error) {
	actualList, err := store.ListReboksFacilities(ctx)
	if err != nil {
		return nil, err
	}

	desiredMap := make(map[string]model.Facility, len(desired))
	for _, f := range desired {
		// Force the reconciled shape so DeepEqual compares only the columns we
		// own: catalog carries no DB id, and every desired row is active reboks.
		f.ID = 0
		f.Type = model.FacilityReboks
		f.Active = true
		desiredMap[facilityKey(f.Venue, f.SubVenue)] = f
	}
	actualMap := make(map[string]model.Facility, len(actualList))
	for _, f := range actualList {
		// Drop the DB id from the diff key-space so an unchanged (venue,sub,
		// type,active) row does not register as an update purely due to id.
		cmp := f
		cmp.ID = 0
		actualMap[facilityKey(f.Venue, f.SubVenue)] = cmp
	}

	plan, err := diff.ComputePlanDiff(desiredMap, actualMap, func(model.Facility) error { return nil })
	if err != nil {
		return nil, err
	}

	if !applyChanges {
		return &Report{
			Added:       len(plan.Additions),
			Updated:     len(plan.Updates),
			Deactivated: len(plan.Deletions),
		}, nil
	}

	return applyPlan(ctx, store, actualList, plan)
}

func applyPlan(ctx context.Context, store storeIface, actual []model.Facility, plan types.Plan[model.Facility]) (*Report, error) {
	return &Report{}, nil
}
