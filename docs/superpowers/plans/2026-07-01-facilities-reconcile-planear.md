# Facilities Reconcile — intranet-mirrored planear subsystem — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the one-shot `internal/reconcile` engine with a two-phase CSV→plan→apply
facilities reconcile whose structure mirrors `../intranet/src` exactly (table names aside).

**Architecture:** Catalog scrape emits `config/facilities/reboks.csv` (source of truth). A
`plan-facilities` binary (`planear` `plan.Generate`) diffs the CSV against the DB and writes a plan
JSON; an `apply-facilities` binary (`apply.Run`) upserts/deactivates the `facilities` table. The
subsystem has its own `database/sql`+pgx-stdlib client, fully split from the booking bot (which only
reads the table).

**Tech Stack:** Go 1.26, `github.com/algebananazzzzz/planear v1.0.3` (`pkg/core/plan`,
`pkg/core/apply`, `pkg/types`), `github.com/gocarina/gocsv` (transitively, via planear CSV input),
`database/sql` + `github.com/jackc/pgx/v5/stdlib`.

## Global Constraints

- Module path: `github.com/ShearesWeb/reboks-booking`.
- Mirror intranet's file/func shapes 1:1 (same func names, same param wiring); only import paths and
  the domain name (`facilities` vs `cca`) differ. Reference: `../intranet/src/{cmd/plan-cca,
  cmd/apply-cca,internal/types/ccas.go,internal/formatters/ccas.go,internal/validators/validate_cca.go,
  internal/db/ccas.go,internal/db/client.go,internal/config/load_config.go,internal/constants/filenames.go}`.
