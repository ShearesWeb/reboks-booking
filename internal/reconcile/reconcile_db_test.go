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

// schemaDDL mirrors internal/db.testSchemaDDL; reproduced here because that
// symbol is unexported (package db, test-only file). Kept in sync manually.
const schemaDDL = `
CREATE SCHEMA IF NOT EXISTS enum;

CREATE TYPE enum.facility_type AS ENUM ('sheares', 'reboks', 'nus', 'external');
CREATE TYPE enum.booking_status AS ENUM ('available', 'pending', 'conflicted', 'confirmed');

CREATE TABLE facilities (
    id SERIAL,
    venue TEXT NOT NULL,
    sub_venue TEXT NOT NULL,
    type enum.facility_type NOT NULL,
    active BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    CONSTRAINT facilities_pkey PRIMARY KEY (id),
    CONSTRAINT facilities_venue_sub_venue_key UNIQUE (venue, sub_venue)
);

CREATE TABLE booking_schedules (
    id SERIAL,
    facility_id INTEGER NOT NULL,
    day_of_week SMALLINT NOT NULL,
    hour SMALLINT NOT NULL,
    priority SMALLINT NOT NULL DEFAULT 100,
    reboks_activity TEXT,
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    CONSTRAINT booking_schedules_pkey PRIMARY KEY (id),
    CONSTRAINT booking_schedules_facility_id_fkey
        FOREIGN KEY (facility_id) REFERENCES facilities(id) ON UPDATE CASCADE ON DELETE CASCADE,
    CONSTRAINT booking_schedules_day_of_week_check CHECK (day_of_week BETWEEN 0 AND 6),
    CONSTRAINT booking_schedules_hour_check CHECK (hour BETWEEN 0 AND 23),
    CONSTRAINT booking_schedules_facility_day_hour_key UNIQUE (facility_id, day_of_week, hour)
);

CREATE TABLE facility_bookings (
    id SERIAL,
    facility_id INTEGER NOT NULL,
    booked_date DATE NOT NULL,
    hour SMALLINT NOT NULL,
    status enum.booking_status NOT NULL DEFAULT 'available',
    created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    CONSTRAINT facility_bookings_pkey PRIMARY KEY (id),
    CONSTRAINT facility_bookings_facility_id_fkey
        FOREIGN KEY (facility_id) REFERENCES facilities(id) ON UPDATE CASCADE ON DELETE CASCADE,
    CONSTRAINT facility_bookings_hour_check CHECK (hour BETWEEN 0 AND 23),
    CONSTRAINT facility_bookings_facility_date_hour_key UNIQUE (facility_id, booked_date, hour)
);
`

// openTestStore returns a *db.Store for integration tests. If TEST_DATABASE_URL
// is set it uses that DSN (schema must already be applied by the caller). Otherwise
// it spins up a throwaway postgres:16-alpine container, waits for readiness,
// and applies the schema above; everything is torn down via t.Cleanup.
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

	if err := s.ApplySchema(ctx, schemaDDL); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	return s
}

func TestReconcile_DB_AddUpdateDeactivate(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()

	// Seed one stale reboks facility that should be deactivated by reconcile.
	if err := store.InsertFacility(ctx, model.Facility{
		Venue: "ZZ Stale Venue", SubVenue: "Stale Sub", Type: model.FacilityReboks, Active: true,
	}); err != nil {
		t.Fatalf("seed insert: %v", err)
	}

	desired := []model.Facility{
		{Venue: "ZZ Reconcile Venue", SubVenue: "Sub A", Type: model.FacilityReboks, Active: true},
	}

	// First apply: inserts the desired row, deactivates the stale one.
	rep, err := reconcile.Run(ctx, store, desired, true)
	if err != nil {
		t.Fatalf("Run apply: %v", err)
	}
	if rep.Added < 1 {
		t.Fatalf("Added = %d, want >=1", rep.Added)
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

	// Verify the stale facility was soft-deleted (active=false), NOT removed.
	// ListReboksFacilities returns all rows including inactive ones.
	all, err := store.ListReboksFacilities(ctx)
	if err != nil {
		t.Fatalf("ListReboksFacilities: %v", err)
	}
	staleFound := false
	for _, f := range all {
		if f.Venue == "ZZ Stale Venue" && f.SubVenue == "Stale Sub" {
			staleFound = true
			if f.Active {
				t.Fatalf("stale facility still active=true after reconcile, want soft-deleted")
			}
		}
	}
	if !staleFound {
		t.Fatalf("stale facility row missing from DB: expected soft-delete (active=false), got hard-delete or row absent")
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
