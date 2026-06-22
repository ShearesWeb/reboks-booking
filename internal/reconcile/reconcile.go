// Package reconcile syncs the scraped REBOKS catalog into the intranet
// facilities table (type='reboks') via the planear diff/apply engine.
package reconcile

import (
	"context"
	"errors"

	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/algebananazzzzz/planear/pkg/core/apply"
	"github.com/algebananazzzzz/planear/pkg/core/diff"
	"github.com/algebananazzzzz/planear/pkg/types"
)

// ErrPartialFailure is returned by Run (apply mode) when one or more per-op
// failures occurred. The Report is still populated with partial success counts.
var ErrPartialFailure = errors.New("reconcile: one or more operations failed")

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
	// actualByKey lets OnDelete and OnUpdate find the DB id for a key (the diff
	// record has id zeroed in run(); look it up by key).
	actualByKey := make(map[string]model.Facility, len(actual))
	for _, f := range actual {
		actualByKey[facilityKey(f.Venue, f.SubVenue)] = f
	}

	report, err := apply.ExecuteOperations(apply.ExecuteOperationsParams[model.Facility]{
		Plan:         plan,
		FormatRecord: func(f model.Facility) string { return f.Venue + " / " + f.SubVenue },
		FormatKey:    func(k string) string { return k },
		OnAdd: func(a types.RecordAddition[model.Facility]) error {
			f := a.New
			f.Type = model.FacilityReboks
			f.Active = true
			return store.InsertFacility(ctx, f)
		},
		OnUpdate: func(u types.RecordUpdate[model.Facility]) error {
			// u.Old.ID was zeroed in run(); recover the real id by key.
			real := actualByKey[u.Key]
			f := u.New
			f.ID = real.ID
			f.Type = model.FacilityReboks
			return store.UpdateFacility(ctx, f)
		},
		OnDelete: func(d types.RecordDeletion[model.Facility]) error {
			// SOFT delete only: FK cascades make a hard delete destructive.
			real := actualByKey[d.Key]
			return store.DeactivateFacility(ctx, real.ID)
		},
		FinalizeOn: types.FinalizeOnAnySuccess,
	})
	if err != nil {
		return nil, err
	}

	// GOTCHA: planear's ExecuteOperations returns nil on per-op failures; they
	// live in report.Failure, not err. We inspect report.Failure and convert to
	// ErrPartialFailure so callers checking `if err != nil` are not silently
	// misled. The populated Report is still returned alongside the error so
	// callers can read rep.Added/Updated/Deactivated/Failed for partial results.
	rep := &Report{
		Added:       len(report.Success.Additions),
		Updated:     len(report.Success.Updates),
		Deactivated: len(report.Success.Deletions),
		Failed: len(report.Failure.Additions) +
			len(report.Failure.Updates) +
			len(report.Failure.Deletions),
	}
	if rep.Failed > 0 {
		return rep, ErrPartialFailure
	}
	return rep, nil
}