- Reconcile packages are rooted under `internal/reconcile/{types,formatters,validators,db,constants,config}`
  (avoids colliding with the bot's `internal/{config,db,model}`). The reconcile `db` client is
  `database/sql`, **separate** from the bot's pgxpool `internal/db`.
- Facility identity key = `venue + "\x00" + sub_venue` (NUL separator).
- DB config is **flag-based**, verbatim from intranet (`--host --port --user --password --dbname
  --env --data-dir` → DSN). No `DATABASE_URL` path.
- Soft-delete only (FK cascades make hard delete destructive).
- Run `gofmt -w` on every new/changed `.go` file before committing.

---

### Task 1: reconcile types + formatters

**Files:**
- Create: `internal/reconcile/types/facilities.go`
- Create: `internal/reconcile/formatters/facilities.go`
- Test: `internal/reconcile/formatters/facilities_test.go`

**Interfaces:**
- Produces: `types.FacilityRecord{Venue, SubVenue string}` (csv tags `venue`, `sub_venue`);
  `types.FacilityMap = map[string]FacilityRecord`; `formatters.ExtractFacilityKey(types.FacilityRecord) string`;
  `formatters.FormatFacilityKey(string) string`; `formatters.FormatFacilityRecord(types.FacilityRecord) string`.

- [ ] **Step 1: Write the failing test**

```go
// internal/reconcile/formatters/facilities_test.go
package formatters

import (
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

func TestExtractFacilityKey(t *testing.T) {
	r := types.FacilityRecord{Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1"}
	got := ExtractFacilityKey(r)
	want := "Kent Ridge - Stadium\x00Stadium Field 1"
	if got != want {
		t.Fatalf("ExtractFacilityKey = %q, want %q", got, want)
	}
}

func TestFormatFacilityKey(t *testing.T) {
	got := FormatFacilityKey("Kent Ridge - Stadium\x00Stadium Field 1")
	want := "Kent Ridge - Stadium / Stadium Field 1"
	if got != want {
		t.Fatalf("FormatFacilityKey = %q, want %q", got, want)
	}
}

func TestFormatFacilityRecord(t *testing.T) {
	r := types.FacilityRecord{Venue: "V", SubVenue: "S"}
	got := FormatFacilityRecord(r)
	want := "Venue: V, SubVenue: S"
	if got != want {
		t.Fatalf("FormatFacilityRecord = %q, want %q", got, want)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/reconcile/formatters/`
Expected: FAIL — packages `types`/`formatters` do not exist yet (build error).

- [ ] **Step 3: Write minimal implementation**

```go
// internal/reconcile/types/facilities.go
package types

// FacilityRecord is one facilities row in the CSV or database. Identity is
// (venue, sub_venue); type is always reboks and active is managed by apply
// (insert→true, delete→false), so neither is a CSV column.
type FacilityRecord struct {
	Venue    string `csv:"venue"`
	SubVenue string `csv:"sub_venue"`
}

// FacilityMap keys FacilityRecords by their extracted identity key.
type FacilityMap map[string]FacilityRecord
```

```go
// internal/reconcile/formatters/facilities.go
package formatters

import (
	"fmt"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

// ExtractFacilityKey is the planear map key: venue + NUL + sub_venue. The NUL
// separator cannot appear inside a venue name, so the key is unambiguous.
func ExtractFacilityKey(r types.FacilityRecord) string {
	return r.Venue + "\x00" + r.SubVenue
}

// FormatFacilityKey renders a key for human-readable plan output.
func FormatFacilityKey(key string) string {
	venue, subVenue := key, ""
	for i := 0; i < len(key); i++ {
		if key[i] == '\x00' {
			venue, subVenue = key[:i], key[i+1:]
			break
		}
	}
	return fmt.Sprintf("%s / %s", venue, subVenue)
}

// FormatFacilityRecord renders a record for human-readable plan output.
func FormatFacilityRecord(r types.FacilityRecord) string {
	return fmt.Sprintf("Venue: %s, SubVenue: %s", r.Venue, r.SubVenue)
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `gofmt -w internal/reconcile/ && go test ./internal/reconcile/formatters/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/reconcile/types internal/reconcile/formatters
git commit -m "feat(reconcile): FacilityRecord types + formatters (intranet-mirrored)"
```

---

### Task 2: reconcile validators

**Files:**
- Create: `internal/reconcile/validators/validate_facility.go`
- Test: `internal/reconcile/validators/validate_facility_test.go`

**Interfaces:**
- Consumes: `types.FacilityRecord`.
- Produces: `validators.ValidateFacility(types.FacilityRecord) error`.

- [ ] **Step 1: Write the failing test**

```go
// internal/reconcile/validators/validate_facility_test.go
package validators

import (
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

func TestValidateFacility(t *testing.T) {
	cases := []struct {
		name    string
		rec     types.FacilityRecord
		wantErr bool
	}{
		{"ok", types.FacilityRecord{Venue: "V", SubVenue: "S"}, false},
		{"empty venue", types.FacilityRecord{Venue: "", SubVenue: "S"}, true},
		{"whitespace venue", types.FacilityRecord{Venue: "   ", SubVenue: "S"}, true},
		{"empty sub_venue", types.FacilityRecord{Venue: "V", SubVenue: ""}, true},
		{"whitespace sub_venue", types.FacilityRecord{Venue: "V", SubVenue: "  "}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateFacility(c.rec)
			if (err != nil) != c.wantErr {
				t.Fatalf("ValidateFacility(%+v) err=%v, wantErr=%v", c.rec, err, c.wantErr)
			}
		})
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/reconcile/validators/`
Expected: FAIL — package `validators` does not exist yet.

- [ ] **Step 3: Write minimal implementation**

```go
// internal/reconcile/validators/validate_facility.go
package validators

import (
	"errors"
	"strings"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

// ValidateFacility checks a facilities row has non-empty venue and sub_venue.
func ValidateFacility(r types.FacilityRecord) error {
	if strings.TrimSpace(r.Venue) == "" {
		return errors.New("invalid venue: must not be empty")
	}
	if strings.TrimSpace(r.SubVenue) == "" {
		return errors.New("invalid sub_venue: must not be empty")
	}
	return nil
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `gofmt -w internal/reconcile/validators/ && go test ./internal/reconcile/validators/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/reconcile/validators
git commit -m "feat(reconcile): ValidateFacility (intranet-mirrored)"
```

---

### Task 3: reconcile constants + config

**Files:**
- Create: `internal/reconcile/constants/filenames.go`
- Create: `internal/reconcile/config/load_config.go`
- Test: `internal/reconcile/config/load_config_test.go`

**Interfaces:**
- Produces: `constants.FacilitiesPlanFilename = "db.facilities-plan.%s.json"`;
  `config.Config{DBConfig, PostgresDSN, Env, DataDir}`, `config.DBConfig{Host, Port, User, Password, DBName}`,
  `config.LoadConfig() (*Config, error)`, and the seam `config.BuildDSN(DBConfig) string` (extracted so
  it is unit-testable without touching the global flag set).

- [ ] **Step 1: Write the failing test**

```go
// internal/reconcile/config/load_config_test.go
package config

import "testing"

func TestBuildDSN(t *testing.T) {
	dsn := BuildDSN(DBConfig{Host: "h", Port: 5432, User: "u", Password: "p", DBName: "d"})
	want := "postgres://u:p@h:5432/d?sslmode=disable&search_path=public,internal,enum"
	if dsn != want {
		t.Fatalf("BuildDSN = %q, want %q", dsn, want)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/reconcile/config/`
Expected: FAIL — package `config` (reconcile) does not exist yet.

- [ ] **Step 3: Write minimal implementation**

```go
// internal/reconcile/constants/filenames.go
package constants

// FacilitiesPlanFilename is the generated plan artifact name (env-templated).
const FacilitiesPlanFilename = "db.facilities-plan.%s.json"
```

```go
// internal/reconcile/config/load_config.go
package config

import (
	"flag"
	"fmt"
)

// DBConfig holds Postgres connection parameters (mirrors intranet types.DBConfig).
type DBConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	DBName   string
}

// Config is the reconcile run configuration (mirrors intranet types.Config).
type Config struct {
	DBConfig    DBConfig
	PostgresDSN string
	Env         string
	DataDir     string
}

// BuildDSN renders the Postgres DSN, matching intranet's connection string.
func BuildDSN(c DBConfig) string {
	return fmt.Sprintf(
		"postgres://%s:%s@%s:%d/%s?sslmode=disable&search_path=public,internal,enum",
		c.User, c.Password, c.Host, c.Port, c.DBName)
}

// LoadConfig parses the flag-based configuration (mirrors intranet LoadConfig).
func LoadConfig() (*Config, error) {
	var cfg Config
	var dbConfig DBConfig

	flag.StringVar(&dbConfig.Host, "host", "", "Database host (required)")
	flag.IntVar(&dbConfig.Port, "port", 5432, "Database port")
	flag.StringVar(&dbConfig.User, "user", "postgres", "Database user")
	flag.StringVar(&dbConfig.Password, "password", "", "Database password (required)")
	flag.StringVar(&dbConfig.DBName, "dbname", "postgres", "Database name")
	flag.StringVar(&cfg.Env, "env", "", "Environment (required)")
	flag.StringVar(&cfg.DataDir, "data-dir", "", "Directory containing source CSV data and generated plans (required)")

	flag.Parse()

	var missing []string
	if dbConfig.Host == "" {
		missing = append(missing, "--host")
	}
	if dbConfig.Password == "" {
		missing = append(missing, "--password")
	}
	if cfg.Env == "" {
		missing = append(missing, "--env")
	}
	if cfg.DataDir == "" {
		missing = append(missing, "--data-dir")
	}

	cfg.DBConfig = dbConfig
	cfg.PostgresDSN = BuildDSN(dbConfig)

	if len(missing) > 0 {
		flag.Usage()
		return nil, fmt.Errorf("missing required flags %v", missing)
	}
	return &cfg, nil
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `gofmt -w internal/reconcile/ && go test ./internal/reconcile/config/ ./internal/reconcile/constants/`
Expected: PASS (constants has no test; it just needs to compile).

- [ ] **Step 5: Commit**

```bash
git add internal/reconcile/constants internal/reconcile/config
git commit -m "feat(reconcile): flag-based config + plan filename constant (intranet-mirrored)"
```

---

### Task 4: reconcile DB client + facilities queries

**Files:**
- Create: `internal/reconcile/db/client.go`
- Create: `internal/reconcile/db/facilities.go`
- Test: `internal/reconcile/db/facilities_test.go` (build tag `dbtest`)

**Interfaces:**
- Consumes: `types.FacilityRecord`, `types.FacilityMap`, `formatters.ExtractFacilityKey`.
- Produces: `db.Open` (var = `sql.Open`), `db.LoadDBClient(dsn string) (*sql.DB, error)`;
  `db.FacilitiesTableExists(*sql.DB) (bool, error)`; `db.GetAllFacilities(*sql.DB) (types.FacilityMap, error)`
  (active `type='reboks'` rows only); `db.UpsertFacility(*sql.DB, types.FacilityRecord) error`;
  `db.DeactivateFacility(*sql.DB, venue, subVenue string) error`.

**Note:** This mirrors intranet's `db/ccas.go` + `db/client.go`. Tests are gated behind `//go:build
dbtest` and need a real Postgres with a `facilities` table (`UNIQUE(venue, sub_venue)`,
`type enum.facility_type`, `active bool`). Run with `go test -tags dbtest ./internal/reconcile/db/`
against a throwaway DB (same pattern as the existing `internal/db/facilities_test.go`).

- [ ] **Step 1: Write the failing test**

```go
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
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -tags dbtest ./internal/reconcile/db/`
Expected: FAIL — package `db` (reconcile) does not exist yet (build error). (Without a DB it will
Skip once compiling; the build error is the failing signal here.)

- [ ] **Step 3: Write minimal implementation**

```go
// internal/reconcile/db/client.go
package db

import (
	"database/sql"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// Open is a variable so it can be mocked in tests (mirrors intranet).
var Open = sql.Open

// LoadDBClient opens and pings a Postgres connection via the pgx stdlib driver.
func LoadDBClient(postgresDSN string) (*sql.DB, error) {
	db, err := Open("pgx", postgresDSN)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		return nil, err
	}
	return db, nil
}
```

```go
// internal/reconcile/db/facilities.go
package db

import (
	"database/sql"
	"fmt"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/formatters"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

// FacilitiesTableExists reports whether public.facilities exists.
func FacilitiesTableExists(db *sql.DB) (bool, error) {
	var exists bool
	err := db.QueryRow(`SELECT to_regclass('public.facilities') IS NOT NULL;`).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("error checking if facilities table exists: %w", err)
	}
	return exists, nil
}

// GetAllFacilities returns active type='reboks' facilities keyed by identity.
// Active-only means a re-appearing deactivated facility is seen as an addition,
// which UpsertFacility reactivates via ON CONFLICT.
func GetAllFacilities(db *sql.DB) (types.FacilityMap, error) {
	exists, err := FacilitiesTableExists(db)
	if err != nil {
		return nil, err
	}
	if !exists {
		return make(types.FacilityMap), nil
	}

	rows, err := db.Query(
		`SELECT venue, sub_venue FROM facilities WHERE type='reboks' AND active=true`)
	if err != nil {
		return nil, fmt.Errorf("error fetching facilities: %w", err)
	}
	defer rows.Close()

	out := make(types.FacilityMap)
	for rows.Next() {
		var r types.FacilityRecord
		if err := rows.Scan(&r.Venue, &r.SubVenue); err != nil {
			return nil, fmt.Errorf("error scanning facility row: %w", err)
		}
		out[formatters.ExtractFacilityKey(r)] = r
	}
	return out, rows.Err()
}

// UpsertFacility inserts a facility (type=reboks, active=true) or, on conflict,
// reactivates it. Handles both first insert and reactivation.
func UpsertFacility(db *sql.DB, r types.FacilityRecord) error {
	_, err := db.Exec(
		`INSERT INTO facilities (venue, sub_venue, type, active)
		 VALUES ($1, $2, 'reboks', true)
		 ON CONFLICT (venue, sub_venue)
		 DO UPDATE SET active = true, type = 'reboks', updated_at = now()`,
		r.Venue, r.SubVenue)
	if err != nil {
		return fmt.Errorf("upsert facility (%s / %s): %w", r.Venue, r.SubVenue, err)
	}
	return nil
}

// DeactivateFacility soft-deletes a facility by identity (active=false). Hard
// delete is never used: FK cascades would wipe schedules + bookings.
func DeactivateFacility(db *sql.DB, venue, subVenue string) error {
	_, err := db.Exec(
		`UPDATE facilities SET active=false, updated_at=now()
		 WHERE venue=$1 AND sub_venue=$2 AND type='reboks'`,
		venue, subVenue)
	if err != nil {
		return fmt.Errorf("deactivate facility (%s / %s): %w", venue, subVenue, err)
	}
	return nil
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `gofmt -w internal/reconcile/db/ && go build ./internal/reconcile/db/ && go vet ./internal/reconcile/db/`
Expected: builds clean. Then, if a Postgres is available:
`TEST_DATABASE_URL=postgres://... go test -tags dbtest ./internal/reconcile/db/` → PASS.
(If no DB, the test Skips — that is acceptable for this step; the build must succeed.)

- [ ] **Step 5: Commit**

```bash
git add internal/reconcile/db
git commit -m "feat(reconcile): database/sql facilities client + queries (intranet-mirrored)"
```

---

### Task 5: plan-facilities binary

**Files:**
- Create: `cmd/plan-facilities/main.go`

**Interfaces:**
- Consumes: `config.LoadConfig`, `constants.FacilitiesPlanFilename`, `db.LoadDBClient`,
  `db.GetAllFacilities`, `formatters.{ExtractFacilityKey,FormatFacilityRecord,FormatFacilityKey}`,
  `validators.ValidateFacility`, `plan.GenerateParams`/`plan.Generate`, `types.FacilityRecord`.
- Produces: a binary that writes `<data-dir>/generated/db.facilities-plan.<env>.json`.

**Note:** Mirror `../intranet/src/cmd/plan-cca/main.go`. `CSVPath` is the data dir itself (planear
walks it recursively for `.csv`; the generated `.json` is ignored).

- [ ] **Step 1: Write the implementation**

```go
// cmd/plan-facilities/main.go
package main

import (
	"fmt"
	"log"
	"path"

	"github.com/algebananazzzzz/planear/pkg/core/plan"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/config"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/constants"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/db"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/formatters"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/validators"
)

func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatalf("Failed to configure: %v", err)
	}

	dbClient, err := db.LoadDBClient(cfg.PostgresDSN)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}

	outputFilePath := path.Join(cfg.DataDir, "generated", fmt.Sprintf(constants.FacilitiesPlanFilename, cfg.Env))

	params := plan.GenerateParams[types.FacilityRecord]{
		CSVPath:        cfg.DataDir,
		OutputFilePath: outputFilePath,
		ExtractKeyFunc: formatters.ExtractFacilityKey,
		LoadRemoteRecords: func() (map[string]types.FacilityRecord, error) {
			return db.GetAllFacilities(dbClient)
		},
		FormatRecordFunc: formatters.FormatFacilityRecord,
		FormatKeyFunc:    formatters.FormatFacilityKey,
		ValidateRecord:   validators.ValidateFacility,
	}

	if _, err := plan.Generate(params); err != nil {
		log.Fatalf("failed to generate plan: %v", err)
	}
}
```

- [ ] **Step 2: Verify it builds**

Run: `gofmt -w cmd/plan-facilities/ && go build ./cmd/plan-facilities/ && go vet ./cmd/plan-facilities/`
Expected: builds clean.

- [ ] **Step 3: Commit**

```bash
git add cmd/plan-facilities
git commit -m "feat(reconcile): plan-facilities binary (intranet-mirrored)"
```

---

### Task 6: apply-facilities binary

**Files:**
- Create: `cmd/apply-facilities/main.go`

**Interfaces:**
- Consumes: `config.LoadConfig`, `constants.FacilitiesPlanFilename`, `db.LoadDBClient`,
  `db.UpsertFacility`, `db.DeactivateFacility`, `formatters.{FormatFacilityRecord,FormatFacilityKey}`,
  `apply.RunParams`/`apply.Run`, `planearTypes.{RecordAddition,RecordUpdate,RecordDeletion}`,
  `types.FacilityRecord`.
- Produces: a binary that applies `<data-dir>/generated/db.facilities-plan.<env>.json`.

**Note:** Mirror `../intranet/src/cmd/apply-cca/main.go`. `OnUpdate` is wired for parity but is
unreachable (FacilityRecord has no non-key fields to diff). No `OnFinalize`.

- [ ] **Step 1: Write the implementation**

```go
// cmd/apply-facilities/main.go
package main

import (
	"fmt"
	"log"
	"path"

	"github.com/algebananazzzzz/planear/pkg/core/apply"
	planearTypes "github.com/algebananazzzzz/planear/pkg/types"

	"github.com/ShearesWeb/reboks-booking/internal/reconcile/config"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/constants"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/db"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/formatters"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile/types"
)

func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatalf("Failed to configure: %v", err)
	}

	dbClient, err := db.LoadDBClient(cfg.PostgresDSN)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}

	outputFilePath := path.Join(cfg.DataDir, "generated", fmt.Sprintf(constants.FacilitiesPlanFilename, cfg.Env))

	params := apply.RunParams[types.FacilityRecord]{
		PlanFilePath: outputFilePath,
		FormatRecord: formatters.FormatFacilityRecord,
		FormatKey:    formatters.FormatFacilityKey,
		OnAdd: func(r planearTypes.RecordAddition[types.FacilityRecord]) error {
			return db.UpsertFacility(dbClient, r.New)
		},
		OnUpdate: func(r planearTypes.RecordUpdate[types.FacilityRecord]) error {
			return db.UpsertFacility(dbClient, r.New)
		},
		OnDelete: func(r planearTypes.RecordDeletion[types.FacilityRecord]) error {
			return db.DeactivateFacility(dbClient, r.Old.Venue, r.Old.SubVenue)
		},
	}

	if err := apply.Run(params); err != nil {
		log.Fatalf("failed to apply plan: %v", err)
	}
}
```

- [ ] **Step 2: Verify it builds**

Run: `gofmt -w cmd/apply-facilities/ && go build ./cmd/apply-facilities/ && go vet ./cmd/apply-facilities/`
Expected: builds clean. (Verified against `../planear/pkg/types/records.go`: `RecordAddition.New`,
`RecordUpdate.New`, and `RecordDeletion.Old` all exist as fields of type `T` — so `r.New` and
`r.Old.Venue`/`r.Old.SubVenue` are correct.)

- [ ] **Step 3: Commit**

```bash
git add cmd/apply-facilities
git commit -m "feat(reconcile): apply-facilities binary (intranet-mirrored)"
```

---

### Task 7: catalog emits facilities CSV

**Files:**
- Modify: `internal/catalog/catalog.go` (add `WriteFacilitiesCSV`)
- Modify: `cmd/reboks/main.go:runCatalog` (call it)
- Create: `config/facilities/reboks.csv` (generated once by running catalog; committed as the current source of truth)
- Test: `internal/catalog/facilities_csv_test.go`

**Interfaces:**
- Consumes: `[]model.Facility` (from `catalog.Scrape`).
- Produces: `catalog.WriteFacilitiesCSV(path string, facs []model.Facility) error` — writes a
  deterministic `venue,sub_venue` CSV sorted by `(venue, sub_venue)`.

- [ ] **Step 1: Write the failing test**

```go
// internal/catalog/facilities_csv_test.go
package catalog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestWriteFacilitiesCSV(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "reboks.csv")
	facs := []model.Facility{
		{Venue: "B Venue", SubVenue: "Z"},
		{Venue: "A Venue", SubVenue: "Y"},
		{Venue: "A Venue", SubVenue: "X"},
	}
	if err := WriteFacilitiesCSV(p, facs); err != nil {
		t.Fatalf("WriteFacilitiesCSV: %v", err)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	want := "venue,sub_venue\nA Venue,X\nA Venue,Y\nB Venue,Z\n"
	if string(got) != want {
		t.Fatalf("csv =\n%q\nwant\n%q", got, want)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/catalog/ -run TestWriteFacilitiesCSV`
Expected: FAIL — `WriteFacilitiesCSV` undefined.

- [ ] **Step 3: Write the implementation**

```go
// internal/catalog/catalog.go — add this function (imports: "encoding/csv", "os", "sort")
// WriteFacilitiesCSV writes a deterministic venue,sub_venue CSV (sorted by
// venue then sub_venue) — the source of truth for the facilities reconcile.
func WriteFacilitiesCSV(path string, facs []model.Facility) error {
	sorted := make([]model.Facility, len(facs))
	copy(sorted, facs)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Venue != sorted[j].Venue {
			return sorted[i].Venue < sorted[j].Venue
		}
		return sorted[i].SubVenue < sorted[j].SubVenue
	})

	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create facilities csv: %w", err)
	}
	defer f.Close()

	w := csv.NewWriter(f)
	if err := w.Write([]string{"venue", "sub_venue"}); err != nil {
		return fmt.Errorf("write header: %w", err)
	}
	for _, fac := range sorted {
		if err := w.Write([]string{fac.Venue, fac.SubVenue}); err != nil {
			return fmt.Errorf("write row: %w", err)
		}
	}
	w.Flush()
	return w.Error()
}
```

Add `"encoding/csv"`, `"os"`, `"sort"` to the `internal/catalog/catalog.go` import block if not
already present (`fmt` is already imported by the package). Verify with `goimports`/build.

- [ ] **Step 4: Run test to verify it passes**

Run: `gofmt -w internal/catalog/ && go test ./internal/catalog/ -run TestWriteFacilitiesCSV`
Expected: PASS.

- [ ] **Step 5: Wire runCatalog to emit the CSV**

In `cmd/reboks/main.go`, in `runCatalog`, after `catalog.WriteCatalogJSON(cf.outPath, cat)` succeeds,
add:

```go
	const facilitiesCSV = "config/facilities/reboks.csv"
	if err := os.MkdirAll("config/facilities", 0o755); err != nil {
		return fmt.Errorf("mkdir config/facilities: %w", err)
	}
	if err := catalog.WriteFacilitiesCSV(facilitiesCSV, facs); err != nil {
		return fmt.Errorf("write facilities csv: %w", err)
	}
	fmt.Printf("catalog: wrote %s — %d facilities\n", facilitiesCSV, len(facs))
```

(`os` is already imported in `cmd/reboks/main.go`.)

- [ ] **Step 6: Verify build**

Run: `gofmt -w cmd/reboks/ && go build ./cmd/reboks/ && go test ./internal/catalog/`
Expected: builds clean; catalog tests PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/catalog/catalog.go internal/catalog/facilities_csv_test.go cmd/reboks/main.go
git commit -m "feat(catalog): emit config/facilities/reboks.csv as reconcile source of truth"
```

**Note on `config/facilities/reboks.csv` content:** generate it by running `reboks catalog` against
live REBOKS (needs auth env), or hand-author from the current `facilities` table / `config/bookings.yaml`
venue list. Committing the file itself is a separate operator step (needs live scrape) — the plan does
not fabricate its contents. Add `config/facilities/generated/` to `.gitignore` (Task 9).

---

### Task 8: remove the old one-shot reconcile

**Files:**
- Delete: `internal/reconcile/reconcile.go`
- Delete: `internal/reconcile/reconcile_test.go`, `internal/reconcile/reconcile_db_test.go`,
  `internal/reconcile/fakestore_test.go`
- Modify: `cmd/reboks/main.go` (remove `reconcile` subcommand, its flags, its imports)
- Modify: `internal/db/store.go` (delete now-dead `InsertFacility`, `UpdateFacility`, `DeactivateFacility`)
- Modify: `internal/db/facilities_test.go` (drop tests covering the deleted store methods; keep tests
  for `ListReboksFacilities` / `FacilityIDByVenue`)

**Interfaces:**
- Removes: `reconcile.Run`, the `reconcile` subcommand, `Store.InsertFacility`, `Store.UpdateFacility`,
  `Store.DeactivateFacility`.
- Preserves: `Store.ListReboksFacilities`, `Store.FacilityIDByVenue`, `Store.ApplySchema` (used by the
  bot + tests).

- [ ] **Step 1: Delete the old reconcile package files**

```bash
git rm internal/reconcile/reconcile.go internal/reconcile/reconcile_test.go \
       internal/reconcile/reconcile_db_test.go internal/reconcile/fakestore_test.go
```

- [ ] **Step 2: Remove the `reconcile` subcommand from `cmd/reboks/main.go`**

Delete the `case "reconcile":` line, the entire `reconcile subcommand` section
(`reconcileFlags`, `parseReconcileFlags`, `runReconcile`), and the
`"github.com/ShearesWeb/reboks-booking/internal/reconcile"` import. Update the usage string to
`usage: reboks <catalog|seed-schedules|book|ocr-test> [flags]` (seed-schedules is removed in Project B;
leave it here for now). If `catalog.DeriveFacilities` is now unused, leave it — it is exported and
harmless; do not delete it in this task.

- [ ] **Step 3: Delete dead store write methods**

In `internal/db/store.go`, delete `func (s *Store) InsertFacility`, `func (s *Store) UpdateFacility`,
and `func (s *Store) DeactivateFacility`. Keep `ListReboksFacilities`, `FacilityIDByVenue`,
`ApplySchema`, `New`, `Close`.

- [ ] **Step 4: Trim `internal/db/facilities_test.go`**

Remove any test funcs that call the deleted methods (`InsertFacility`/`UpdateFacility`/
`DeactivateFacility`). Keep tests for `ListReboksFacilities` and `FacilityIDByVenue`. If the whole file
only tested the deleted methods, `git rm` it.

- [ ] **Step 5: Verify build + full test suite**

Run: `gofmt -w . && go build ./... && go vet ./... && go test ./...`
Expected: builds clean; all non-`dbtest` tests PASS; no reference to the removed symbols remains.

- [ ] **Step 6: Commit**

```bash
git add -A
git commit -m "refactor(reconcile): remove one-shot engine + dead store writers + reconcile subcommand"
```

---

### Task 9: shell scripts + gitignore + final verification

**Files:**
- Create: `scripts/plan-data.sh`
- Create: `scripts/apply-data.sh`
- Modify: `.gitignore` (ignore generated plan artifacts)

**Interfaces:**
- Produces: `scripts/plan-data.sh` and `scripts/apply-data.sh` mirroring intranet's, wiring the single
  `facilities` dataset.

**Note:** Read `../intranet/scripts/plan-data.sh` and `apply-data.sh` first and mirror their shape
(arg parsing, `--env`, DB flags, `--data-dir`), reduced to the one facilities dataset. The scripts
invoke `go run ./cmd/plan-facilities` and `go run ./cmd/apply-facilities` with the DB flags +
`--data-dir config/facilities`.

- [ ] **Step 1: Write `scripts/plan-data.sh`**

```bash
#!/usr/bin/env bash
# Generate the facilities reconcile plan (mirrors intranet/scripts/plan-data.sh, one dataset).
set -euo pipefail

ENV="${ENV:-}"
HOST="${DB_HOST:-}"
PORT="${DB_PORT:-5432}"
USER="${DB_USER:-postgres}"
PASSWORD="${DB_PASSWORD:-}"
DBNAME="${DB_NAME:-postgres}"
DATA_DIR="${DATA_DIR:-config/facilities}"

usage() { echo "usage: ENV=qa DB_HOST=.. DB_PASSWORD=.. $0" >&2; exit 2; }
[ -n "$ENV" ] && [ -n "$HOST" ] && [ -n "$PASSWORD" ] || usage

go run ./cmd/plan-facilities \
  --host "$HOST" --port "$PORT" --user "$USER" --password "$PASSWORD" \
  --dbname "$DBNAME" --env "$ENV" --data-dir "$DATA_DIR"
```

- [ ] **Step 2: Write `scripts/apply-data.sh`**

```bash
#!/usr/bin/env bash
# Apply the facilities reconcile plan (mirrors intranet/scripts/apply-data.sh, one dataset).
set -euo pipefail

ENV="${ENV:-}"
HOST="${DB_HOST:-}"
PORT="${DB_PORT:-5432}"
USER="${DB_USER:-postgres}"
PASSWORD="${DB_PASSWORD:-}"
DBNAME="${DB_NAME:-postgres}"
DATA_DIR="${DATA_DIR:-config/facilities}"

usage() { echo "usage: ENV=qa DB_HOST=.. DB_PASSWORD=.. $0" >&2; exit 2; }
[ -n "$ENV" ] && [ -n "$HOST" ] && [ -n "$PASSWORD" ] || usage

go run ./cmd/apply-facilities \
  --host "$HOST" --port "$PORT" --user "$USER" --password "$PASSWORD" \
  --dbname "$DBNAME" --env "$ENV" --data-dir "$DATA_DIR"
```

- [ ] **Step 3: Make scripts executable + ignore generated plans**

```bash
chmod +x scripts/plan-data.sh scripts/apply-data.sh
printf '\n# generated reconcile plan artifacts\nconfig/facilities/generated/\n' >> .gitignore
```

- [ ] **Step 4: Verify whole build/test suite**

Run: `gofmt -l . && go build ./... && go vet ./... && go test ./...`
Expected: `gofmt -l` prints nothing; builds clean; all tests PASS.

- [ ] **Step 5: Commit**

```bash
git add scripts/plan-data.sh scripts/apply-data.sh .gitignore
git commit -m "feat(reconcile): plan/apply shell scripts + ignore generated plans"
```

- [ ] **Step 6: Live end-to-end verification (operator-driven, spec §9.1)**

This mutates a live table — do it interactively, not in CI, against the intended env:
1. `DELETE FROM facilities WHERE type='reboks';` on the target DB.
2. `reboks catalog` (live scrape) → regenerates `config/facilities/reboks.csv`.
3. `ENV=<env> DB_HOST=.. DB_PASSWORD=.. ./scripts/plan-data.sh` → inspect the printed plan (all
   additions on an empty table).
4. `ENV=<env> DB_HOST=.. DB_PASSWORD=.. ./scripts/apply-data.sh`.
5. Confirm `SELECT count(*) FROM facilities WHERE type='reboks' AND active=true;` matches the CSV row
   count, and `(venue, sub_venue)` are unique.
6. Confirm the bot's pre-warm lookup (Project B) resolves every scheduled `(venue, sub_venue)`.

---

## Self-Review

**Spec coverage (Project A spec sections):**
- §2 pipeline (scrape→csv→plan→apply): Tasks 5, 6, 7. ✓
- §3 quintet structure: Tasks 1–6 (types, formatters, validators, db, constants, config, mains). ✓
- §4 data shapes (FacilityRecord, key, validator, db queries, config, constants): Tasks 1–4. ✓
- §5 cmd mains: Tasks 5, 6. ✓
- §6 catalog emits CSV: Task 7. ✓
- §7 shell scripts: Task 9. ✓
- §8 removals (reconcile.go, subcommand, DeriveFacilities retained): Task 8. ✓
- §9 testing (validators, formatters, db dbtest, plan/apply): Tasks 1–4 + Task 9 step 6 e2e. ✓
- §9.1 live verification: Task 9 step 6. ✓
- §10.2 flag-based config: Task 3. ✓

**Placeholder scan:** No TBD/TODO. The previously-flagged planear accessor question is resolved:
`RecordAddition.New`, `RecordUpdate.New`, `RecordDeletion.Old` verified in
`../planear/pkg/types/records.go`.

**Type consistency:** `types.FacilityRecord{Venue, SubVenue}`, `ExtractFacilityKey`, `FacilityMap`,
`GetAllFacilities`/`UpsertFacility`/`DeactivateFacility`, `LoadDBClient`, `BuildDSN`,
`FacilitiesPlanFilename`, `WriteFacilitiesCSV` are used with identical names/signatures across Tasks
1–9. ✓

**No open items.** All planear accessors and store method signatures verified against source.

```
