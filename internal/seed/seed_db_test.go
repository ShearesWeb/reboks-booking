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
)

const schemaSQL = `
CREATE SCHEMA IF NOT EXISTS enum;
CREATE TYPE enum.facility_type AS ENUM ('sheares','reboks','nus','external');
CREATE TABLE facilities (
    id SERIAL PRIMARY KEY,
    venue TEXT NOT NULL,
    sub_venue TEXT NOT NULL,
    type enum.facility_type NOT NULL,
    active BOOLEAN NOT NULL DEFAULT true,
    CONSTRAINT facilities_venue_sub_venue_key UNIQUE (venue, sub_venue)
);
CREATE TABLE booking_schedules (
    id SERIAL PRIMARY KEY,
    facility_id INTEGER NOT NULL REFERENCES facilities(id) ON DELETE CASCADE,
    day_of_week SMALLINT NOT NULL CHECK (day_of_week BETWEEN 0 AND 6),
    hour SMALLINT NOT NULL CHECK (hour BETWEEN 0 AND 23),
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    CONSTRAINT booking_schedules_facility_day_hour_key UNIQUE (facility_id, day_of_week, hour)
);
-- phase-4 migration columns:
ALTER TABLE booking_schedules ADD COLUMN priority SMALLINT NOT NULL DEFAULT 100;
ALTER TABLE booking_schedules ADD COLUMN reboks_activity TEXT;
-- two reboks facilities used by the sample yaml:
INSERT INTO facilities (venue, sub_venue, type) VALUES
  ('Kent Ridge - Stadium','Stadium Field 1','reboks'),
  ('Kent Ridge - Multi-purpose Fields','Multipurpose Field 2','reboks');
`

// schemaNoFacilitiesSQL is schemaSQL without the two seed `INSERT INTO
// facilities` rows, so ListReboksFacilities returns zero rows and the
// `no reboks facilities` preflight guard trips.
const schemaNoFacilitiesSQL = `
CREATE SCHEMA IF NOT EXISTS enum;
CREATE TYPE enum.facility_type AS ENUM ('sheares','reboks','nus','external');
CREATE TABLE facilities (
    id SERIAL PRIMARY KEY,
    venue TEXT NOT NULL,
    sub_venue TEXT NOT NULL,
    type enum.facility_type NOT NULL,
    active BOOLEAN NOT NULL DEFAULT true,
    CONSTRAINT facilities_venue_sub_venue_key UNIQUE (venue, sub_venue)
);
CREATE TABLE booking_schedules (
    id SERIAL PRIMARY KEY,
    facility_id INTEGER NOT NULL REFERENCES facilities(id) ON DELETE CASCADE,
    day_of_week SMALLINT NOT NULL CHECK (day_of_week BETWEEN 0 AND 6),
    hour SMALLINT NOT NULL CHECK (hour BETWEEN 0 AND 23),
    updated_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT now(),
    CONSTRAINT booking_schedules_facility_day_hour_key UNIQUE (facility_id, day_of_week, hour)
);
ALTER TABLE booking_schedules ADD COLUMN priority SMALLINT NOT NULL DEFAULT 100;
ALTER TABLE booking_schedules ADD COLUMN reboks_activity TEXT;
`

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

func startPG(t *testing.T) (dsn string, stop func()) {
	return startPGSchema(t, schemaSQL)
}

// startPGSchema starts a throwaway postgres:16 container and applies the given
// schema SQL. Returns the DSN and a stop func.
func startPGSchema(t *testing.T, schema string) (dsn string, stop func()) {
	t.Helper()
	name := fmt.Sprintf("reboks-seed-%d", time.Now().UnixNano())
	if out, err := exec.Command("docker", "run", "-d", "--name", name,
		"-e", "POSTGRES_PASSWORD=pw", "-e", "POSTGRES_DB=reboks",
		"-p", "55441:5432", "postgres:16").CombinedOutput(); err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	stop = func() { _ = exec.Command("docker", "rm", "-f", name).Run() }
	// wait for readiness
	for i := 0; i < 60; i++ {
		if exec.Command("docker", "exec", name, "pg_isready", "-U", "postgres").Run() == nil {
			break
		}
		time.Sleep(time.Second)
	}
	cmd := exec.Command("docker", "exec", "-i", name, "psql", "-U", "postgres", "-d", "reboks", "-v", "ON_ERROR_STOP=1")
	cmd.Stdin = stringReader(schema)
	if out, err := cmd.CombinedOutput(); err != nil {
		stop()
		t.Fatalf("apply schema: %v\n%s", err, out)
	}
	return "postgres://postgres:pw@127.0.0.1:55441/reboks?sslmode=disable", stop
}

func stringReader(s string) *os.File {
	r, w, _ := os.Pipe()
	go func() { _, _ = w.WriteString(s); _ = w.Close() }()
	return r
}

func TestRunIdempotent(t *testing.T) {
	dsn, stop := startPG(t)
	defer stop()
	ctx := context.Background()
	store, err := db.New(ctx, dsn)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	defer store.Close()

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
	if testing.Short() {
		t.Skip("requires docker")
	}
	dsn, stop := startPGSchema(t, schemaNoFacilitiesSQL) // schema applied, zero facilities
	defer stop()
	ctx := context.Background()
	store, err := db.New(ctx, dsn)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	defer store.Close()
	err = Run(ctx, store, writeTempYAML(t, minimalWavesYAML))
	if err == nil || !strings.Contains(err.Error(), "no reboks facilities") {
		t.Fatalf("want 'no reboks facilities' error, got %v", err)
	}
}
