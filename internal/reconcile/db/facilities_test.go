//go:build dbtest

package db_test

import (
	"database/sql"
	"os"
	"testing"

	rdb "github.com/ShearesWeb/reboks-booking/internal/reconcile/db"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/formatters"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

// TEST_DATABASE_URL must point at a Postgres with the intranet facilities DDL applied.
func openTestDB(t *testing.T) *sql.DB {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	d, err := rdb.LoadDBClient(dsn)
	if err != nil {
		t.Fatalf("LoadDBClient: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Exec("DELETE FROM facilities WHERE type='reboks'"); d.Close() })
	_, _ = d.Exec("DELETE FROM facilities WHERE type='reboks'")
	return d
}

func TestUpsertGetDeactivateReactivate(t *testing.T) {
	d := openTestDB(t)
	rec := types.FacilityRecord{Venue: "V1", SubVenue: "S1"}
	key := formatters.ExtractFacilityKey(rec)

	if err := rdb.UpsertFacility(d, rec); err != nil {
		t.Fatalf("UpsertFacility insert: %v", err)
	}
	m, err := rdb.GetAllFacilities(d)
	if err != nil {
		t.Fatalf("GetAllFacilities: %v", err)
	}
	if _, ok := m[key]; !ok {
		t.Fatalf("inserted facility %q not in active map", key)
	}

	// Deactivate → drops out of the active map.
	if err := rdb.DeactivateFacility(d, rec.Venue, rec.SubVenue); err != nil {
		t.Fatalf("DeactivateFacility: %v", err)
	}
	m, _ = rdb.GetAllFacilities(d)
	if _, ok := m[key]; ok {
		t.Fatalf("deactivated facility %q still in active map", key)
	}

	// Upsert again → ON CONFLICT reactivates.
	if err := rdb.UpsertFacility(d, rec); err != nil {
		t.Fatalf("UpsertFacility reactivate: %v", err)
	}
	m, _ = rdb.GetAllFacilities(d)
	if _, ok := m[key]; !ok {
		t.Fatalf("reactivated facility %q not in active map", key)
	}
}

// TestUpsertDoesNotHijackNonReboks proves the reboks reconcile never flips a
// facility of another type. The (venue, sub_venue) UNIQUE key is global, so a
// pre-existing 'sheares' row with the same identity must survive an upsert
// untouched (not flipped to 'reboks', not surfaced in the reboks active map).
func TestUpsertDoesNotHijackNonReboks(t *testing.T) {
	d := openTestDB(t)
	rec := types.FacilityRecord{Venue: "HijackVenue", SubVenue: "HijackSub"}
	key := formatters.ExtractFacilityKey(rec)

	// Seed a sheares row owning this (venue, sub_venue); clean it up ourselves
	// (openTestDB's cleanup only deletes type='reboks').
	if _, err := d.Exec(
		`INSERT INTO facilities (venue, sub_venue, type, active) VALUES ($1, $2, 'sheares', true)`,
		rec.Venue, rec.SubVenue); err != nil {
		t.Fatalf("seed sheares row: %v", err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM facilities WHERE venue=$1 AND sub_venue=$2`, rec.Venue, rec.SubVenue)
	})

	if err := rdb.UpsertFacility(d, rec); err != nil {
		t.Fatalf("UpsertFacility over sheares row: %v", err)
	}

	// The row's type must be unchanged.
	var gotType string
	if err := d.QueryRow(
		`SELECT type FROM facilities WHERE venue=$1 AND sub_venue=$2`,
		rec.Venue, rec.SubVenue).Scan(&gotType); err != nil {
		t.Fatalf("query type: %v", err)
	}
	if gotType != "sheares" {
		t.Fatalf("sheares row was hijacked: type = %q, want %q", gotType, "sheares")
	}

	// And it must not appear in the reboks active map.
	m, _ := rdb.GetAllFacilities(d)
	if _, ok := m[key]; ok {
		t.Fatalf("non-reboks facility %q leaked into reboks active map", key)
	}
}
