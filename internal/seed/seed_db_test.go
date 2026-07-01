//go:build dbtest

package seed

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/model"
)

// minimalWavesYAML is a one-wave, one-booking config used by preflight tests
// where the rows never need to resolve (the guard fires first).
const minimalWavesYAML = `
settings:
  fire_time: "09:00:00"
waves:
  - name: "Wave 1"
    bookings:
      - activity: "Stadium Field No 1 (Halls/RCs)"
        venue: "Kent Ridge - Stadium"
        sub_venue: "Stadium Field 1"
        hours: ["19:00"]
        remark: "preflight fixture"
`

// writeTempYAML writes content to a temp file and returns its path; the file is
// cleaned up at test end.
func writeTempYAML(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bookings.yaml")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// startPG starts a throwaway postgres:16-alpine container, waits for readiness,
// and applies db.SchemaDDLForTests (the single source of truth — already carries
// the migration-05 priority/reboks_activity columns). It returns a connected
// *db.Store; the container and pool are torn down via t.Cleanup. Facility
// writes now go through the internal/reconcile plan/apply pipeline (the old
// Store.InsertFacility was removed), so fixtures here are seeded via
// insertFacilityFixture (raw SQL through the public ApplySchema test helper).
func startPG(t *testing.T) *db.Store {
	t.Helper()
	if exec.Command("docker", "info").Run() != nil {
		t.Skip("docker not available")
	}

	const (
		pw   = "pgtest"
		dbnm = "seed_test"
	)
	name := fmt.Sprintf("reboks-seed-pg-%d", time.Now().UnixNano())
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
	var store *db.Store
	for {
		store, err = db.New(ctx, dsn)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("postgres not ready: %v", err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Cleanup(store.Close)

	if err := store.ApplySchema(ctx, db.SchemaDDLForTests); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	return store
}

// insertFacilityFixture seeds a facility row via the public ApplySchema test
// helper (arbitrary DDL/DML against the throwaway DB). Store.InsertFacility
// was removed with the old one-shot reconcile engine; facility writes now go
// through the internal/reconcile plan/apply pipeline, which this package does
// not exercise, so tests seed fixtures directly instead.
func insertFacilityFixture(t *testing.T, store *db.Store, ctx context.Context, f model.Facility) {
	t.Helper()
	stmt := fmt.Sprintf(
		`INSERT INTO facilities (venue, sub_venue, type, active) VALUES (%s, %s, %s, %t)
		 ON CONFLICT (venue, sub_venue) DO NOTHING`,
		quoteSQLLiteral(f.Venue), quoteSQLLiteral(f.SubVenue), quoteSQLLiteral(string(f.Type)), f.Active)
	if err := store.ApplySchema(ctx, stmt); err != nil {
		t.Fatalf("insertFacilityFixture %+v: %v", f, err)
	}
}

// quoteSQLLiteral single-quotes a literal for inline SQL, escaping embedded
// single quotes. Fine for fixed test fixture strings; not a general-purpose
// SQL escaper.
func quoteSQLLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func TestRunIdempotent(t *testing.T) {
	store := startPG(t)
	ctx := context.Background()

	// Two reboks facilities referenced by sampleYAML (type-safe fixtures).
	for _, f := range []model.Facility{
		{Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", Type: model.FacilityReboks, Active: true},
		{Venue: "Kent Ridge - Multi-purpose Fields", SubVenue: "Multipurpose Field 2", Type: model.FacilityReboks, Active: true},
	} {
		insertFacilityFixture(t, store, ctx, f)
	}

	yamlPath := filepath.Join("..", "..", "config", "bookings_sample.yaml")
	if err := os.WriteFile(yamlPath, []byte(sampleYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(yamlPath)

	if err := Run(ctx, store, yamlPath); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	rows1, err := store.ReadSchedules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 2 bookings x 2 hours x 7 weekdays = 28 rows.
	if len(rows1) != 28 {
		t.Fatalf("after first Run rows = %d, want 28", len(rows1))
	}
	if err := Run(ctx, store, yamlPath); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	rows2, err := store.ReadSchedules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows2) != 28 {
		t.Fatalf("after second Run rows = %d, want 28 (idempotent)", len(rows2))
	}
	// Spot-check a stadium row: priority 0, exact activity string.
	found := false
	for _, r := range rows2 {
		if r.Venue == "Kent Ridge - Stadium" && r.Hour == 19 && r.DayOfWeek == 3 {
			found = true
			if r.Priority != 0 {
				t.Errorf("priority = %d, want 0", r.Priority)
			}
			if r.ReboksActivity != "Stadium Field No 1 (Halls/RCs)" {
				t.Errorf("activity = %q", r.ReboksActivity)
			}
		}
	}
	if !found {
		t.Error("stadium Wed 19:00 row not found")
	}
}

func TestRunPreflightNoReboksFacilities(t *testing.T) {
	// Schema applied (via db.SchemaDDLForTests) but NO facilities inserted, so
	// ListReboksFacilities returns empty and the preflight guard trips.
	store := startPG(t)
	ctx := context.Background()
	err := Run(ctx, store, writeTempYAML(t, minimalWavesYAML))
	if err == nil || !strings.Contains(err.Error(), "no reboks facilities") {
		t.Fatalf("want 'no reboks facilities' error, got %v", err)
	}
}
