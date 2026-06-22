//go:build dbtest

package reconcile_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile"
)

// openTestStore returns a *db.Store for integration tests. If TEST_DATABASE_URL
// is set it uses that DSN (schema must already be applied by the caller). Otherwise
// it spins up a throwaway postgres:16-alpine container, waits for readiness, and
// applies db.SchemaDDLForTests; everything is torn down via t.Cleanup.
func openTestStore(t *testing.T) *db.Store {
	t.Helper()

	if dsn := os.Getenv("TEST_DATABASE_URL"); dsn != "" {
		ctx := context.Background()
		s, err := db.New(ctx, dsn)
		if err != nil {
			t.Fatalf("db.New (TEST_DATABASE_URL): %v", err)
		}
		t.Cleanup(s.Close)
		return s
	}

	// No env var: self-managed Docker container.
	if exec.Command("docker", "info").Run() != nil {
		t.Skip("docker not available and TEST_DATABASE_URL not set")
	}

	const (
		pw   = "pgtest"
		dbnm = "reconcile_test"
	)
	name := fmt.Sprintf("reboks-reconcile-pg-%d", time.Now().UnixNano())
	runOut, err := exec.Command("docker", "run", "-d", "--name", name,
		"-e", "POSTGRES_PASSWORD="+pw,
		"-e", "POSTGRES_DB="+dbnm,
		"-P", "postgres:16-alpine").CombinedOutput()
	if err != nil {
		t.Fatalf("docker run: %v\n%s", err, runOut)
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", name).Run()
	})

	// Retry until docker port mapping appears.
	var hostPort string
	for try := 0; try < 15; try++ {
		portOut, perr := exec.Command("docker", "port", name, "5432/tcp").Output()
		if perr == nil {
			line := strings.SplitN(strings.TrimSpace(string(portOut)), "\n", 2)[0]
			if i := strings.LastIndex(line, ":"); i >= 0 {
				if p := line[i+1:]; p != "" {
					hostPort = p
					break
				}
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	if hostPort == "" {
		t.Fatalf("docker port: no host port mapping for %s after retries", name)
	}
	dsn := fmt.Sprintf("postgres://postgres:%s@127.0.0.1:%s/%s?sslmode=disable", pw, hostPort, dbnm)

	ctx := context.Background()
	deadline := time.Now().Add(30 * time.Second)
	var s *db.Store
	for {
		s, err = db.New(ctx, dsn)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("postgres not ready: %v", err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Cleanup(s.Close)

	if err := s.ApplySchema(ctx, db.SchemaDDLForTests); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	return s
}

// activeByVenue returns the active flag of the reboks facility (venue, sub_venue);
// the second return is false if no such row exists.
func activeByVenue(t *testing.T, store *db.Store, venue, sub string) (active, found bool) {
	t.Helper()
	all, err := store.ListReboksFacilities(context.Background())
	if err != nil {
		t.Fatalf("ListReboksFacilities: %v", err)
	}
	for _, f := range all {
		if f.Venue == venue && f.SubVenue == sub {
			return f.Active, true
		}
	}
	return false, false
}

func TestReconcile_DB_AddUpdateDeactivate(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()

	// Seed (1) a stale facility absent from desired -> should be soft-deleted, and
	// (2) a soft-deleted facility that reappears in desired -> should be reactivated
	// (this exercises planear's Update path -> store.UpdateFacility).
	if err := store.InsertFacility(ctx, model.Facility{
		Venue: "ZZ Stale Venue", SubVenue: "Stale Sub", Type: model.FacilityReboks, Active: true,
	}); err != nil {
		t.Fatalf("seed stale insert: %v", err)
	}
	if err := store.InsertFacility(ctx, model.Facility{
		Venue: "ZZ Reappear Venue", SubVenue: "Reappear Sub", Type: model.FacilityReboks, Active: true,
	}); err != nil {
		t.Fatalf("seed reappear insert: %v", err)
	}
	reappearID, err := store.FacilityIDByVenue(ctx, "ZZ Reappear Venue", "Reappear Sub")
	if err != nil {
		t.Fatalf("FacilityIDByVenue (reappear seed): %v", err)
	}
	// Soft-delete it so the desired (active=true) row differs from the DB row,
	// forcing an UPDATE rather than an insert/no-op.
	if err := store.DeactivateFacility(ctx, reappearID); err != nil {
		t.Fatalf("seed deactivate: %v", err)
	}
	if active, _ := activeByVenue(t, store, "ZZ Reappear Venue", "Reappear Sub"); active {
		t.Fatalf("precondition: reappear facility should be inactive before reconcile")
	}

	desired := []model.Facility{
		{Venue: "ZZ Reconcile Venue", SubVenue: "Sub A", Type: model.FacilityReboks, Active: true},
		{Venue: "ZZ Reappear Venue", SubVenue: "Reappear Sub", Type: model.FacilityReboks, Active: true},
	}

	// First apply: inserts the new row, updates (reactivates) the reappearing row,
	// deactivates the stale one.
	rep, err := reconcile.Run(ctx, store, desired, true)
	if err != nil {
		t.Fatalf("Run apply: %v", err)
	}
	if rep.Added < 1 {
		t.Fatalf("Added = %d, want >=1", rep.Added)
	}
	if rep.Updated < 1 {
		t.Fatalf("Updated = %d, want >=1 (reactivated reappearing row)", rep.Updated)
	}
	if rep.Failed != 0 {
		t.Fatalf("Failed = %d, want 0", rep.Failed)
	}

	// Verify the new facility exists (DB assigned it an id).
	id, err := store.FacilityIDByVenue(ctx, "ZZ Reconcile Venue", "Sub A")
	if err != nil {
		t.Fatalf("FacilityIDByVenue (new): %v", err)
	}
	if id == 0 {
		t.Fatalf("new facility not found in DB")
	}

	// Verify the reappearing facility was UPDATED to active=true (same id, mutated
	// in place — not delete+reinsert).
	active, found := activeByVenue(t, store, "ZZ Reappear Venue", "Reappear Sub")
	if !found {
		t.Fatalf("reappearing facility missing from DB after reconcile")
	}
	if !active {
		t.Fatalf("reappearing facility still active=false after reconcile, want reactivated via UpdateFacility")
	}
	reappearID2, err := store.FacilityIDByVenue(ctx, "ZZ Reappear Venue", "Reappear Sub")
	if err != nil {
		t.Fatalf("FacilityIDByVenue (reappear post): %v", err)
	}
	if reappearID2 != reappearID {
		t.Fatalf("reappearing facility id changed (%d -> %d): expected in-place update, not delete+insert", reappearID, reappearID2)
	}

	// Verify the stale facility was soft-deleted (active=false), NOT removed.
	staleActive, staleFound := activeByVenue(t, store, "ZZ Stale Venue", "Stale Sub")
	if !staleFound {
		t.Fatalf("stale facility row missing from DB: expected soft-delete (active=false), got hard-delete")
	}
	if staleActive {
		t.Fatalf("stale facility still active=true after reconcile, want soft-deleted")
	}

	// Second apply with the same desired set: idempotent, zero changes.
	rep2, err := reconcile.Run(ctx, store, desired, true)
	if err != nil {
		t.Fatalf("Run apply (2): %v", err)
	}
	if rep2.Added != 0 || rep2.Updated != 0 {
		t.Fatalf("second apply not idempotent: %+v", rep2)
	}
}
