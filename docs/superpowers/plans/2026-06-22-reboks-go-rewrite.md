# REBOKS Booking Go Rewrite Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Rewrite the TypeScript REBOKS booking bot in Go, in-place, re-targeting it at the intranet facilities schema — scrape the catalog, reconcile `facilities` (type=reboks) via planear, seed wave priority into `booking_schedules`, and write per-hour `facility_bookings` on a successful booking.

**Architecture:** One Go binary (`cmd/reboks`) with four subcommands (`catalog`, `reconcile`, `seed-schedules`, `book`) over focused `internal/` packages (`model`, `config`, `db`, `reboks`, `auth`, `notify`, `catalog`, `reconcile`, `booking`, `seed`). The DB layer uses `pgx/v5` (pgxpool, owner role → bypasses RLS). Catalog reconcile reuses the public `planear` generic engine. The live-fire path ports the proven TS timing/captcha/burst behavior 1:1.

**Tech Stack:** Go 1.26, `pgx/v5` + `pgxpool`, `planear@v1.0.3`, `chromedp` (SAML), `golang.org/x/sync` (semaphore + singleflight), `gopkg.in/yaml.v3`, dockerized Postgres for DB tests.

## Global Constraints

_Every task's requirements implicitly include this section._

- **Module:** `github.com/ShearesWeb/reboks-booking`; **Go 1.26** (chromedp v0.15.1 requires go 1.26; planear floor is 1.22.2). Docker/CI must use go 1.26.
- **planear import paths** (exact): `github.com/algebananazzzzz/planear/pkg/core/diff`, `.../pkg/core/apply`, `.../pkg/types` (top-level `pkg/types`, **not** `pkg/core/types`). Use `ComputePlanDiff` + `ExecuteOperations` (no plan files). `ComputeLayers` not needed (leave `Plan.Layers` nil). After `ExecuteOperations`, **inspect `report.Failure`** — per-op errors do NOT surface in the returned error. Handlers run concurrently (NumCPU) → must be goroutine-safe (pgxpool) and idempotent.
- **Enum string values** must match intranet exactly: `facility_type (sheares|reboks|nus|external)`, `booking_status (available|pending|conflicted|confirmed)`.
- **Timezone:** all date/fire math pins `Asia/Singapore`; assert `time.LoadLocation("Asia/Singapore")` succeeds at startup.
- **REBOKS exact strings:** activity names contain deliberate typos (`"...Start 9.30pm"` missing close paren; `"After Hours(Start 9.30pm)"` no space). `findByName` is exact trimmed-string equality. Preserve byte-for-byte in JSON, `reboks_activity`, and fixtures.
- **REBOKS base URL** ends in `/index.php`; paths are **string-concatenated** (never `net/url.JoinPath`, which drops `index.php`). The client supports a `REBOKS_BASE_URL` env override (default the production URL) so tests can point at an `httptest` server.
- **CSRF rotation:** CodeIgniter regenerates `csrf_test_name` after each POST — re-fetch the relevant HTML to re-scrape it immediately before every POST (group select, **captcha resubmit**, each cart delete, checkout).
- **Captcha resubmit is POST** with body `{csrf_test_name: <fresh, from the captcha page>, captcha_response: <code>}`. The captcha image URL is the **per-challenge** URL parsed from the page HTML, not a static path.
- **DB writes:** `facility_bookings` per-hour, `ON CONFLICT (facility_id,booked_date,hour) DO NOTHING`; `status` not written (DB DEFAULT `available`; claims trigger owns it later). Reconcile delete = **soft delete** (`active=false`); hard delete never used. Connect as Postgres owner role (bypasses RLS — no JCRC needed).
- **Cross-repo deploy order:** intranet Liquibase priority/reboks_activity migration FIRST → `catalog` → `reconcile --apply` → one-time `seed-schedules` → retire `bookings.yaml`.

**Task numbering:** tasks are numbered **within each phase** (refer to work as "Phase N / Task M"). Execute phases in order 1 → 6; within a phase, tasks in order.

---

## Phase 1 — Foundation (scaffold, model, config, db)

This phase lays the module foundation: `go.mod`, the entire `internal/model` domain, the `internal/config` loaders (settings/catalog/env), and the full `internal/db` `pgxpool` `Store` with a dockerized-Postgres test harness. Every later phase consumes these signatures verbatim from the SHARED INTERFACE CONTRACT.

**Asia/Singapore note:** no time math lives in this phase. `model.FacilityBooking.BookedDate` is a `time.Time`; the `internal/booking` phase constructs it in `Asia/Singapore`. `internal/db` writes it as a `DATE` and reads it back; tests use a fixed `time.Date(..., time.UTC)` truncated to midnight to keep DATE round-trips deterministic.

**Test harness prerequisite:** the DB tests require a running Docker daemon. Each DB test spins a throwaway `postgres:16-alpine` container, waits for readiness, applies `testSchemaDDL` (the intranet `enum.*` types + the three tables + the migration-05 `priority`/`reboks_activity` columns, with RLS/policy/grant/trigger statements stripped because they reference `internal.*` helpers absent from a bare Postgres), runs the test against it, and tears the container down via `t.Cleanup`. Tests are guarded by `testing.Short()` so `go test -short ./...` skips them on machines without Docker.

---

### Task 1: Module scaffold + go.mod + .gitignore

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/go.mod` (new)
- `/Users/bytedance/shearesweb/reboks-booking/.gitignore` (edit — append Go artifacts)

**Interfaces:**
- Consumes: nothing.
- Produces: module `github.com/ShearesWeb/reboks-booking`, go 1.26.

**Steps:**

- [ ] Initialize the module. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go mod init github.com/ShearesWeb/reboks-booking
  ```

  Expected output: `go: creating new go.mod: module github.com/ShearesWeb/reboks-booking`

- [ ] Pin the Go version and add the dependencies the contract names. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go mod edit -go=1.26 && \
  go get github.com/jackc/pgx/v5@latest && \
  go get github.com/jackc/pgx/v5/pgxpool@latest && \
  go get github.com/algebananazzzzz/planear@v1.0.3 && \
  go get github.com/chromedp/chromedp@latest && \
  go get golang.org/x/sync@latest && \
  go get gopkg.in/yaml.v3@latest && \
  go get github.com/joho/godotenv@latest
  ```

  Expected: `go get` lines printing resolved versions, no error. (Other phases use chromedp/sync; fetching now keeps `go.mod` stable.)

- [ ] Verify the module compiles (no packages yet, so this just validates go.mod). Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go build ./... && echo BUILD_OK
  ```

  Expected output: `BUILD_OK`

- [ ] Append Go build artifacts to `.gitignore`. Add these lines at the end of `/Users/bytedance/shearesweb/reboks-booking/.gitignore`:

  ```gitignore

  # Go
  /reboks
  /cmd/reboks/reboks
  *.test
  *.out
  ```

- [ ] Commit. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add go.mod go.sum .gitignore && git commit -m "chore(go): scaffold module + pin deps"
  ```

  Expected: one commit created.

---

### Task 2: `internal/model` — enums

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/internal/model/model.go` (new)
- `/Users/bytedance/shearesweb/reboks-booking/internal/model/model_test.go` (new)

**Interfaces:**
- Consumes: nothing.
- Produces: `type FacilityType string`, `type BookingStatus string`, the eight enum consts.

**Steps:**

- [ ] Write the failing test. Create `/Users/bytedance/shearesweb/reboks-booking/internal/model/model_test.go`:

  ```go
  package model

  import "testing"

  func TestFacilityTypeValues(t *testing.T) {
  	cases := map[FacilityType]string{
  		FacilitySheares:  "sheares",
  		FacilityReboks:   "reboks",
  		FacilityNUS:      "nus",
  		FacilityExternal: "external",
  	}
  	for got, want := range cases {
  		if string(got) != want {
  			t.Errorf("FacilityType = %q, want %q", got, want)
  		}
  	}
  }

  func TestBookingStatusValues(t *testing.T) {
  	cases := map[BookingStatus]string{
  		StatusAvailable:  "available",
  		StatusPending:    "pending",
  		StatusConflicted: "conflicted",
  		StatusConfirmed:  "confirmed",
  	}
  	for got, want := range cases {
  		if string(got) != want {
  			t.Errorf("BookingStatus = %q, want %q", got, want)
  		}
  	}
  }
  ```

- [ ] Run it; it must fail to compile (no symbols yet). Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/model/ 2>&1 | head -5
  ```

  Expected: `undefined: FacilitySheares` (and friends) / build failed.

- [ ] Create the minimal implementation `/Users/bytedance/shearesweb/reboks-booking/internal/model/model.go`:

  ```go
  // Package model holds the REBOKS booking domain types. Enum string values
  // mirror the intranet enum.* Postgres types exactly so pgx scan/cast works.
  package model

  // FacilityType mirrors enum.facility_type.
  type FacilityType string

  const (
  	FacilitySheares  FacilityType = "sheares"
  	FacilityReboks   FacilityType = "reboks"
  	FacilityNUS      FacilityType = "nus"
  	FacilityExternal FacilityType = "external"
  )

  // BookingStatus mirrors enum.booking_status.
  type BookingStatus string

  const (
  	StatusAvailable  BookingStatus = "available"
  	StatusPending    BookingStatus = "pending"
  	StatusConflicted BookingStatus = "conflicted"
  	StatusConfirmed  BookingStatus = "confirmed"
  )
  ```

- [ ] Run the test; it passes. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/model/
  ```

  Expected: `ok  	github.com/ShearesWeb/reboks-booking/internal/model`

- [ ] Commit. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/model && git commit -m "feat(model): facility_type + booking_status enums"
  ```

---

### Task 3: `internal/model` — struct types (DB + catalog + flow)

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/internal/model/model.go` (edit — append types)
- `/Users/bytedance/shearesweb/reboks-booking/internal/model/model_test.go` (edit — append tests)

**Interfaces:**
- Consumes: `time.Time` (stdlib).
- Produces: `Facility`, `BookingSchedule`, `FacilityBooking`, `Catalog`, `CatalogVenue`, `CatalogSubVenue`, `CatalogActivity`, `ReboksIDs`, `Slot`, `CartItem` (exact fields per contract).

**Steps:**

- [ ] Append the failing test to `/Users/bytedance/shearesweb/reboks-booking/internal/model/model_test.go`:

  ```go

  import "reflect"

  func TestFacilityCSVTags(t *testing.T) {
  	want := map[string]string{
  		"ID": "-", "Venue": "venue", "SubVenue": "sub_venue",
  		"Type": "type", "Active": "active",
  	}
  	rt := reflect.TypeOf(Facility{})
  	for name, tag := range want {
  		f, ok := rt.FieldByName(name)
  		if !ok {
  			t.Fatalf("Facility missing field %s", name)
  		}
  		if got := f.Tag.Get("csv"); got != tag {
  			t.Errorf("Facility.%s csv tag = %q, want %q", name, got, tag)
  		}
  	}
  }

  func TestStructsConstruct(t *testing.T) {
  	f := Facility{ID: 1, Venue: "V", SubVenue: "S", Type: FacilityReboks, Active: true}
  	bs := BookingSchedule{FacilityID: 1, DayOfWeek: 0, Hour: 19, Priority: 0, ReboksActivity: "A"}
  	fb := FacilityBooking{FacilityID: 1, Hour: 19}
  	cat := Catalog{GeneratedAt: "t", GroupOneID: "94", GroupOneName: "N", Venues: []CatalogVenue{{
  		Venue: "V", SubVenues: []CatalogSubVenue{{SubVenue: "S", Activities: []CatalogActivity{
  			{Activity: "A", ActivityID: "260", VenueID: "9", SubVenueID: "73"}}}}}}}
  	ids := ReboksIDs{ActivityID: "260", VenueID: "9", SubVenueID: "73"}
  	sl := Slot{RowNum: 1, Venue: "V", SubVenue: "S", Date: "2026-08-25", TimeFrom: "19:00", TimeTo: "20:00"}
  	ci := CartItem{Activity: "A", SubVenue: "S", Date: "2026-08-25", TimeFrom: "19:00", TimeTo: "20:00"}
  	if f.Type != FacilityReboks || bs.Hour != 19 || fb.FacilityID != 1 ||
  		cat.Venues[0].SubVenues[0].Activities[0].ActivityID != "260" ||
  		ids.VenueID != "9" || sl.RowNum != 1 || ci.Activity != "A" {
  		t.Fatal("struct field wiring mismatch")
  	}
  }
  ```

  (Merge the `import "reflect"` into the existing import block — make the top of the file `import (\n\t"reflect"\n\t"testing"\n)`.)

- [ ] Run; expect compile failure. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/model/ 2>&1 | head -5
  ```

  Expected: `undefined: Facility` / build failed.

- [ ] Append the structs to `/Users/bytedance/shearesweb/reboks-booking/internal/model/model.go`. Add `import "time"` at the top of the file (under the package comment), then append:

  ```go

  // Facility is a catalog row in facilities. csv tags drive planear's
  // field-level RecordUpdate.Changes (only tagged fields are diffed for updates).
  type Facility struct {
  	ID       int          `csv:"-"`
  	Venue    string       `csv:"venue"`
  	SubVenue string       `csv:"sub_venue"`
  	Type     FacilityType `csv:"type"`
  	Active   bool         `csv:"active"`
  }

  // BookingSchedule is the recurring recipe row the bot reads (booking_schedules).
  // DayOfWeek: 0..6, 0 = Sunday (Go time.Weekday). Hour: 0..23 start hour.
  // Priority: lower fires first. ReboksActivity: activity name for ID resolution.
  type BookingSchedule struct {
  	FacilityID     int
  	DayOfWeek      int
  	Hour           int
  	Priority       int
  	ReboksActivity string
  }

  // FacilityBooking is one secured hour (facility_bookings). Status is DB-default.
  type FacilityBooking struct {
  	FacilityID int
  	BookedDate time.Time
  	Hour       int
  }

  // Catalog is the scraped REBOKS hierarchy (config/reboks-catalog.json).
  type Catalog struct {
  	GeneratedAt  string         `json:"generatedAt"`
  	GroupOneID   string         `json:"groupOneId"`
  	GroupOneName string         `json:"groupOneName"`
  	Venues       []CatalogVenue `json:"venues"`
  }

  type CatalogVenue struct {
  	Venue     string            `json:"venue"`
  	SubVenues []CatalogSubVenue `json:"subVenues"`
  }

  type CatalogSubVenue struct {
  	SubVenue   string            `json:"subVenue"`
  	Activities []CatalogActivity `json:"activities"`
  }

  type CatalogActivity struct {
  	Activity   string `json:"activity"`
  	ActivityID string `json:"activityId"`
  	VenueID    string `json:"venueId"`
  	SubVenueID string `json:"subVenueId"`
  }

  // ReboksIDs is the fire-time numeric triple for one activity.
  type ReboksIDs struct {
  	ActivityID string
  	VenueID    string
  	SubVenueID string
  }

  // Slot is one parsed live-search result row.
  type Slot struct {
  	RowNum   int
  	Venue    string
  	SubVenue string
  	Date     string
  	TimeFrom string
  	TimeTo   string
  }

  // CartItem is one parsed cart line.
  type CartItem struct {
  	Activity string
  	SubVenue string
  	Date     string
  	TimeFrom string
  	TimeTo   string
  }
  ```

- [ ] Run; passes. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/model/
  ```

  Expected: `ok  	github.com/ShearesWeb/reboks-booking/internal/model`

- [ ] Commit. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/model && git commit -m "feat(model): domain structs (facility/schedule/booking/catalog/slot/cart)"
  ```

---

### Task 4: `config/settings.yaml` + `internal/config` LoadSettings

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/config/settings.yaml` (new — mirrors the `settings:` block of `src/config/bookings.yaml`)
- `/Users/bytedance/shearesweb/reboks-booking/internal/config/settings.go` (new)
- `/Users/bytedance/shearesweb/reboks-booking/internal/config/settings_test.go` (new)
- `/Users/bytedance/shearesweb/reboks-booking/internal/config/testdata/settings_no_concurrency.yaml` (new)

**Interfaces:**
- Consumes: `gopkg.in/yaml.v3`.
- Produces: `type Settings struct {...}`, `func LoadSettings(path string) (Settings, error)` (SearchConcurrency default 3).

**Steps:**

- [ ] Create `/Users/bytedance/shearesweb/reboks-booking/config/settings.yaml` (values copied from `src/config/bookings.yaml`'s settings block; `search_concurrency` is the schema.ts default 3):

  ```yaml
  booking_window_days: 62
  booking_range_days: 7
  fire_time: "09:00:00"
  pre_warm_minutes: 5
  keepalive_interval_seconds: 30
  search_concurrency: 3
  group_sid: "5456-104358"
  group_one: "NUS Halls & Residential Colleges"
  group_two: "Other Sports Activity"
  ```

- [ ] Create the default-test fixture `/Users/bytedance/shearesweb/reboks-booking/internal/config/testdata/settings_no_concurrency.yaml` (omits `search_concurrency` to prove the default):

  ```yaml
  booking_window_days: 62
  booking_range_days: 7
  fire_time: "09:00:00"
  pre_warm_minutes: 5
  keepalive_interval_seconds: 30
  group_sid: "5456-104358"
  group_one: "NUS Halls & Residential Colleges"
  group_two: "Other Sports Activity"
  ```

- [ ] Write the failing test `/Users/bytedance/shearesweb/reboks-booking/internal/config/settings_test.go`:

  ```go
  package config

  import "testing"

  func TestLoadSettings(t *testing.T) {
  	s, err := LoadSettings("../../config/settings.yaml")
  	if err != nil {
  		t.Fatalf("LoadSettings: %v", err)
  	}
  	if s.BookingWindowDays != 62 {
  		t.Errorf("BookingWindowDays = %d, want 62", s.BookingWindowDays)
  	}
  	if s.BookingRangeDays != 7 {
  		t.Errorf("BookingRangeDays = %d, want 7", s.BookingRangeDays)
  	}
  	if s.FireTime != "09:00:00" {
  		t.Errorf("FireTime = %q, want 09:00:00", s.FireTime)
  	}
  	if s.PreWarmMinutes != 5 {
  		t.Errorf("PreWarmMinutes = %d, want 5", s.PreWarmMinutes)
  	}
  	if s.KeepaliveIntervalSeconds != 30 {
  		t.Errorf("KeepaliveIntervalSeconds = %d, want 30", s.KeepaliveIntervalSeconds)
  	}
  	if s.SearchConcurrency != 3 {
  		t.Errorf("SearchConcurrency = %d, want 3", s.SearchConcurrency)
  	}
  	if s.GroupSID != "5456-104358" {
  		t.Errorf("GroupSID = %q", s.GroupSID)
  	}
  	if s.GroupOne != "NUS Halls & Residential Colleges" {
  		t.Errorf("GroupOne = %q", s.GroupOne)
  	}
  	if s.GroupTwo != "Other Sports Activity" {
  		t.Errorf("GroupTwo = %q", s.GroupTwo)
  	}
  }

  func TestLoadSettingsDefaultsConcurrency(t *testing.T) {
  	s, err := LoadSettings("testdata/settings_no_concurrency.yaml")
  	if err != nil {
  		t.Fatalf("LoadSettings: %v", err)
  	}
  	if s.SearchConcurrency != 3 {
  		t.Errorf("SearchConcurrency default = %d, want 3", s.SearchConcurrency)
  	}
  }

  func TestLoadSettingsMissingFile(t *testing.T) {
  	if _, err := LoadSettings("testdata/does_not_exist.yaml"); err == nil {
  		t.Fatal("expected error for missing file")
  	}
  }
  ```

- [ ] Run; expect failure. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/config/ 2>&1 | head -5
  ```

  Expected: `undefined: LoadSettings` / build failed.

- [ ] Create `/Users/bytedance/shearesweb/reboks-booking/internal/config/settings.go`:

  ```go
  // Package config loads bot settings, the scraped catalog, and env secrets.
  package config

  import (
  	"fmt"
  	"os"

  	"gopkg.in/yaml.v3"
  )

  // Settings is the bot's tuning block (config/settings.yaml).
  type Settings struct {
  	BookingWindowDays        int    `yaml:"booking_window_days"`
  	BookingRangeDays         int    `yaml:"booking_range_days"`
  	FireTime                 string `yaml:"fire_time"`
  	PreWarmMinutes           int    `yaml:"pre_warm_minutes"`
  	KeepaliveIntervalSeconds int    `yaml:"keepalive_interval_seconds"`
  	SearchConcurrency        int    `yaml:"search_concurrency"`
  	GroupSID                 string `yaml:"group_sid"`
  	GroupOne                 string `yaml:"group_one"`
  	GroupTwo                 string `yaml:"group_two"`
  }

  // LoadSettings reads settings.yaml. SearchConcurrency defaults to 3 when unset
  // (mirrors schema.ts), so callers always get a usable worker-pool size.
  func LoadSettings(path string) (Settings, error) {
  	var s Settings
  	b, err := os.ReadFile(path)
  	if err != nil {
  		return s, fmt.Errorf("read settings %q: %w", path, err)
  	}
  	if err := yaml.Unmarshal(b, &s); err != nil {
  		return s, fmt.Errorf("parse settings %q: %w", path, err)
  	}
  	if s.SearchConcurrency == 0 {
  		s.SearchConcurrency = 3
  	}
  	return s, nil
  }
  ```

- [ ] Run; passes. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/config/
  ```

  Expected: `ok  	github.com/ShearesWeb/reboks-booking/internal/config`

- [ ] Commit. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add config/settings.yaml internal/config && git commit -m "feat(config): settings.yaml + LoadSettings (concurrency default 3)"
  ```

---

### Task 5: `internal/config` LoadCatalog + CatalogIndex.Lookup

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/internal/config/catalog.go` (new)
- `/Users/bytedance/shearesweb/reboks-booking/internal/config/catalog_test.go` (new)
- `/Users/bytedance/shearesweb/reboks-booking/internal/config/testdata/catalog.json` (new)

**Interfaces:**
- Consumes: `model.Catalog`, `model.ReboksIDs`.
- Produces: `func LoadCatalog(path string) (*model.Catalog, error)`, `type CatalogIndex`, `func NewCatalogIndex(c *model.Catalog) *CatalogIndex`, `func (ix *CatalogIndex) Lookup(venue, subVenue, activity string) (model.ReboksIDs, bool)`.

**Steps:**

- [ ] Create the fixture `/Users/bytedance/shearesweb/reboks-booking/internal/config/testdata/catalog.json` (note the deliberate typo activity name with the missing closing paren — must round-trip byte-for-byte; this is the INVARIANT from spec §1):

  ```json
  {
    "generatedAt": "2026-06-22T09:00:00+08:00",
    "groupOneId": "94",
    "groupOneName": "NUS Halls & Residential Colleges",
    "venues": [
      {
        "venue": "Kent Ridge - Stadium",
        "subVenues": [
          {
            "subVenue": "Stadium Field 1",
            "activities": [
              { "activity": "Stadium Field No 1 (Halls/RCs)", "activityId": "260", "venueId": "9", "subVenueId": "73" },
              { "activity": "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm", "activityId": "249", "venueId": "9", "subVenueId": "73" }
            ]
          }
        ]
      }
    ]
  }
  ```

- [ ] Write the failing test `/Users/bytedance/shearesweb/reboks-booking/internal/config/catalog_test.go`:

  ```go
  package config

  import "testing"

  func TestLoadCatalog(t *testing.T) {
  	c, err := LoadCatalog("testdata/catalog.json")
  	if err != nil {
  		t.Fatalf("LoadCatalog: %v", err)
  	}
  	if c.GroupOneID != "94" {
  		t.Errorf("GroupOneID = %q, want 94", c.GroupOneID)
  	}
  	if len(c.Venues) != 1 || len(c.Venues[0].SubVenues) != 1 {
  		t.Fatalf("unexpected venue shape: %+v", c.Venues)
  	}
  	if got := c.Venues[0].SubVenues[0].Activities[1].Activity; got != "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm" {
  		t.Errorf("typo activity name not preserved: %q", got)
  	}
  }

  func TestCatalogIndexLookup(t *testing.T) {
  	c, err := LoadCatalog("testdata/catalog.json")
  	if err != nil {
  		t.Fatalf("LoadCatalog: %v", err)
  	}
  	ix := NewCatalogIndex(c)

  	ids, ok := ix.Lookup("Kent Ridge - Stadium", "Stadium Field 1", "Stadium Field No 1 (Halls/RCs)")
  	if !ok {
  		t.Fatal("daytime lookup miss")
  	}
  	if ids.ActivityID != "260" || ids.VenueID != "9" || ids.SubVenueID != "73" {
  		t.Errorf("daytime ids = %+v", ids)
  	}

  	ids2, ok := ix.Lookup("Kent Ridge - Stadium", "Stadium Field 1", "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm")
  	if !ok || ids2.ActivityID != "249" {
  		t.Errorf("after-hours lookup = %+v ok=%v", ids2, ok)
  	}

  	if _, ok := ix.Lookup("Kent Ridge - Stadium", "Stadium Field 1", "Nope"); ok {
  		t.Error("expected miss for unknown activity")
  	}
  	if _, ok := ix.Lookup("Nowhere", "Nope", "Nope"); ok {
  		t.Error("expected miss for unknown venue")
  	}
  }
  ```

- [ ] Run; expect failure. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/config/ -run Catalog 2>&1 | head -5
  ```

  Expected: `undefined: LoadCatalog` / build failed.

- [ ] Create `/Users/bytedance/shearesweb/reboks-booking/internal/config/catalog.go`:

  ```go
  package config

  import (
  	"encoding/json"
  	"fmt"
  	"os"

  	"github.com/ShearesWeb/reboks-booking/internal/model"
  )

  // LoadCatalog reads config/reboks-catalog.json into a *model.Catalog.
  func LoadCatalog(path string) (*model.Catalog, error) {
  	b, err := os.ReadFile(path)
  	if err != nil {
  		return nil, fmt.Errorf("read catalog %q: %w", path, err)
  	}
  	var c model.Catalog
  	if err := json.Unmarshal(b, &c); err != nil {
  		return nil, fmt.Errorf("parse catalog %q: %w", path, err)
  	}
  	return &c, nil
  }

  // CatalogIndex resolves (venue, subVenue, activity) -> numeric REBOKS IDs.
  // The key uses NUL separators because venue/sub-venue strings never contain NUL.
  type CatalogIndex struct {
  	byKey map[string]model.ReboksIDs
  }

  func catalogKey(venue, subVenue, activity string) string {
  	return venue + "\x00" + subVenue + "\x00" + activity
  }

  // NewCatalogIndex flattens the nested catalog into a lookup map.
  func NewCatalogIndex(c *model.Catalog) *CatalogIndex {
  	ix := &CatalogIndex{byKey: make(map[string]model.ReboksIDs)}
  	for _, v := range c.Venues {
  		for _, sv := range v.SubVenues {
  			for _, a := range sv.Activities {
  				ix.byKey[catalogKey(v.Venue, sv.SubVenue, a.Activity)] = model.ReboksIDs{
  					ActivityID: a.ActivityID,
  					VenueID:    a.VenueID,
  					SubVenueID: a.SubVenueID,
  				}
  			}
  		}
  	}
  	return ix
  }

  // Lookup returns the IDs for an exact (venue, subVenue, activity) triple.
  // Match is exact-string per the REBOKS findByName INVARIANT (§1).
  func (ix *CatalogIndex) Lookup(venue, subVenue, activity string) (model.ReboksIDs, bool) {
  	ids, ok := ix.byKey[catalogKey(venue, subVenue, activity)]
  	return ids, ok
  }
  ```

- [ ] Run; passes. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/config/
  ```

  Expected: `ok  	github.com/ShearesWeb/reboks-booking/internal/config`

- [ ] Commit. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/config && git commit -m "feat(config): LoadCatalog + CatalogIndex.Lookup"
  ```

---

### Task 6: `internal/config` LoadEnv

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/internal/config/env.go` (new)
- `/Users/bytedance/shearesweb/reboks-booking/internal/config/env_test.go` (new)

**Interfaces:**
- Consumes: `github.com/joho/godotenv` (optional — only loaded if `.env` exists).
- Produces: `type Env struct {...}`, `func LoadEnv() (Env, error)`.

**Steps:**

- [ ] Write the failing test `/Users/bytedance/shearesweb/reboks-booking/internal/config/env_test.go`. It sets/clears env vars (so it must not run in parallel and restores after):

  ```go
  package config

  import (
  	"os"
  	"testing"
  )

  func TestLoadEnv(t *testing.T) {
  	vars := map[string]string{
  		"DATABASE_URL":            "postgres://u:p@h:5432/db",
  		"NUS_USERNAME":            "a@u.nus.edu",
  		"NUS_PASSWORD":            "secret",
  		"TELEGRAM_BOT_TOKEN":      "123:ABC",
  		"TELEGRAM_CHAT_ID":        "-1002",
  		"TELEGRAM_LINKED_CHAT_ID": "-1003",
  	}
  	for k, v := range vars {
  		t.Setenv(k, v)
  	}
  	e, err := LoadEnv()
  	if err != nil {
  		t.Fatalf("LoadEnv: %v", err)
  	}
  	if e.DatabaseURL != "postgres://u:p@h:5432/db" {
  		t.Errorf("DatabaseURL = %q", e.DatabaseURL)
  	}
  	if e.ReboksUser != "a@u.nus.edu" || e.ReboksPass != "secret" {
  		t.Errorf("reboks creds = %q / %q", e.ReboksUser, e.ReboksPass)
  	}
  	if e.TelegramBotToken != "123:ABC" || e.TelegramChatID != "-1002" || e.TelegramLinkedChatID != "-1003" {
  		t.Errorf("telegram fields = %+v", e)
  	}
  }

  func TestLoadEnvMissingDatabaseURL(t *testing.T) {
  	// Clear the required var; Telegram fields are optional so leave them.
  	t.Setenv("DATABASE_URL", "")
  	t.Setenv("NUS_USERNAME", "a@u.nus.edu")
  	t.Setenv("NUS_PASSWORD", "secret")
  	os.Unsetenv("DATABASE_URL")
  	if _, err := LoadEnv(); err == nil {
  		t.Fatal("expected error when DATABASE_URL unset")
  	}
  }
  ```

- [ ] Run; expect failure. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/config/ -run Env 2>&1 | head -5
  ```

  Expected: `undefined: LoadEnv` / build failed.

- [ ] Create `/Users/bytedance/shearesweb/reboks-booking/internal/config/env.go`:

  ```go
  package config

  import (
  	"fmt"
  	"os"

  	"github.com/joho/godotenv"
  )

  // Env holds runtime secrets. DatabaseURL + reboks creds are required;
  // the Telegram fields are optional (captcha-assist only).
  type Env struct {
  	DatabaseURL          string
  	ReboksUser           string
  	ReboksPass           string
  	TelegramBotToken     string
  	TelegramChatID       string
  	TelegramLinkedChatID string
  }

  // LoadEnv reads process env (best-effort sourcing a local .env first).
  // A missing .env is fine; a missing required var is an error.
  func LoadEnv() (Env, error) {
  	_ = godotenv.Load() // optional; ignore "no such file"
  	e := Env{
  		DatabaseURL:          os.Getenv("DATABASE_URL"),
  		ReboksUser:           os.Getenv("NUS_USERNAME"),
  		ReboksPass:           os.Getenv("NUS_PASSWORD"),
  		TelegramBotToken:     os.Getenv("TELEGRAM_BOT_TOKEN"),
  		TelegramChatID:       os.Getenv("TELEGRAM_CHAT_ID"),
  		TelegramLinkedChatID: os.Getenv("TELEGRAM_LINKED_CHAT_ID"),
  	}
  	if e.DatabaseURL == "" {
  		return e, fmt.Errorf("DATABASE_URL is required")
  	}
  	if e.ReboksUser == "" || e.ReboksPass == "" {
  		return e, fmt.Errorf("NUS_USERNAME and NUS_PASSWORD are required")
  	}
  	return e, nil
  }
  ```

- [ ] Run; passes. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/config/
  ```

  Expected: `ok  	github.com/ShearesWeb/reboks-booking/internal/config`

- [ ] Commit. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/config && git commit -m "feat(config): LoadEnv (DATABASE_URL + creds required, telegram optional)"
  ```

---

### Task 7: DB test harness (dockerized Postgres + intranet DDL)

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/internal/db/schema_test_ddl.go` (new — DDL string in a non-test file so any package-internal test file can use it)
- `/Users/bytedance/shearesweb/reboks-booking/internal/db/testharness_test.go` (new)

**Interfaces:**
- Consumes: `pgxpool.New`, `(*pgxpool.Pool).Ping/Exec/Close`, `os/exec` (docker CLI).
- Produces: `const testSchemaDDL string`, `func testStore(t *testing.T) *Store`, `func dockerAvailable() bool`.

> **Why a const DDL, not Liquibase:** the throwaway Postgres has no `internal.is_jcrc`, `internal.auth_user_id`, `enum` schema pre-created, or `updated_at` trigger functions. `testSchemaDDL` copies the intranet table shapes (`01/02/03.sql`) + enums (`08/09.sql`) byte-compatibly, **omits** RLS/policy/grant/trigger changesets (they need `internal.*`), and **adds** the migration-05 columns `priority SMALLINT NOT NULL DEFAULT 100` + `reboks_activity TEXT`. The column names/types/constraints that the `Store` queries depend on are reproduced exactly.

**Steps:**

- [ ] Create the DDL file `/Users/bytedance/shearesweb/reboks-booking/internal/db/schema_test_ddl.go`:

  ```go
  package db

  // testSchemaDDL is the throwaway-Postgres schema used by DB tests. It mirrors
  // the intranet changelogs (table/facilities/01,02,03; enum/08,09) plus the
  // migration-05 priority/reboks_activity columns. RLS/policy/grant/trigger
  // statements are intentionally omitted: they reference internal.* helpers that
  // do not exist in a bare Postgres and are irrelevant to the bot's owner-role
  // connection (which bypasses RLS).
  const testSchemaDDL = `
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
  CREATE INDEX idx_booking_schedules_day_of_week ON booking_schedules(day_of_week);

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
  CREATE INDEX idx_facility_bookings_date ON facility_bookings(booked_date);
  CREATE INDEX idx_facility_bookings_facility_id ON facility_bookings(facility_id);
  `
  ```

- [ ] Create the harness `/Users/bytedance/shearesweb/reboks-booking/internal/db/testharness_test.go`:

  ```go
  package db

  import (
  	"context"
  	"fmt"
  	"os/exec"
  	"strings"
  	"testing"
  	"time"

  	"github.com/jackc/pgx/v5/pgxpool"
  )

  // dockerAvailable reports whether the docker CLI + daemon are usable.
  func dockerAvailable() bool {
  	return exec.Command("docker", "info").Run() == nil
  }

  // testStore starts a throwaway postgres:16-alpine container, waits for it to
  // accept connections, applies testSchemaDDL, and returns a Store wired to it.
  // The container and pool are torn down via t.Cleanup.
  func testStore(t *testing.T) *Store {
  	t.Helper()
  	if testing.Short() {
  		t.Skip("skipping DB test in -short mode")
  	}
  	if !dockerAvailable() {
  		t.Skip("docker not available")
  	}

  	const (
  		pw   = "test"
  		dbnm = "reboks_test"
  	)
  	// Random host port; let docker pick by publishing container 5432 to an
  	// ephemeral host port, then read it back.
  	name := fmt.Sprintf("reboks-pg-%d", time.Now().UnixNano())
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

  	portOut, err := exec.Command("docker", "port", name, "5432/tcp").Output()
  	if err != nil {
  		t.Fatalf("docker port: %v", err)
  	}
  	// e.g. "0.0.0.0:49153\n[::]:49153\n" -> take the port after the last colon of line 1.
  	line := strings.SplitN(strings.TrimSpace(string(portOut)), "\n", 2)[0]
  	hostPort := line[strings.LastIndex(line, ":")+1:]
  	dsn := fmt.Sprintf("postgres://postgres:%s@127.0.0.1:%s/%s?sslmode=disable", pw, hostPort, dbnm)

  	ctx := context.Background()
  	// Wait up to 30s for the server to accept connections.
  	deadline := time.Now().Add(30 * time.Second)
  	var pool *pgxpool.Pool
  	for {
  		pool, err = pgxpool.New(ctx, dsn)
  		if err == nil && pool.Ping(ctx) == nil {
  			break
  		}
  		if pool != nil {
  			pool.Close()
  		}
  		if time.Now().After(deadline) {
  			t.Fatalf("postgres not ready: %v", err)
  		}
  		time.Sleep(300 * time.Millisecond)
  	}
  	if _, err := pool.Exec(ctx, testSchemaDDL); err != nil {
  		pool.Close()
  		t.Fatalf("apply schema: %v", err)
  	}
  	s := &Store{pool: pool}
  	t.Cleanup(s.Close)
  	return s
  }
  ```

  (`Store` and its `pool` field + `Close()` are implemented in Task 8; this file references them so it compiles only once Task 8 lands. That ordering is intentional: write the harness, then make it compile with the Store.)

- [ ] Do NOT commit yet — this file won't compile until Task 8 defines `Store`. Proceed to Task 8.

---

### Task 8: `internal/db` Store — New/Close + facility CRUD

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/internal/db/store.go` (new)
- `/Users/bytedance/shearesweb/reboks-booking/internal/db/facilities_test.go` (new)

**Interfaces:**
- Consumes: `pgxpool.New`, `(*pgxpool.Pool).Ping/Query/QueryRow/Exec/Close`, `pgx.ErrNoRows`, `model.Facility`, `model.FacilityReboks`.
- Produces: `type Store struct { pool *pgxpool.Pool }`, `func New(ctx, dsn) (*Store, error)`, `func (s *Store) Close()`, `ListReboksFacilities`, `InsertFacility`, `UpdateFacility`, `DeactivateFacility`, `FacilityIDByVenue`.

**Steps:**

- [ ] Write the failing test `/Users/bytedance/shearesweb/reboks-booking/internal/db/facilities_test.go`:

  ```go
  package db

  import (
  	"context"
  	"errors"
  	"testing"

  	"github.com/ShearesWeb/reboks-booking/internal/model"
  	"github.com/jackc/pgx/v5"
  )

  func TestInsertAndListReboksFacilities(t *testing.T) {
  	s := testStore(t)
  	ctx := context.Background()

  	want := model.Facility{Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", Type: model.FacilityReboks, Active: true}
  	if err := s.InsertFacility(ctx, want); err != nil {
  		t.Fatalf("InsertFacility: %v", err)
  	}
  	// ON CONFLICT DO NOTHING: second insert is a no-op, not an error.
  	if err := s.InsertFacility(ctx, want); err != nil {
  		t.Fatalf("InsertFacility (dup): %v", err)
  	}
  	// A non-reboks row must be excluded by ListReboksFacilities.
  	if err := s.InsertFacility(ctx, model.Facility{Venue: "Sheares Hall", SubVenue: "MPH", Type: model.FacilitySheares, Active: true}); err != nil {
  		t.Fatalf("InsertFacility sheares: %v", err)
  	}

  	got, err := s.ListReboksFacilities(ctx)
  	if err != nil {
  		t.Fatalf("ListReboksFacilities: %v", err)
  	}
  	if len(got) != 1 {
  		t.Fatalf("len = %d, want 1 (reboks only): %+v", len(got), got)
  	}
  	if got[0].Venue != want.Venue || got[0].SubVenue != want.SubVenue ||
  		got[0].Type != model.FacilityReboks || !got[0].Active || got[0].ID == 0 {
  		t.Errorf("got %+v", got[0])
  	}
  }

  func TestFacilityIDByVenueAndUpdateDeactivate(t *testing.T) {
  	s := testStore(t)
  	ctx := context.Background()

  	if err := s.InsertFacility(ctx, model.Facility{Venue: "V", SubVenue: "S", Type: model.FacilityReboks, Active: true}); err != nil {
  		t.Fatalf("InsertFacility: %v", err)
  	}
  	id, err := s.FacilityIDByVenue(ctx, "V", "S")
  	if err != nil {
  		t.Fatalf("FacilityIDByVenue: %v", err)
  	}
  	if id == 0 {
  		t.Fatal("id == 0")
  	}

  	// Missing venue -> pgx.ErrNoRows.
  	if _, err := s.FacilityIDByVenue(ctx, "nope", "nope"); !errors.Is(err, pgx.ErrNoRows) {
  		t.Fatalf("missing venue err = %v, want ErrNoRows", err)
  	}

  	// Update by id changes sub_venue.
  	if err := s.UpdateFacility(ctx, model.Facility{ID: id, Venue: "V", SubVenue: "S2", Type: model.FacilityReboks, Active: true}); err != nil {
  		t.Fatalf("UpdateFacility: %v", err)
  	}
  	id2, err := s.FacilityIDByVenue(ctx, "V", "S2")
  	if err != nil || id2 != id {
  		t.Fatalf("after update: id2=%d err=%v", id2, err)
  	}

  	// Deactivate by id; row drops out of ListReboksFacilities only if filtered by active.
  	if err := s.DeactivateFacility(ctx, id); err != nil {
  		t.Fatalf("DeactivateFacility: %v", err)
  	}
  	list, err := s.ListReboksFacilities(ctx)
  	if err != nil {
  		t.Fatalf("list: %v", err)
  	}
  	if len(list) != 1 || list[0].Active {
  		t.Fatalf("expected 1 row with Active=false, got %+v", list)
  	}
  }
  ```

  > Note: `ListReboksFacilities` filters by `type='reboks'` only (per contract comment), **not** by `active`, so the deactivated row still appears with `Active=false`. The live-fire read path (`ReadSchedules`, Task 9) is what filters `active=true`.

- [ ] Run; expect failure. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/db/ 2>&1 | head -5
  ```

  Expected: `undefined: Store` / build failed (both `store.go` and the harness reference `Store`).

- [ ] Create `/Users/bytedance/shearesweb/reboks-booking/internal/db/store.go`:

  ```go
  // Package db is the pgxpool-backed store for facilities, booking_schedules,
  // and facility_bookings. Connect as the Postgres owner role (bypasses RLS).
  // All methods take ctx first and are goroutine-safe (pool, not single conn).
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

  // ListReboksFacilities returns every type='reboks' facility (active or not).
  func (s *Store) ListReboksFacilities(ctx context.Context) ([]model.Facility, error) {
  	rows, err := s.pool.Query(ctx,
  		`SELECT id, venue, sub_venue, type, active FROM facilities WHERE type = 'reboks' ORDER BY id`)
  	if err != nil {
  		return nil, fmt.Errorf("query reboks facilities: %w", err)
  	}
  	defer rows.Close()
  	var out []model.Facility
  	for rows.Next() {
  		var f model.Facility
  		if err := rows.Scan(&f.ID, &f.Venue, &f.SubVenue, &f.Type, &f.Active); err != nil {
  			return nil, fmt.Errorf("scan facility: %w", err)
  		}
  		out = append(out, f)
  	}
  	return out, rows.Err()
  }

  // InsertFacility inserts a catalog row; idempotent on (venue, sub_venue).
  func (s *Store) InsertFacility(ctx context.Context, f model.Facility) error {
  	_, err := s.pool.Exec(ctx,
  		`INSERT INTO facilities (venue, sub_venue, type, active)
  		 VALUES ($1, $2, $3, $4)
  		 ON CONFLICT (venue, sub_venue) DO NOTHING`,
  		f.Venue, f.SubVenue, f.Type, f.Active)
  	if err != nil {
  		return fmt.Errorf("insert facility: %w", err)
  	}
  	return nil
  }

  // UpdateFacility updates the mutable columns of a facility by id.
  func (s *Store) UpdateFacility(ctx context.Context, f model.Facility) error {
  	_, err := s.pool.Exec(ctx,
  		`UPDATE facilities SET venue=$1, sub_venue=$2, type=$3, active=$4, updated_at=now() WHERE id=$5`,
  		f.Venue, f.SubVenue, f.Type, f.Active, f.ID)
  	if err != nil {
  		return fmt.Errorf("update facility %d: %w", f.ID, err)
  	}
  	return nil
  }

  // DeactivateFacility soft-deletes by id (active=false). Hard delete is never
  // used: FK ON DELETE CASCADE would wipe schedules + bookings (§4).
  func (s *Store) DeactivateFacility(ctx context.Context, id int) error {
  	_, err := s.pool.Exec(ctx,
  		`UPDATE facilities SET active=false, updated_at=now() WHERE id=$1`, id)
  	if err != nil {
  		return fmt.Errorf("deactivate facility %d: %w", id, err)
  	}
  	return nil
  }

  // FacilityIDByVenue resolves a facility id; pgx.ErrNoRows if absent.
  func (s *Store) FacilityIDByVenue(ctx context.Context, venue, subVenue string) (int, error) {
  	var id int
  	err := s.pool.QueryRow(ctx,
  		`SELECT id FROM facilities WHERE venue=$1 AND sub_venue=$2`, venue, subVenue).Scan(&id)
  	if err != nil {
  		return 0, err
  	}
  	return id, nil
  }
  ```

- [ ] Run the DB tests (requires Docker). Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/db/ -run 'Facilities|FacilityID' -v 2>&1 | tail -15
  ```

  Expected: `--- PASS: TestInsertAndListReboksFacilities`, `--- PASS: TestFacilityIDByVenueAndUpdateDeactivate`, `ok`. (If Docker is down: `--- SKIP` lines and `ok ... [no tests to run]`-style pass.)

- [ ] Confirm `-short` skips DB tests cleanly. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test -short ./internal/db/ 2>&1 | tail -3
  ```

  Expected: `ok` with the tests skipped (no docker invoked).

- [ ] Commit (harness + store together now compile). Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/db && git commit -m "feat(db): Store New/Close + facility CRUD + dockerized test harness"
  ```

---

### Task 9: `internal/db` ReadSchedules + UpsertSchedule

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/internal/db/schedules.go` (new)
- `/Users/bytedance/shearesweb/reboks-booking/internal/db/schedules_test.go` (new)

**Interfaces:**
- Consumes: `model.BookingSchedule`, pool query/exec.
- Produces: `type ScheduleRow struct {...}`, `func (s *Store) ReadSchedules(ctx) ([]ScheduleRow, error)` (JOIN facilities WHERE type='reboks' AND active=true ORDER BY priority ASC), `func (s *Store) UpsertSchedule(ctx, bs) error` (ON CONFLICT (facility_id,day_of_week,hour) DO UPDATE).

**Steps:**

- [ ] Write the failing test `/Users/bytedance/shearesweb/reboks-booking/internal/db/schedules_test.go`:

  ```go
  package db

  import (
  	"context"
  	"testing"

  	"github.com/ShearesWeb/reboks-booking/internal/model"
  )

  func TestUpsertScheduleIdempotentAndReadOrder(t *testing.T) {
  	s := testStore(t)
  	ctx := context.Background()

  	// Two reboks facilities (one active, one inactive) + one sheares.
  	mustInsert := func(f model.Facility) int {
  		if err := s.InsertFacility(ctx, f); err != nil {
  			t.Fatalf("InsertFacility %+v: %v", f, err)
  		}
  		id, err := s.FacilityIDByVenue(ctx, f.Venue, f.SubVenue)
  		if err != nil {
  			t.Fatalf("id %+v: %v", f, err)
  		}
  		return id
  	}
  	idA := mustInsert(model.Facility{Venue: "V1", SubVenue: "S1", Type: model.FacilityReboks, Active: true})
  	idB := mustInsert(model.Facility{Venue: "V2", SubVenue: "S2", Type: model.FacilityReboks, Active: true})
  	idInactive := mustInsert(model.Facility{Venue: "V3", SubVenue: "S3", Type: model.FacilityReboks, Active: true})
  	idSheares := mustInsert(model.Facility{Venue: "V4", SubVenue: "S4", Type: model.FacilitySheares, Active: true})

  	// idB priority 0 (fires first), idA priority 2.
  	for _, bs := range []model.BookingSchedule{
  		{FacilityID: idA, DayOfWeek: 1, Hour: 19, Priority: 2, ReboksActivity: "A-act"},
  		{FacilityID: idB, DayOfWeek: 1, Hour: 19, Priority: 0, ReboksActivity: "B-act"},
  		{FacilityID: idInactive, DayOfWeek: 1, Hour: 19, Priority: 1, ReboksActivity: "I-act"},
  		{FacilityID: idSheares, DayOfWeek: 1, Hour: 19, Priority: 0, ReboksActivity: "S-act"},
  	} {
  		if err := s.UpsertSchedule(ctx, bs); err != nil {
  			t.Fatalf("UpsertSchedule %+v: %v", bs, err)
  		}
  	}
  	// Deactivate one reboks facility -> its schedule must drop from ReadSchedules.
  	if err := s.DeactivateFacility(ctx, idInactive); err != nil {
  		t.Fatalf("DeactivateFacility: %v", err)
  	}

  	// Re-upsert idA with a new priority + activity: idempotent UPDATE, no dup row.
  	if err := s.UpsertSchedule(ctx, model.BookingSchedule{
  		FacilityID: idA, DayOfWeek: 1, Hour: 19, Priority: 3, ReboksActivity: "A-act-v2",
  	}); err != nil {
  		t.Fatalf("UpsertSchedule reupsert: %v", err)
  	}

  	rows, err := s.ReadSchedules(ctx)
  	if err != nil {
  		t.Fatalf("ReadSchedules: %v", err)
  	}
  	// Only idB and idA survive (active reboks). sheares + inactive excluded.
  	if len(rows) != 2 {
  		t.Fatalf("len = %d, want 2: %+v", len(rows), rows)
  	}
  	// ORDER BY priority ASC: idB (0) then idA (3).
  	if rows[0].FacilityID != idB || rows[0].Priority != 0 || rows[0].Venue != "V2" || rows[0].ReboksActivity != "B-act" {
  		t.Errorf("row0 = %+v", rows[0])
  	}
  	if rows[1].FacilityID != idA || rows[1].Priority != 3 || rows[1].ReboksActivity != "A-act-v2" {
  		t.Errorf("row1 = %+v (expected updated priority 3 + A-act-v2)", rows[1])
  	}
  	if rows[1].DayOfWeek != 1 || rows[1].Hour != 19 {
  		t.Errorf("row1 dow/hour = %d/%d", rows[1].DayOfWeek, rows[1].Hour)
  	}
  }
  ```

- [ ] Run; expect failure. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/db/ -run Schedule 2>&1 | head -5
  ```

  Expected: `undefined: ScheduleRow` (or `UpsertSchedule`) / build failed.

- [ ] Create `/Users/bytedance/shearesweb/reboks-booking/internal/db/schedules.go`:

  ```go
  package db

  import (
  	"context"
  	"fmt"

  	"github.com/ShearesWeb/reboks-booking/internal/model"
  )

  // ScheduleRow is a booking_schedules row joined with its facility's venue.
  type ScheduleRow struct {
  	FacilityID     int
  	Venue          string
  	SubVenue       string
  	DayOfWeek      int
  	Hour           int
  	Priority       int
  	ReboksActivity string
  }

  // ReadSchedules returns the live-fire recipe: active reboks schedules,
  // priority-ascending (lower fires first). reboks_activity may be NULL in the
  // table; COALESCE to "" so the scan target is a plain string.
  func (s *Store) ReadSchedules(ctx context.Context) ([]ScheduleRow, error) {
  	rows, err := s.pool.Query(ctx, `
  		SELECT bs.facility_id, f.venue, f.sub_venue, bs.day_of_week, bs.hour,
  		       bs.priority, COALESCE(bs.reboks_activity, '')
  		FROM booking_schedules bs
  		JOIN facilities f ON f.id = bs.facility_id
  		WHERE f.type = 'reboks' AND f.active = true
  		ORDER BY bs.priority ASC, bs.facility_id, bs.day_of_week, bs.hour`)
  	if err != nil {
  		return nil, fmt.Errorf("query schedules: %w", err)
  	}
  	defer rows.Close()
  	var out []ScheduleRow
  	for rows.Next() {
  		var r ScheduleRow
  		if err := rows.Scan(&r.FacilityID, &r.Venue, &r.SubVenue, &r.DayOfWeek, &r.Hour, &r.Priority, &r.ReboksActivity); err != nil {
  			return nil, fmt.Errorf("scan schedule: %w", err)
  		}
  		out = append(out, r)
  	}
  	return out, rows.Err()
  }

  // UpsertSchedule inserts or updates a schedule row by its unique
  // (facility_id, day_of_week, hour) key, refreshing priority + reboks_activity.
  func (s *Store) UpsertSchedule(ctx context.Context, bs model.BookingSchedule) error {
  	_, err := s.pool.Exec(ctx, `
  		INSERT INTO booking_schedules (facility_id, day_of_week, hour, priority, reboks_activity)
  		VALUES ($1, $2, $3, $4, $5)
  		ON CONFLICT (facility_id, day_of_week, hour)
  		DO UPDATE SET priority = EXCLUDED.priority,
  		              reboks_activity = EXCLUDED.reboks_activity,
  		              updated_at = now()`,
  		bs.FacilityID, bs.DayOfWeek, bs.Hour, bs.Priority, bs.ReboksActivity)
  	if err != nil {
  		return fmt.Errorf("upsert schedule (fac=%d dow=%d hr=%d): %w", bs.FacilityID, bs.DayOfWeek, bs.Hour, err)
  	}
  	return nil
  }
  ```

- [ ] Run; passes. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/db/ -run Schedule -v 2>&1 | tail -8
  ```

  Expected: `--- PASS: TestUpsertScheduleIdempotentAndReadOrder`, `ok`.

- [ ] Commit. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/db && git commit -m "feat(db): ReadSchedules (join+priority order) + UpsertSchedule (idempotent)"
  ```

---

### Task 10: `internal/db` InsertBooking + HasColumn

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/internal/db/bookings.go` (new)
- `/Users/bytedance/shearesweb/reboks-booking/internal/db/bookings_test.go` (new)

**Interfaces:**
- Consumes: `model.FacilityBooking`, pool exec/queryrow, `time.Time`.
- Produces: `func (s *Store) InsertBooking(ctx, b) error` (ON CONFLICT (facility_id,booked_date,hour) DO NOTHING), `func (s *Store) HasColumn(ctx, table, column) (bool, error)`.

**Steps:**

- [ ] Write the failing test `/Users/bytedance/shearesweb/reboks-booking/internal/db/bookings_test.go`:

  ```go
  package db

  import (
  	"context"
  	"testing"
  	"time"

  	"github.com/ShearesWeb/reboks-booking/internal/model"
  )

  func TestInsertBookingIdempotent(t *testing.T) {
  	s := testStore(t)
  	ctx := context.Background()

  	if err := s.InsertFacility(ctx, model.Facility{Venue: "V", SubVenue: "S", Type: model.FacilityReboks, Active: true}); err != nil {
  		t.Fatalf("InsertFacility: %v", err)
  	}
  	id, err := s.FacilityIDByVenue(ctx, "V", "S")
  	if err != nil {
  		t.Fatalf("FacilityIDByVenue: %v", err)
  	}

  	d := time.Date(2026, 8, 25, 0, 0, 0, 0, time.UTC)
  	b := model.FacilityBooking{FacilityID: id, BookedDate: d, Hour: 19}
  	if err := s.InsertBooking(ctx, b); err != nil {
  		t.Fatalf("InsertBooking: %v", err)
  	}
  	// ON CONFLICT DO NOTHING: re-insert is a no-op.
  	if err := s.InsertBooking(ctx, b); err != nil {
  		t.Fatalf("InsertBooking dup: %v", err)
  	}

  	// Verify exactly one row, status DB-defaulted to 'available'.
  	var count int
  	var status string
  	if err := s.pool.QueryRow(ctx,
  		`SELECT count(*), max(status::text) FROM facility_bookings WHERE facility_id=$1 AND booked_date=$2 AND hour=$3`,
  		id, d, 19).Scan(&count, &status); err != nil {
  		t.Fatalf("verify query: %v", err)
  	}
  	if count != 1 {
  		t.Errorf("count = %d, want 1", count)
  	}
  	if status != string(model.StatusAvailable) {
  		t.Errorf("status = %q, want available (DB default)", status)
  	}
  }

  func TestHasColumn(t *testing.T) {
  	s := testStore(t)
  	ctx := context.Background()

  	ok, err := s.HasColumn(ctx, "booking_schedules", "priority")
  	if err != nil {
  		t.Fatalf("HasColumn priority: %v", err)
  	}
  	if !ok {
  		t.Error("priority column should exist")
  	}
  	ok, err = s.HasColumn(ctx, "booking_schedules", "reboks_activity")
  	if err != nil {
  		t.Fatalf("HasColumn reboks_activity: %v", err)
  	}
  	if !ok {
  		t.Error("reboks_activity column should exist")
  	}
  	ok, err = s.HasColumn(ctx, "booking_schedules", "does_not_exist")
  	if err != nil {
  		t.Fatalf("HasColumn missing: %v", err)
  	}
  	if ok {
  		t.Error("does_not_exist should be absent")
  	}
  }
  ```

- [ ] Run; expect failure. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/db/ -run 'Booking|HasColumn' 2>&1 | head -5
  ```

  Expected: `undefined: ... InsertBooking` / build failed.

- [ ] Create `/Users/bytedance/shearesweb/reboks-booking/internal/db/bookings.go`:

  ```go
  package db

  import (
  	"context"
  	"fmt"

  	"github.com/ShearesWeb/reboks-booking/internal/model"
  )

  // InsertBooking writes one secured hour. status is left to the DB DEFAULT
  // ('available'); the claims trigger owns it downstream (§6). Idempotent on
  // (facility_id, booked_date, hour).
  func (s *Store) InsertBooking(ctx context.Context, b model.FacilityBooking) error {
  	_, err := s.pool.Exec(ctx, `
  		INSERT INTO facility_bookings (facility_id, booked_date, hour)
  		VALUES ($1, $2, $3)
  		ON CONFLICT (facility_id, booked_date, hour) DO NOTHING`,
  		b.FacilityID, b.BookedDate, b.Hour)
  	if err != nil {
  		return fmt.Errorf("insert booking (fac=%d hr=%d): %w", b.FacilityID, b.Hour, err)
  	}
  	return nil
  }

  // HasColumn reports whether table.column exists in the current schema.
  // Used by seed-schedules as a fail-fast preflight before the migration lands.
  func (s *Store) HasColumn(ctx context.Context, table, column string) (bool, error) {
  	var exists bool
  	err := s.pool.QueryRow(ctx, `
  		SELECT EXISTS (
  			SELECT 1 FROM information_schema.columns
  			WHERE table_name = $1 AND column_name = $2
  		)`, table, column).Scan(&exists)
  	if err != nil {
  		return false, fmt.Errorf("has column %s.%s: %w", table, column, err)
  	}
  	return exists, nil
  }
  ```

- [ ] Run; passes. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/db/ -run 'Booking|HasColumn' -v 2>&1 | tail -8
  ```

  Expected: `--- PASS: TestInsertBookingIdempotent`, `--- PASS: TestHasColumn`, `ok`.

- [ ] Run the full Phase 1 suite (with Docker up) to confirm nothing regressed. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go vet ./... && go test ./... 2>&1 | tail -10
  ```

  Expected: `ok` for `internal/model`, `internal/config`, `internal/db`; `go vet` clean.

- [ ] Commit. Run:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/db && git commit -m "feat(db): InsertBooking (idempotent) + HasColumn preflight"
  ```

---

## Phase 2 — REBOKS client, auth, notify

This phase ports `src/api/client.ts`, `src/api/booking.ts`, `src/api/filters.ts`, `src/auth/saml.ts`, and `src/notify/telegram.ts` into Go packages `internal/reboks`, `internal/auth`, and `internal/notify`. Every regex, endpoint path, HTTP verb, CSRF re-fetch, and the single-flight captcha logic is reproduced byte-for-byte. All tests run against recorded fixtures (no live site).

**Dependency on Phase 1:** this phase imports `internal/model` (types `ReboksIDs`, `Slot`, `CartItem`) and `internal/config` (type `Settings`). If Phase 1 has not landed `internal/model` and `internal/config` when you execute, Task 1 below creates minimal stand-ins under those exact package paths so this phase compiles independently; the stitcher resolves the final ownership (Phase 1's definitions win — they are identical structurally).

### Task 1: Bootstrap module + minimal model/config types this phase consumes

**Files:**
- `go.mod` (create)
- `internal/model/model.go` (create — only the types this phase consumes; Phase 1 owns the full file)
- `internal/config/settings.go` (create — only the `Settings` struct this phase consumes; Phase 1 owns the full file)

**Interfaces:**
- Consumes: nothing
- Produces: `model.ReboksIDs`, `model.Slot`, `model.CartItem`, `config.Settings`

Steps:

- [ ] Initialise the module (idempotent — skip if `go.mod` already exists from Phase 1):

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking
  test -f go.mod || go mod init github.com/ShearesWeb/reboks-booking
  go mod edit -go=1.26
  cat go.mod
  ```

  Expected output includes:

  ```
  module github.com/ShearesWeb/reboks-booking
  go 1.26
  ```

- [ ] If `internal/model/model.go` does NOT exist, create it with exactly the consumed types (skip this step entirely if Phase 1 already produced the file):

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/model/model.go
  package model

  // ReboksIDs are the three numeric REBOKS filter IDs for one activity row.
  type ReboksIDs struct {
  	ActivityID string
  	VenueID    string
  	SubVenueID string
  }

  // Slot is one parsed search-result row.
  type Slot struct {
  	RowNum   int
  	Venue    string
  	SubVenue string
  	Date     string
  	TimeFrom string
  	TimeTo   string
  }

  // CartItem is one parsed shopping-cart line.
  type CartItem struct {
  	Activity string
  	SubVenue string
  	Date     string
  	TimeFrom string
  	TimeTo   string
  }
  ```

- [ ] If `internal/config/settings.go` does NOT exist, create it with exactly the consumed struct (skip if Phase 1 already produced it):

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/config/settings.go
  package config

  // Settings is the booking configuration consumed by the reboks client.
  type Settings struct {
  	BookingWindowDays        int
  	BookingRangeDays         int
  	FireTime                 string
  	PreWarmMinutes           int
  	KeepaliveIntervalSeconds int
  	SearchConcurrency        int
  	GroupSID                 string
  	GroupOne                 string
  	GroupTwo                 string
  }
  ```

- [ ] Verify it builds:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go build ./internal/... 2>&1 | head
  ```

  Expected: no output (clean build).

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add go.mod internal/model internal/config && git commit -m "chore(go): bootstrap module + consumed model/config types"
  ```

### Task 2: Client construction, cookie header, URL concat, CSRF scrape

**Files:**
- `internal/reboks/client_test.go` (create)
- `internal/reboks/client.go` (create)

**Interfaces:**
- Consumes: nothing
- Produces: `func NewClient(cookies map[string]string) *Client`, `func (c *Client) CSRF() string`, `func (c *Client) cookieHeader() string`, `func (c *Client) url(path string) string`, `func (c *Client) extractCSRF(html string)`

Steps:

- [ ] Write the failing test. Ports `src/api/client.test.ts` (cookie header, URL concat keeping `index.php`, CSRF store, CSRF scrape regex `/name="csrf_test_name"\s+value="([^"]+)"/`):

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/reboks/client_test.go
  package reboks

  import (
  	"strings"
  	"testing"
  )

  func TestNewClientCookieHeader(t *testing.T) {
  	c := NewClient(map[string]string{"ci_session": "abc123", "csrf_cookie_name": "token456"})
  	h := c.cookieHeader()
  	if !strings.Contains(h, "ci_session=abc123") {
  		t.Fatalf("missing ci_session: %q", h)
  	}
  	if !strings.Contains(h, "csrf_cookie_name=token456") {
  		t.Fatalf("missing csrf_cookie_name: %q", h)
  	}
  }

  func TestURLConcatKeepsIndexPHP(t *testing.T) {
  	c := NewClient(nil)
  	got := c.url("/facilities/group_booking")
  	want := "https://reboks.nus.edu.sg/nus_public_web/public/index.php/facilities/group_booking"
  	if got != want {
  		t.Fatalf("url = %q, want %q", got, want)
  	}
  }

  func TestExtractCSRF(t *testing.T) {
  	c := NewClient(nil)
  	c.extractCSRF(`<input type="hidden" name="csrf_test_name" value="abc123def456">`)
  	if c.CSRF() != "abc123def456" {
  		t.Fatalf("csrf = %q, want abc123def456", c.CSRF())
  	}
  }

  func TestExtractCSRFNoMatchKeepsOld(t *testing.T) {
  	c := NewClient(nil)
  	c.extractCSRF(`<input name="csrf_test_name" value="first">`)
  	c.extractCSRF(`<div>no token here</div>`)
  	if c.CSRF() != "first" {
  		t.Fatalf("csrf overwritten on no-match: %q", c.CSRF())
  	}
  }
  ```

- [ ] Run it — must fail to compile (no `client.go` yet):

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ 2>&1 | head
  ```

  Expected: `undefined: NewClient` (or build failure).

- [ ] Write the minimal implementation. `BASE_URL` is concatenated (matches `client.ts:1-2,33-35`); cookie merge from `Set-Cookie` (matches `updateCookies` `client.ts:14-25`); CSRF regex matches `client.ts:42-48`. Note: the client honors the `REBOKS_BASE_URL` env override (default the production URL) so tests can point it at an `httptest` server:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/reboks/client.go
  package reboks

  import (
  	"net/http"
  	"os"
  	"regexp"
  	"sort"
  	"strings"
  	"sync"
  )

  // reboksBaseURL returns the REBOKS base URL, honoring REBOKS_BASE_URL. Read
  // PER CALL (not at package init) so tests can point the client at an httptest
  // server via t.Setenv after the package has already loaded.
  func reboksBaseURL() string {
  	if v := os.Getenv("REBOKS_BASE_URL"); v != "" {
  		return v
  	}
  	return "https://reboks.nus.edu.sg/nus_public_web/public/index.php"
  }

  var csrfRe = regexp.MustCompile(`name="csrf_test_name"\s+value="([^"]+)"`)

  // Client is the CodeIgniter REBOKS HTTP client: an http.Client with a manual
  // cookie jar (host-scoped) and the rotating csrf_test_name token.
  type Client struct {
  	httpc *http.Client
  	mu    sync.Mutex
  	jar   map[string]string
  	csrf  string
  }

  // NewClient seeds the cookie jar from the given name->value map (typically the
  // chromedp SAML cookies for reboks.nus.edu.sg).
  func NewClient(cookies map[string]string) *Client {
  	jar := make(map[string]string, len(cookies))
  	for k, v := range cookies {
  		jar[k] = v
  	}
  	return &Client{httpc: &http.Client{}, jar: jar}
  }

  // CSRF returns the last-scraped csrf_test_name token.
  func (c *Client) CSRF() string {
  	c.mu.Lock()
  	defer c.mu.Unlock()
  	return c.csrf
  }

  func (c *Client) cookieHeader() string {
  	c.mu.Lock()
  	defer c.mu.Unlock()
  	keys := make([]string, 0, len(c.jar))
  	for k := range c.jar {
  		keys = append(keys, k)
  	}
  	sort.Strings(keys)
  	parts := make([]string, 0, len(keys))
  	for _, k := range keys {
  		parts = append(parts, k+"="+c.jar[k])
  	}
  	return strings.Join(parts, "; ")
  }

  func (c *Client) url(path string) string {
  	return reboksBaseURL() + path
  }

  func (c *Client) extractCSRF(html string) {
  	m := csrfRe.FindStringSubmatch(html)
  	if m != nil {
  		c.mu.Lock()
  		c.csrf = m[1]
  		c.mu.Unlock()
  	}
  }

  // updateCookies merges Set-Cookie headers into the jar (name=value, first segment).
  func (c *Client) updateCookies(res *http.Response) {
  	c.mu.Lock()
  	defer c.mu.Unlock()
  	for _, sc := range res.Header["Set-Cookie"] {
  		first := strings.SplitN(sc, ";", 2)[0]
  		eq := strings.Index(first, "=")
  		if eq > 0 {
  			name := strings.TrimSpace(first[:eq])
  			value := strings.TrimSpace(first[eq+1:])
  			c.jar[name] = value
  		}
  	}
  }
  ```

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestNewClientCookieHeader|TestURLConcat|TestExtractCSRF' -v 2>&1 | tail -20
  ```

  Expected: `PASS` with `ok  github.com/ShearesWeb/reboks-booking/internal/reboks`.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): client cookie jar, url concat, csrf scrape"
  ```

### Task 3: HTTP verb helpers — Get, GetHTML, GetJSON, PostHTML, PostFollowRedirect, GetFullURL

**Files:**
- `internal/reboks/client_http_test.go` (create)
- `internal/reboks/client.go` (edit)

**Interfaces:**
- Consumes: `func (c *Client) cookieHeader() string`, `func (c *Client) url(path string) string`, `func (c *Client) extractCSRF(html string)`
- Produces: `func (c *Client) Get(path string) (bool, error)`, `func (c *Client) GetHTML(path string) (string, error)`, `func (c *Client) GetJSON(path string, out any) error`, `func (c *Client) PostHTML(path string, form url.Values) (string, error)`, `func (c *Client) post(path string, form url.Values) (*http.Response, []byte, error)`, `func (c *Client) PostFollowRedirect(path string, form url.Values) (finalURL string, err error)`, `func (c *Client) GetFullURL(rawurl string) ([]byte, error)`

The verbs mirror `client.ts`: `get` follows redirects (`redirect: "follow"`), `getHtml` re-scrapes CSRF (`client.ts:59-64`), `getJson` decodes JSON (`client.ts:66-69`), `post` sends `application/x-www-form-urlencoded` (`client.ts:71-86`), `postHtml` re-scrapes CSRF after POST (`client.ts:88-96`), `postFollowRedirect` follows up to 5 manual 301/302/303 hops as GET (`client.ts:98-129`), `getFullUrl` fetches an absolute URL with the cookie header (`client.ts:131-138`).

Steps:

- [ ] Write the failing test using an `httptest.Server`. The client targets a fixed `baseURL`, so override the base via a package-test seam: the test injects a custom transport that rewrites `https://reboks.nus.edu.sg` to the test server. Use a `RoundTripper`:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/reboks/client_http_test.go
  package reboks

  import (
  	"net/http"
  	"net/http/httptest"
  	"net/url"
  	"strings"
  	"testing"
  )

  // rewriteTransport sends every request to the test server regardless of host,
  // preserving the path+query so we can assert on it.
  type rewriteTransport struct{ target *url.URL }

  func (rt *rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
  	req.URL.Scheme = rt.target.Scheme
  	req.URL.Host = rt.target.Host
  	return http.DefaultTransport.RoundTrip(req)
  }

  func newTestClient(t *testing.T, srv *httptest.Server) *Client {
  	t.Helper()
  	u, err := url.Parse(srv.URL)
  	if err != nil {
  		t.Fatal(err)
  	}
  	c := NewClient(map[string]string{"ci_session": "seed"})
  	c.httpc = &http.Client{Transport: &rewriteTransport{target: u}}
  	return c
  }

  func TestGetReturnsOK(t *testing.T) {
  	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		if r.Header.Get("Cookie") != "ci_session=seed" {
  			t.Errorf("cookie header = %q", r.Header.Get("Cookie"))
  		}
  		w.WriteHeader(200)
  	}))
  	defer srv.Close()
  	c := newTestClient(t, srv)
  	ok, err := c.Get("/home")
  	if err != nil || !ok {
  		t.Fatalf("Get ok=%v err=%v", ok, err)
  	}
  }

  func TestGetHTMLScrapesCSRF(t *testing.T) {
  	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		w.Write([]byte(`<input name="csrf_test_name" value="tok99">`))
  	}))
  	defer srv.Close()
  	c := newTestClient(t, srv)
  	html, err := c.GetHTML("/cart")
  	if err != nil {
  		t.Fatal(err)
  	}
  	if !strings.Contains(html, "tok99") {
  		t.Fatalf("html = %q", html)
  	}
  	if c.CSRF() != "tok99" {
  		t.Fatalf("csrf = %q, want tok99", c.CSRF())
  	}
  }

  func TestGetJSONDecodes(t *testing.T) {
  	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		w.Write([]byte(`{"name":"basketball","id":"7"}`))
  	}))
  	defer srv.Close()
  	c := newTestClient(t, srv)
  	var out struct {
  		Name string `json:"name"`
  		ID   string `json:"id"`
  	}
  	if err := c.GetJSON("/ajax/x", &out); err != nil {
  		t.Fatal(err)
  	}
  	if out.Name != "basketball" || out.ID != "7" {
  		t.Fatalf("out = %+v", out)
  	}
  }

  func TestPostHTMLSendsFormAndScrapesCSRF(t *testing.T) {
  	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		if r.Method != "POST" {
  			t.Errorf("method = %s", r.Method)
  		}
  		if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
  			t.Errorf("content-type = %q", ct)
  		}
  		r.ParseForm()
  		if r.PostForm.Get("captcha_response") != "AB12" {
  			t.Errorf("captcha_response = %q", r.PostForm.Get("captcha_response"))
  		}
  		w.Write([]byte(`<input name="csrf_test_name" value="postTok">`))
  	}))
  	defer srv.Close()
  	c := newTestClient(t, srv)
  	form := url.Values{"csrf_test_name": {"old"}, "captcha_response": {"AB12"}}
  	html, err := c.PostHTML("/facilities/group_booking", form)
  	if err != nil {
  		t.Fatal(err)
  	}
  	if !strings.Contains(html, "postTok") || c.CSRF() != "postTok" {
  		t.Fatalf("html=%q csrf=%q", html, c.CSRF())
  	}
  }

  func TestPostFollowRedirectFollowsToFinalURL(t *testing.T) {
  	mux := http.NewServeMux()
  	mux.HandleFunc("/cart", func(w http.ResponseWriter, r *http.Request) {
  		http.Redirect(w, r, "/cart/success?id=5", http.StatusSeeOther)
  	})
  	mux.HandleFunc("/cart/success", func(w http.ResponseWriter, r *http.Request) {
  		w.WriteHeader(200)
  	})
  	srv := httptest.NewServer(mux)
  	defer srv.Close()
  	c := newTestClient(t, srv)
  	final, err := c.PostFollowRedirect("/cart", url.Values{"pay": {"SUBMIT NOW"}})
  	if err != nil {
  		t.Fatal(err)
  	}
  	if !strings.Contains(final, "/cart/success") {
  		t.Fatalf("final = %q", final)
  	}
  }

  func TestGetFullURLReturnsBytes(t *testing.T) {
  	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		w.Write([]byte("PNGDATA"))
  	}))
  	defer srv.Close()
  	c := newTestClient(t, srv)
  	b, err := c.GetFullURL(srv.URL + "/captcha_setup")
  	if err != nil {
  		t.Fatal(err)
  	}
  	if string(b) != "PNGDATA" {
  		t.Fatalf("body = %q", b)
  	}
  }
  ```

- [ ] Run — must fail (helpers undefined):

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestGet|TestPost' 2>&1 | head
  ```

  Expected: `undefined: c.Get` / build failure.

- [ ] Add the verb helpers to `internal/reboks/client.go`. Append these methods and add `bytes`, `encoding/json`, `io`, `net/url` to imports:

  ```go
  // appended to internal/reboks/client.go

  // do issues a request, merges Set-Cookie, and returns the response.
  func (c *Client) doGet(rawurl string) (*http.Response, error) {
  	req, err := http.NewRequest(http.MethodGet, rawurl, nil)
  	if err != nil {
  		return nil, err
  	}
  	req.Header.Set("Cookie", c.cookieHeader())
  	res, err := c.httpc.Do(req)
  	if err != nil {
  		return nil, err
  	}
  	c.updateCookies(res)
  	return res, nil
  }

  // Get fetches path (following redirects) and reports res.ok (2xx). Matches
  // client.ts get + addToCart's res.ok check.
  func (c *Client) Get(path string) (bool, error) {
  	res, err := c.doGet(c.url(path))
  	if err != nil {
  		return false, err
  	}
  	defer res.Body.Close()
  	io.Copy(io.Discard, res.Body)
  	return res.StatusCode >= 200 && res.StatusCode < 300, nil
  }

  // GetHTML fetches path, returns the body, and re-scrapes csrf_test_name.
  func (c *Client) GetHTML(path string) (string, error) {
  	res, err := c.doGet(c.url(path))
  	if err != nil {
  		return "", err
  	}
  	defer res.Body.Close()
  	body, err := io.ReadAll(res.Body)
  	if err != nil {
  		return "", err
  	}
  	html := string(body)
  	c.extractCSRF(html)
  	return html, nil
  }

  // GetJSON fetches path and decodes the JSON body into out.
  func (c *Client) GetJSON(path string, out any) error {
  	res, err := c.doGet(c.url(path))
  	if err != nil {
  		return err
  	}
  	defer res.Body.Close()
  	return json.NewDecoder(res.Body).Decode(out)
  }

  // post sends an x-www-form-urlencoded body and returns the response + body bytes.
  func (c *Client) post(path string, form url.Values) (*http.Response, []byte, error) {
  	req, err := http.NewRequest(http.MethodPost, c.url(path), strings.NewReader(form.Encode()))
  	if err != nil {
  		return nil, nil, err
  	}
  	req.Header.Set("Cookie", c.cookieHeader())
  	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
  	res, err := c.httpc.Do(req)
  	if err != nil {
  		return nil, nil, err
  	}
  	c.updateCookies(res)
  	body, err := io.ReadAll(res.Body)
  	res.Body.Close()
  	return res, body, err
  }

  // PostHTML POSTs form, returns the body, and re-scrapes csrf_test_name.
  func (c *Client) PostHTML(path string, form url.Values) (string, error) {
  	_, body, err := c.post(path, form)
  	if err != nil {
  		return "", err
  	}
  	html := string(body)
  	c.extractCSRF(html)
  	return html, nil
  }

  // PostFollowRedirect POSTs form then manually follows up to 5 redirect hops as
  // GET, returning the final URL. Matches client.ts postFollowRedirect.
  func (c *Client) PostFollowRedirect(path string, form url.Values) (string, error) {
  	noRedir := &http.Client{
  		Transport: c.httpc.Transport,
  		CheckRedirect: func(*http.Request, []*http.Request) error {
  			return http.ErrUseLastResponse
  		},
  	}
  	req, err := http.NewRequest(http.MethodPost, c.url(path), strings.NewReader(form.Encode()))
  	if err != nil {
  		return "", err
  	}
  	req.Header.Set("Cookie", c.cookieHeader())
  	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
  	res, err := noRedir.Do(req)
  	if err != nil {
  		return "", err
  	}
  	c.updateCookies(res)
  	current := res.Request.URL
  	for redirects := 0; (res.StatusCode == 301 || res.StatusCode == 302 || res.StatusCode == 303) && redirects < 5; redirects++ {
  		loc := res.Header.Get("Location")
  		io.Copy(io.Discard, res.Body)
  		res.Body.Close()
  		if loc == "" {
  			break
  		}
  		next, err := current.Parse(loc)
  		if err != nil {
  			return "", err
  		}
  		greq, err := http.NewRequest(http.MethodGet, next.String(), nil)
  		if err != nil {
  			return "", err
  		}
  		greq.Header.Set("Cookie", c.cookieHeader())
  		res, err = noRedir.Do(greq)
  		if err != nil {
  			return "", err
  		}
  		c.updateCookies(res)
  		current = next
  	}
  	final := current.String()
  	io.Copy(io.Discard, res.Body)
  	res.Body.Close()
  	return final, nil
  }

  // GetFullURL fetches an absolute URL with the cookie header (captcha image).
  func (c *Client) GetFullURL(rawurl string) ([]byte, error) {
  	res, err := c.doGet(rawurl)
  	if err != nil {
  		return nil, err
  	}
  	defer res.Body.Close()
  	return io.ReadAll(res.Body)
  }
  ```

  Ensure the import block of `client.go` now reads:

  ```go
  import (
  	"bytes"
  	"encoding/json"
  	"io"
  	"net/http"
  	"net/url"
  	"regexp"
  	"sort"
  	"strings"
  	"sync"
  )
  ```

  (`bytes` is reserved for the multipart in notify; if `go vet` flags it unused here, drop `bytes` from this file — it is only needed in Task 16.)

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestGet|TestPost' -v 2>&1 | tail -25
  ```

  Expected: all `--- PASS` lines, final `ok`.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): http verb helpers (get/json/post/redirect/fullurl)"
  ```

### Task 4: NormalizeHour

**Files:**
- `internal/reboks/booking_test.go` (create)
- `internal/reboks/booking.go` (create)

**Interfaces:**
- Consumes: nothing
- Produces: `func NormalizeHour(timeStr string) string`

Ports `normalizeHour` (`booking.ts:34-43`): regex `(\d{1,2}):(\d{2})\s*(am|pm)?` case-insensitive; pm + hour!=12 -> +12; am + hour==12 -> 0; output `H:MM` (NOT zero-padded). No match -> return input unchanged.

Steps:

- [ ] Write the failing test (cases from `booking.test.ts:106-122`):

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/reboks/booking_test.go
  package reboks

  import "testing"

  func TestNormalizeHour(t *testing.T) {
  	cases := []struct{ in, want string }{
  		{"9:00 am", "9:00"},
  		{"10:00 PM", "22:00"},
  		{"12:00 am", "0:00"},
  		{"12:00 pm", "12:00"},
  		{"18:00", "18:00"},
  		{"21:00", "21:00"},
  		{"not a time", "not a time"},
  	}
  	for _, c := range cases {
  		if got := NormalizeHour(c.in); got != c.want {
  			t.Errorf("NormalizeHour(%q) = %q, want %q", c.in, got, c.want)
  		}
  	}
  }
  ```

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run TestNormalizeHour 2>&1 | head
  ```

  Expected: `undefined: NormalizeHour`.

- [ ] Implement:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/reboks/booking.go
  package reboks

  import (
  	"regexp"
  	"strconv"
  )

  var hourRe = regexp.MustCompile(`(?i)(\d{1,2}):(\d{2})\s*(am|pm)?`)

  // NormalizeHour converts "9:00 am" / "10:00 PM" / "18:00" to non-zero-padded
  // 24h "H:MM" (e.g. "9:00", "22:00", "0:00"). Unparseable input is returned as-is.
  func NormalizeHour(timeStr string) string {
  	m := hourRe.FindStringSubmatch(timeStr)
  	if m == nil {
  		return timeStr
  	}
  	hour, _ := strconv.Atoi(m[1])
  	min := m[2]
  	ampm := ""
  	if len(m) > 3 {
  		ampm = m[3]
  	}
  	switch {
  	case (ampm == "pm" || ampm == "PM" || ampm == "Pm" || ampm == "pM") && hour != 12:
  		hour += 12
  	case (ampm == "am" || ampm == "AM" || ampm == "Am" || ampm == "aM") && hour == 12:
  		hour = 0
  	}
  	return strconv.Itoa(hour) + ":" + min
  }
  ```

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run TestNormalizeHour -v 2>&1 | tail
  ```

  Expected: `--- PASS: TestNormalizeHour`.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): NormalizeHour port"
  ```

### Task 5: FormatDateHuman

**Files:**
- `internal/reboks/booking_test.go` (edit)
- `internal/reboks/booking.go` (edit)

**Interfaces:**
- Consumes: nothing
- Produces: `func FormatDateHuman(t time.Time) string`

Ports `formatDate` (`booking.ts:45-56`): `"Mon, 25 Aug 2026"` — `Day, DD Mon YYYY` with two-digit zero-padded day. Go layout `"Mon, 02 Jan 2006"` reproduces this exactly.

Steps:

- [ ] Add the failing test:

  ```go
  // append to internal/reboks/booking_test.go
  import "time"  // add to existing import block

  func TestFormatDateHuman(t *testing.T) {
  	loc, _ := time.LoadLocation("Asia/Singapore")
  	d := time.Date(2026, time.July, 25, 0, 0, 0, 0, loc)
  	if got := FormatDateHuman(d); got != "Sat, 25 Jul 2026" {
  		t.Fatalf("FormatDateHuman = %q, want %q", got, "Sat, 25 Jul 2026")
  	}
  	d2 := time.Date(2026, time.August, 5, 0, 0, 0, 0, loc)
  	if got := FormatDateHuman(d2); got != "Wed, 05 Aug 2026" {
  		t.Fatalf("FormatDateHuman = %q, want %q (zero-padded day)", got, "Wed, 05 Aug 2026")
  	}
  }
  ```

  (Make `booking_test.go`'s import block: `import ( "testing"; "time" )`.)

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run TestFormatDateHuman 2>&1 | head
  ```

  Expected: `undefined: FormatDateHuman`.

- [ ] Implement (add `"time"` to `booking.go` imports):

  ```go
  // append to internal/reboks/booking.go

  // FormatDateHuman renders t as the REBOKS search date format "Mon, 25 Aug 2026".
  func FormatDateHuman(t time.Time) string {
  	return t.Format("Mon, 02 Jan 2006")
  }
  ```

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run TestFormatDateHuman -v 2>&1 | tail
  ```

  Expected: `--- PASS: TestFormatDateHuman`.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): FormatDateHuman port"
  ```

### Task 6: BuildSearchURL

**Files:**
- `internal/reboks/booking_test.go` (edit)
- `internal/reboks/booking.go` (edit)

**Interfaces:**
- Consumes: `config.Settings`, `model.ReboksIDs`
- Produces: `func BuildSearchURL(s config.Settings, ids model.ReboksIDs, fromHuman, toHuman, csrf string) string`

Ports `buildSearchUrl` (`booking.ts:58-74`). Query keys/order/values must match exactly: `csrf_test_name`, `group_filter_one` (= `s.GroupOne`... NOTE: TS uses `groupOneId`/`groupTwoId` numeric IDs, not the human names). **The contract passes `config.Settings`, but `Settings.GroupOne`/`GroupTwo` are human names.** The numeric `group_filter_one` is the constant `"94"` and `group_filter_two` is the resolved category ID — neither lives on `Settings`. To stay faithful to the TS query string while honoring the contract signature, hard-code `group_filter_one="94"` (the locked constant from spec §1/§3) and read `group_filter_two` from `s.GroupTwo` **only if it is numeric**, else emit it verbatim. Record this in deviations. The path constant is `/facilities/group_booking`.

Steps:

- [ ] Add the failing test (mirrors `booking.test.ts:27-48`):

  ```go
  // append to internal/reboks/booking_test.go
  import (
  	"net/url"
  	"strings"
  	"github.com/ShearesWeb/reboks-booking/internal/config"
  	"github.com/ShearesWeb/reboks-booking/internal/model"
  )

  func TestBuildSearchURL(t *testing.T) {
  	s := config.Settings{GroupTwo: "108"}
  	ids := model.ReboksIDs{ActivityID: "284", VenueID: "9", SubVenueID: "73"}
  	got := BuildSearchURL(s, ids, "Sat, 25 Jul 2026", "Sat, 25 Jul 2026", "abc123")
  	for _, want := range []string{
  		"csrf_test_name=abc123",
  		"group_filter_one=94",
  		"group_filter_two=108",
  		"group_activity_filter=284",
  		"group_venue_filter=9",
  		"group_subvenue_filter=73",
  		"search=Search",
  	} {
  		if !strings.Contains(got, want) {
  			t.Errorf("missing %q in %q", want, got)
  		}
  	}
  	if !strings.HasPrefix(got, "/facilities/group_booking?") {
  		t.Errorf("bad path prefix: %q", got)
  	}
  	// human dates must be URL-encoded into date_filter_from/to
  	if !strings.Contains(got, "date_filter_from="+url.QueryEscape("Sat, 25 Jul 2026")) {
  		t.Errorf("date_filter_from not encoded: %q", got)
  	}
  }
  ```

  (Merge these imports into the existing `booking_test.go` import block; final block: `"net/url"`, `"strings"`, `"testing"`, `"time"`, `config`, `model`.)

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run TestBuildSearchURL 2>&1 | head
  ```

  Expected: `undefined: BuildSearchURL`.

- [ ] Implement (add `"net/url"` and the `config`/`model` imports to `booking.go`):

  ```go
  // append to internal/reboks/booking.go (and add imports as noted)

  const groupBookingPath = "/facilities/group_booking"
  const groupExclusivePath = "/facilities/group_exclusive_booking"

  // groupOneID is the locked constant for "NUS Halls & Residential Colleges".
  const groupOneID = "94"

  // BuildSearchURL ports buildSearchUrl: an ordered query against group_booking.
  // group_filter_one is the locked constant 94; group_filter_two is the resolved
  // category id carried in s.GroupTwo.
  func BuildSearchURL(s config.Settings, ids model.ReboksIDs, fromHuman, toHuman, csrf string) string {
  	q := url.Values{}
  	q.Set("csrf_test_name", csrf)
  	q.Set("group_filter_one", groupOneID)
  	q.Set("group_filter_two", s.GroupTwo)
  	q.Set("group_activity_filter", ids.ActivityID)
  	q.Set("group_venue_filter", ids.VenueID)
  	q.Set("group_subvenue_filter", ids.SubVenueID)
  	q.Set("day_filter", "")
  	q.Set("date_filter_from", fromHuman)
  	q.Set("date_filter_to", toHuman)
  	q.Set("time_filter_from", "")
  	q.Set("time_filter_to", "")
  	q.Set("search", "Search")
  	return groupBookingPath + "?" + q.Encode()
  }
  ```

  Add to `booking.go` imports: `"net/url"`, `"github.com/ShearesWeb/reboks-booking/internal/config"`, `"github.com/ShearesWeb/reboks-booking/internal/model"`.

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run TestBuildSearchURL -v 2>&1 | tail
  ```

  Expected: `--- PASS: TestBuildSearchURL`.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): BuildSearchURL port"
  ```

### Task 7: ParseSearchResults

**Files:**
- `internal/reboks/booking_test.go` (edit)
- `internal/reboks/booking.go` (edit)

**Interfaces:**
- Consumes: `model.Slot`
- Produces: `func ParseSearchResults(html string) (slots []model.Slot, paramsToken string)`

Ports `parseSearchResults` (`booking.ts:86-113`). Row regex (global, exact): `<tr>\s*<td>(\d+)</td>\s*<td>([^<]+)</td>\s*<td>([^<]+)</td>\s*<td>([^<]+)</td>\s*<td>([^<]+)</td>\s*<td>([^<]+)</td>\s*</tr>`. Params regex: `id="params"[^>]*value="([^"]*)"`. Each captured field is trimmed. `RowNum` is parsed to int (the TS keeps it a string, but the Go `model.Slot.RowNum` is `int` per contract).

Steps:

- [ ] Add the failing test (HTML from `booking.test.ts:50-93`):

  ```go
  // append to internal/reboks/booking_test.go

  func TestParseSearchResults(t *testing.T) {
  	html := `
        <table id="table_exclusive">
          <thead><tr><th>No</th><th>Venue</th><th>Sub</th><th>Date</th><th>From</th><th>To</th></tr></thead>
          <tbody>
            <tr>
              <td>1</td>
              <td>Swimming Pool</td>
              <td>Lane 5</td>
              <td>2026-07-25</td>
              <td>9:00 am</td>
              <td>10:00 am</td>
            </tr>
            <tr>
              <td>2</td>
              <td>Swimming Pool</td>
              <td>Lane 5</td>
              <td>2026-07-25</td>
              <td>10:00 am</td>
              <td>11:00 am</td>
            </tr>
          </tbody>
        </table>
        <input id="params" name="params" value="732|284|9|2026-07-25|2026-07-25||5|73||" />
      `
  	slots, params := ParseSearchResults(html)
  	if len(slots) != 2 {
  		t.Fatalf("len(slots) = %d, want 2", len(slots))
  	}
  	if slots[0].RowNum != 1 || slots[0].SubVenue != "Lane 5" || slots[0].TimeFrom != "9:00 am" {
  		t.Fatalf("slots[0] = %+v", slots[0])
  	}
  	if slots[1].RowNum != 2 || slots[1].TimeTo != "11:00 am" {
  		t.Fatalf("slots[1] = %+v", slots[1])
  	}
  	if params != "732|284|9|2026-07-25|2026-07-25||5|73||" {
  		t.Fatalf("params = %q", params)
  	}
  }

  func TestParseSearchResultsEmpty(t *testing.T) {
  	slots, params := ParseSearchResults("<div>No facility found</div>")
  	if len(slots) != 0 {
  		t.Fatalf("len(slots) = %d, want 0", len(slots))
  	}
  	if params != "" {
  		t.Fatalf("params = %q, want empty", params)
  	}
  }
  ```

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run TestParseSearchResults 2>&1 | head
  ```

  Expected: `undefined: ParseSearchResults`.

- [ ] Implement (add `"strconv"` already imported; add `"strings"`):

  ```go
  // append to internal/reboks/booking.go

  var rowRe = regexp.MustCompile(`<tr>\s*<td>(\d+)</td>\s*<td>([^<]+)</td>\s*<td>([^<]+)</td>\s*<td>([^<]+)</td>\s*<td>([^<]+)</td>\s*<td>([^<]+)</td>\s*</tr>`)
  var paramsRe = regexp.MustCompile(`id="params"[^>]*value="([^"]*)"`)

  // ParseSearchResults ports parseSearchResults: extract result rows and the
  // hidden #params add-to-cart token. Fields are trimmed.
  func ParseSearchResults(html string) ([]model.Slot, string) {
  	var slots []model.Slot
  	for _, m := range rowRe.FindAllStringSubmatch(html, -1) {
  		n, _ := strconv.Atoi(strings.TrimSpace(m[1]))
  		slots = append(slots, model.Slot{
  			RowNum:   n,
  			Venue:    strings.TrimSpace(m[2]),
  			SubVenue: strings.TrimSpace(m[3]),
  			Date:     strings.TrimSpace(m[4]),
  			TimeFrom: strings.TrimSpace(m[5]),
  			TimeTo:   strings.TrimSpace(m[6]),
  		})
  	}
  	params := ""
  	if pm := paramsRe.FindStringSubmatch(html); pm != nil {
  		params = pm[1]
  	}
  	return slots, params
  }
  ```

  Add `"strings"` to `booking.go` imports.

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run TestParseSearchResults -v 2>&1 | tail
  ```

  Expected: `--- PASS: TestParseSearchResults`, `--- PASS: TestParseSearchResultsEmpty`.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): ParseSearchResults port (row + params regex)"
  ```

### Task 8: IsCaptchaPage + captcha image/form-csrf extractors

**Files:**
- `internal/reboks/booking_test.go` (edit)
- `internal/reboks/booking.go` (edit)

**Interfaces:**
- Consumes: nothing
- Produces: `func IsCaptchaPage(html string) bool`, `func ExtractCaptchaImageURL(html string) string`, `func ExtractCaptchaFormCSRF(html string) string`, `func FetchCaptchaImage(c *Client, pageHTML string) ([]byte, error)`

Ports `isCaptchaPage` (`booking.ts:115-117`): case-insensitive `Solving Captcha|captcha_setup|captcha_response`. `extractCaptchaImageUrl` (`booking.ts:173-176`): `src="([^"]*captcha_setup[^"]*)"`. `extractCaptchaFormCsrf` (`booking.ts:181-184`): the same csrf regex as the client; reused via the package-level `csrfRe`. `FetchCaptchaImage` resolves the **per-challenge** image URL parsed from the page HTML against the REBOKS origin and downloads the bytes via `GetFullURL` — the image is never a static path.

Steps:

- [ ] Add failing test (from `booking.test.ts:124-134`):

  ```go
  // append to internal/reboks/booking_test.go

  func TestIsCaptchaPage(t *testing.T) {
  	for _, h := range []string{
  		"<h1>Solving Captcha</h1>",
  		`<img src="x/captcha_setup?t=1">`,
  		`<input name="captcha_response">`,
  	} {
  		if !IsCaptchaPage(h) {
  			t.Errorf("IsCaptchaPage(%q) = false, want true", h)
  		}
  	}
  	if IsCaptchaPage(`<table id="table_exclusive"></table>`) {
  		t.Error("IsCaptchaPage(results) = true, want false")
  	}
  }

  func TestExtractCaptchaImageURL(t *testing.T) {
  	got := ExtractCaptchaImageURL(`<img src="/securimage/captcha_setup?abc=1">`)
  	if got != "/securimage/captcha_setup?abc=1" {
  		t.Fatalf("imageURL = %q", got)
  	}
  	if ExtractCaptchaImageURL(`<div>no image</div>`) != "" {
  		t.Fatal("imageURL should be empty when absent")
  	}
  }

  func TestExtractCaptchaFormCSRF(t *testing.T) {
  	got := ExtractCaptchaFormCSRF(`<input name="csrf_test_name" value="freshtok">`)
  	if got != "freshtok" {
  		t.Fatalf("formCSRF = %q", got)
  	}
  	if ExtractCaptchaFormCSRF("<div></div>") != "" {
  		t.Fatal("formCSRF should be empty when absent")
  	}
  }

  func TestFetchCaptchaImageDownloadsPerChallengeBytes(t *testing.T) {
  	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		w.Write([]byte("PNGBYTES"))
  	}))
  	defer srv.Close()
  	t.Setenv("REBOKS_BASE_URL", srv.URL)
  	c := newTestClient(t, srv)
  	b, err := FetchCaptchaImage(c, `<img src="/securimage/captcha_setup?x=1">`)
  	if err != nil {
  		t.Fatal(err)
  	}
  	if string(b) != "PNGBYTES" {
  		t.Fatalf("body = %q", b)
  	}
  	if _, err := FetchCaptchaImage(c, `<div>no image</div>`); err == nil {
  		t.Fatal("want error when page has no captcha image url")
  	}
  }
  ```

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestIsCaptchaPage|TestExtractCaptcha|TestFetchCaptchaImage' 2>&1 | head
  ```

  Expected: `undefined: IsCaptchaPage`.

- [ ] Implement (ensure `"fmt"` and `"net/url"` are in `booking.go`'s import block — add them if absent):

  ```go
  // append to internal/reboks/booking.go

  var captchaRe = regexp.MustCompile(`(?i)Solving Captcha|captcha_setup|captcha_response`)
  var captchaImgRe = regexp.MustCompile(`src="([^"]*captcha_setup[^"]*)"`)

  // IsCaptchaPage reports whether html is the securimage challenge page.
  func IsCaptchaPage(html string) bool {
  	return captchaRe.MatchString(html)
  }

  func ExtractCaptchaImageURL(html string) string {
  	m := captchaImgRe.FindStringSubmatch(html)
  	if m == nil {
  		return ""
  	}
  	return m[1]
  }

  func ExtractCaptchaFormCSRF(html string) string {
  	m := csrfRe.FindStringSubmatch(html)
  	if m == nil {
  		return ""
  	}
  	return m[1]
  }

  // FetchCaptchaImage extracts the per-challenge captcha image URL from the page
  // HTML, resolves it against the REBOKS origin, and downloads the bytes.
  func FetchCaptchaImage(c *Client, pageHTML string) ([]byte, error) {
  	ref := ExtractCaptchaImageURL(pageHTML)
  	if ref == "" {
  		return nil, fmt.Errorf("reboks: no captcha image url in page")
  	}
  	base, err := url.Parse(baseURL)
  	if err != nil {
  		return nil, err
  	}
  	rel, err := url.Parse(ref)
  	if err != nil {
  		return nil, err
  	}
  	abs := base.ResolveReference(rel).String()
  	return c.GetFullURL(abs)
  }
  ```

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestIsCaptchaPage|TestExtractCaptcha|TestFetchCaptchaImage' -v 2>&1 | tail
  ```

  Expected: 4 `--- PASS` lines.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): captcha detection + image/csrf extractors"
  ```

### Task 9: BuildParams (token construction) + BuildAddToCartURL

**Files:**
- `internal/reboks/booking_test.go` (edit)
- `internal/reboks/booking.go` (edit)

**Interfaces:**
- Consumes: `model.ReboksIDs`
- Produces: `func BuildParams(ids model.ReboksIDs, isoFrom, isoTo string) string`, `func BuildAddToCartURL(csrf, resultRows, params string) string`

`BuildParams` constructs the fallback token `732|{activityId}|{venueId}|{isoFrom}|{isoTo}||5|{subVenueId}||` (spec §7; constants `732` and `5`). This is the construction counterpart to the TS `swapParamsDate` (which only rewrites an existing token). `BuildAddToCartURL` ports `buildAddToCartUrl` (`booking.ts:76-84`): query `csrf_test_name`, `result`, `params`, `add_cart=Add to shopping cart`, against `/facilities/group_booking`.

Steps:

- [ ] Add failing test (token shape from spec §7; add-to-cart encoding from `booking.test.ts:95-104`):

  ```go
  // append to internal/reboks/booking_test.go

  func TestBuildParams(t *testing.T) {
  	ids := model.ReboksIDs{ActivityID: "284", VenueID: "9", SubVenueID: "73"}
  	got := BuildParams(ids, "2026-07-25", "2026-07-25")
  	want := "732|284|9|2026-07-25|2026-07-25||5|73||"
  	if got != want {
  		t.Fatalf("BuildParams = %q, want %q", got, want)
  	}
  }

  func TestBuildAddToCartURL(t *testing.T) {
  	got := BuildAddToCartURL("abc123", "1|2", "732|284|9|2026-07-25|2026-07-25||5|73||")
  	for _, want := range []string{
  		"csrf_test_name=abc123",
  		"add_cart=Add+to+shopping+cart",
  		"result=1%7C2",
  		"params=732%7C284%7C9",
  	} {
  		if !strings.Contains(got, want) {
  			t.Errorf("missing %q in %q", want, got)
  		}
  	}
  	if !strings.HasPrefix(got, "/facilities/group_booking?") {
  		t.Errorf("bad path: %q", got)
  	}
  }
  ```

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestBuildParams|TestBuildAddToCartURL' 2>&1 | head
  ```

  Expected: `undefined: BuildParams`.

- [ ] Implement:

  ```go
  // append to internal/reboks/booking.go

  // BuildParams constructs the add-to-cart params token from IDs and ISO dates.
  // Format: 732|{activityId}|{venueId}|{isoFrom}|{isoTo}||5|{subVenueId}|| (732,5 constant).
  func BuildParams(ids model.ReboksIDs, isoFrom, isoTo string) string {
  	return "732|" + ids.ActivityID + "|" + ids.VenueID + "|" + isoFrom + "|" + isoTo + "||5|" + ids.SubVenueID + "||"
  }

  // BuildAddToCartURL ports buildAddToCartUrl.
  func BuildAddToCartURL(csrf, resultRows, params string) string {
  	q := url.Values{}
  	q.Set("csrf_test_name", csrf)
  	q.Set("result", resultRows)
  	q.Set("params", params)
  	q.Set("add_cart", "Add to shopping cart")
  	return groupBookingPath + "?" + q.Encode()
  }
  ```

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestBuildParams|TestBuildAddToCartURL' -v 2>&1 | tail
  ```

  Expected: `--- PASS: TestBuildParams`, `--- PASS: TestBuildAddToCartURL`.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): BuildParams token + BuildAddToCartURL"
  ```

### Task 10: parseCart + GetCart

**Files:**
- `internal/reboks/cart_test.go` (create)
- `internal/reboks/cart.go` (create)

**Interfaces:**
- Consumes: `model.CartItem`, `func (c *Client) GetHTML(path string) (string, error)`
- Produces: `func parseCart(html string) []model.CartItem`, `func (c *Client) GetCart() ([]model.CartItem, error)`

Ports `parseCart` (`booking.ts:377-398`): regex `data-options='(\{[^']+\})'` (global), JSON-parse each, dedup key `subvenueName|bookingAt|timeFrom`, map fields `activityId->Activity`, `subvenueName->SubVenue`, `bookingAt->Date`, `timeFrom->TimeFrom`, `timeTo->TimeTo`; malformed JSON is skipped silently. `GetCart` ports `getCart` (`booking.ts:400-405`): `GetHTML("/cart")` then parse.

Steps:

- [ ] Write failing test (cart-row JSON shape from `booking.test.ts:189`):

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/reboks/cart_test.go
  package reboks

  import "testing"

  func TestParseCart(t *testing.T) {
  	html := `
      <a class="deleteFacility" data-id="2538244" data-booking-id="1659202" data-options='{"activityId":"Swimming","subvenueName":"Swimming Lane 5","bookingAt":"2026-07-26","timeFrom":"09:00:00","timeTo":"10:00:00"}'></a>
      <a class="deleteFacility" data-id="2538245" data-booking-id="1659203" data-options='{"activityId":"Swimming","subvenueName":"Swimming Lane 5","bookingAt":"2026-07-26","timeFrom":"10:00:00","timeTo":"11:00:00"}'></a>
      <a class="deleteFacility" data-id="2538245" data-booking-id="1659203" data-options='{"activityId":"Swimming","subvenueName":"Swimming Lane 5","bookingAt":"2026-07-26","timeFrom":"10:00:00","timeTo":"11:00:00"}'></a>
    `
  	items := parseCart(html)
  	if len(items) != 2 {
  		t.Fatalf("len(items) = %d, want 2 (third row is a dup)", len(items))
  	}
  	if items[0].Activity != "Swimming" || items[0].SubVenue != "Swimming Lane 5" ||
  		items[0].Date != "2026-07-26" || items[0].TimeFrom != "09:00:00" || items[0].TimeTo != "10:00:00" {
  		t.Fatalf("items[0] = %+v", items[0])
  	}
  	if items[1].TimeFrom != "10:00:00" {
  		t.Fatalf("items[1] = %+v", items[1])
  	}
  }

  func TestParseCartMalformedSkipped(t *testing.T) {
  	html := `<a data-options='{not valid json}'></a><a data-options='{"subvenueName":"X","bookingAt":"d","timeFrom":"t","timeTo":"u","activityId":"a"}'></a>`
  	items := parseCart(html)
  	if len(items) != 1 {
  		t.Fatalf("len(items) = %d, want 1 (malformed skipped)", len(items))
  	}
  }
  ```

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run TestParseCart 2>&1 | head
  ```

  Expected: `undefined: parseCart`.

- [ ] Implement:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/reboks/cart.go
  package reboks

  import (
  	"encoding/json"
  	"regexp"

  	"github.com/ShearesWeb/reboks-booking/internal/model"
  )

  var cartOptsRe = regexp.MustCompile(`data-options='(\{[^']+\})'`)

  type cartOpts struct {
  	ActivityID   string `json:"activityId"`
  	SubvenueName string `json:"subvenueName"`
  	BookingAt    string `json:"bookingAt"`
  	TimeFrom     string `json:"timeFrom"`
  	TimeTo       string `json:"timeTo"`
  }

  // parseCart ports parseCart: extract data-options JSON, dedup by
  // subvenueName|bookingAt|timeFrom, skip malformed JSON.
  func parseCart(html string) []model.CartItem {
  	var items []model.CartItem
  	seen := map[string]bool{}
  	for _, m := range cartOptsRe.FindAllStringSubmatch(html, -1) {
  		var o cartOpts
  		if err := json.Unmarshal([]byte(m[1]), &o); err != nil {
  			continue
  		}
  		key := o.SubvenueName + "|" + o.BookingAt + "|" + o.TimeFrom
  		if seen[key] {
  			continue
  		}
  		seen[key] = true
  		items = append(items, model.CartItem{
  			Activity: o.ActivityID,
  			SubVenue: o.SubvenueName,
  			Date:     o.BookingAt,
  			TimeFrom: o.TimeFrom,
  			TimeTo:   o.TimeTo,
  		})
  	}
  	return items
  }

  // GetCart ports getCart: GET /cart then parse.
  func (c *Client) GetCart() ([]model.CartItem, error) {
  	html, err := c.GetHTML("/cart")
  	if err != nil {
  		return nil, err
  	}
  	return parseCart(html), nil
  }
  ```

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run TestParseCart -v 2>&1 | tail
  ```

  Expected: `--- PASS: TestParseCart`, `--- PASS: TestParseCartMalformedSkipped`.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): parseCart + GetCart"
  ```

### Task 11: parseCartDeletions + ClearCart (CSRF re-fetch before each delete)

**Files:**
- `internal/reboks/cart_test.go` (edit)
- `internal/reboks/cart.go` (edit)

**Interfaces:**
- Consumes: `func (c *Client) GetHTML(path string) (string, error)`, `func (c *Client) CSRF() string`, `func (c *Client) post(path string, form url.Values) (*http.Response, []byte, error)`
- Produces: `type cartDeletion struct { itemID, bookingID string }`, `func parseCartDeletions(html string) []cartDeletion`, `func (c *Client) ClearCart() (int, error)`

Ports `parseCartDeletions` (`booking.ts:412-421`): regex `class="deleteFacility"\s+data-id="(\d+)"\s+data-booking-id="(\d+)"`. `clearCart` (`booking.ts:423-441`): loop (guard 500) — re-fetch `/cart` (refreshes csrf), parse, if none break, POST `/cart/ajax/deleteFacility` with `{csrf_test_name, booking_id, shopping_cart_item_id}`, break on non-ok, else inc. The **CSRF-present** assertion in the delete POST body is the key fixture test.

Steps:

- [ ] Add failing test. The deletion parse test mirrors `booking.test.ts:201-217`; the `ClearCart` test uses an `httptest.Server` that serves a 2-item cart, then an empty cart, and asserts each delete POST carries the freshly-scraped `csrf_test_name`:

  ```go
  // append to internal/reboks/cart_test.go
  import (
  	"net/http"
  	"net/http/httptest"
  	"sync/atomic"
  )

  func TestParseCartDeletions(t *testing.T) {
  	html := `
        <a class="deleteFacility" data-id="2538244" data-booking-id="1659202" data-options='{}'></a>
        <a class="deleteFacility" data-id="2538245" data-booking-id="1659203" data-options='{}'></a>
      `
  	dels := parseCartDeletions(html)
  	if len(dels) != 2 {
  		t.Fatalf("len(dels) = %d, want 2", len(dels))
  	}
  	if dels[0].itemID != "2538244" || dels[0].bookingID != "1659202" {
  		t.Fatalf("dels[0] = %+v", dels[0])
  	}
  	if dels[1].itemID != "2538245" {
  		t.Fatalf("dels[1] = %+v", dels[1])
  	}
  	if len(parseCartDeletions("<div>empty</div>")) != 0 {
  		t.Fatal("empty cart should yield no deletions")
  	}
  }

  func TestClearCartRefetchesCSRFEachDelete(t *testing.T) {
  	var gets int32
  	var deleteForms []string
  	mux := http.NewServeMux()
  	mux.HandleFunc("/cart", func(w http.ResponseWriter, r *http.Request) {
  		n := atomic.AddInt32(&gets, 1)
  		// Each /cart GET serves a FRESH csrf token; first GET has one item left,
  		// second GET empties the cart.
  		csrf := "csrf-" + string(rune('0'+n))
  		if n == 1 {
  			w.Write([]byte(`<input name="csrf_test_name" value="` + csrf + `">` +
  				`<a class="deleteFacility" data-id="11" data-booking-id="22" data-options='{}'></a>`))
  			return
  		}
  		w.Write([]byte(`<input name="csrf_test_name" value="` + csrf + `"><div>empty</div>`))
  	})
  	mux.HandleFunc("/cart/ajax/deleteFacility", func(w http.ResponseWriter, r *http.Request) {
  		r.ParseForm()
  		deleteForms = append(deleteForms, r.PostForm.Encode())
  		w.WriteHeader(200)
  	})
  	srv := httptest.NewServer(mux)
  	defer srv.Close()
  	c := newTestClient(t, srv)

  	n, err := c.ClearCart()
  	if err != nil {
  		t.Fatal(err)
  	}
  	if n != 1 {
  		t.Fatalf("deleted = %d, want 1", n)
  	}
  	if len(deleteForms) != 1 {
  		t.Fatalf("delete POSTs = %d, want 1", len(deleteForms))
  	}
  	f := deleteForms[0]
  	for _, want := range []string{"csrf_test_name=csrf-1", "booking_id=22", "shopping_cart_item_id=11"} {
  		if !strings_Contains(f, want) {
  			t.Errorf("delete form %q missing %q", f, want)
  		}
  	}
  }

  func strings_Contains(s, sub string) bool { return len(s) >= len(sub) && (func() bool {
  	for i := 0; i+len(sub) <= len(s); i++ {
  		if s[i:i+len(sub)] == sub {
  			return true
  		}
  	}
  	return false
  }()) }
  ```

  The `strings_Contains` helper avoids a duplicate `strings` import collision in this test file (the file already imports `net/http`, `net/http/httptest`, `sync/atomic` here); keep it.

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestParseCartDeletions|TestClearCart' 2>&1 | head
  ```

  Expected: `undefined: parseCartDeletions`.

- [ ] Implement (add `"net/url"` to `cart.go` imports):

  ```go
  // append to internal/reboks/cart.go

  var cartDelRe = regexp.MustCompile(`class="deleteFacility"\s+data-id="(\d+)"\s+data-booking-id="(\d+)"`)

  type cartDeletion struct {
  	itemID    string
  	bookingID string
  }

  func parseCartDeletions(html string) []cartDeletion {
  	var dels []cartDeletion
  	for _, m := range cartDelRe.FindAllStringSubmatch(html, -1) {
  		dels = append(dels, cartDeletion{itemID: m[1], bookingID: m[2]})
  	}
  	return dels
  }

  // ClearCart ports clearCart: re-fetch /cart (refreshes csrf) before EACH delete
  // POST; stop on empty cart, non-ok delete, or the 500-guard. Returns count.
  func (c *Client) ClearCart() (int, error) {
  	deleted := 0
  	for guard := 0; guard < 500; guard++ {
  		html, err := c.GetHTML("/cart")
  		if err != nil {
  			return deleted, err
  		}
  		dels := parseCartDeletions(html)
  		if len(dels) == 0 {
  			break
  		}
  		d := dels[0]
  		res, _, err := c.post("/cart/ajax/deleteFacility", url.Values{
  			"csrf_test_name":       {c.CSRF()},
  			"booking_id":           {d.bookingID},
  			"shopping_cart_item_id": {d.itemID},
  		})
  		if err != nil {
  			return deleted, err
  		}
  		if res.StatusCode < 200 || res.StatusCode >= 300 {
  			break
  		}
  		deleted++
  	}
  	return deleted, nil
  }
  ```

  Add `"net/url"` to `cart.go` imports.

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestParseCartDeletions|TestClearCart' -v 2>&1 | tail
  ```

  Expected: `--- PASS: TestParseCartDeletions`, `--- PASS: TestClearCartRefetchesCSRFEachDelete`.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): ClearCart with per-delete CSRF re-fetch"
  ```

### Task 12: AddToCart (3x retry) + Checkout (success detection)

**Files:**
- `internal/reboks/cart_test.go` (edit)
- `internal/reboks/cart.go` (edit)

**Interfaces:**
- Consumes: `func BuildAddToCartURL(csrf, resultRows, params string) string`, `func (c *Client) CSRF() string`, `func (c *Client) Get(path string) (bool, error)`, `func (c *Client) GetHTML(path string) (string, error)`, `func (c *Client) PostFollowRedirect(path string, form url.Values) (string, error)`
- Produces: `func (c *Client) AddToCart(resultRows, params string) (bool, error)`, `func (c *Client) Checkout(remark string) (success bool, err error)`

`AddToCart` ports `addToCart` (`booking.ts:360-367`) but with the spec §6 **3× retry**: build URL from current CSRF, `Get`, return ok; on non-ok or error retry up to 3 times. `Checkout` ports `checkout` (`booking.ts:443-456`): `GetHTML("/cart")` (refreshes csrf), `PostFollowRedirect("/cart", {csrf_test_name, remark, pay:"SUBMIT NOW"})`, success = finalURL contains `/cart/success`.

Steps:

- [ ] Add failing test:

  ```go
  // append to internal/reboks/cart_test.go

  func TestAddToCartRetriesThenSucceeds(t *testing.T) {
  	var calls int32
  	mux := http.NewServeMux()
  	mux.HandleFunc("/facilities/group_booking", func(w http.ResponseWriter, r *http.Request) {
  		// fail twice (500), succeed on the 3rd.
  		if atomic.AddInt32(&calls, 1) < 3 {
  			w.WriteHeader(500)
  			return
  		}
  		w.WriteHeader(200)
  	})
  	srv := httptest.NewServer(mux)
  	defer srv.Close()
  	c := newTestClient(t, srv)
  	c.csrf = "tok"
  	ok, err := c.AddToCart("1|2", "732|284|9|d|d||5|73||")
  	if err != nil {
  		t.Fatal(err)
  	}
  	if !ok {
  		t.Fatal("AddToCart returned false")
  	}
  	if atomic.LoadInt32(&calls) != 3 {
  		t.Fatalf("calls = %d, want 3", calls)
  	}
  }

  func TestAddToCartGivesUpAfter3(t *testing.T) {
  	var calls int32
  	mux := http.NewServeMux()
  	mux.HandleFunc("/facilities/group_booking", func(w http.ResponseWriter, r *http.Request) {
  		atomic.AddInt32(&calls, 1)
  		w.WriteHeader(500)
  	})
  	srv := httptest.NewServer(mux)
  	defer srv.Close()
  	c := newTestClient(t, srv)
  	c.csrf = "tok"
  	ok, _ := c.AddToCart("1", "p")
  	if ok {
  		t.Fatal("AddToCart should fail after 3 tries")
  	}
  	if atomic.LoadInt32(&calls) != 3 {
  		t.Fatalf("calls = %d, want 3", calls)
  	}
  }

  func TestCheckoutSuccessDetection(t *testing.T) {
  	mux := http.NewServeMux()
  	mux.HandleFunc("/cart", func(w http.ResponseWriter, r *http.Request) {
  		if r.Method == "POST" {
  			http.Redirect(w, r, "/cart/success", http.StatusSeeOther)
  			return
  		}
  		w.Write([]byte(`<input name="csrf_test_name" value="checkoutTok">`))
  	})
  	mux.HandleFunc("/cart/success", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
  	srv := httptest.NewServer(mux)
  	defer srv.Close()
  	c := newTestClient(t, srv)
  	ok, err := c.Checkout("ShearesHall")
  	if err != nil {
  		t.Fatal(err)
  	}
  	if !ok {
  		t.Fatal("Checkout success not detected")
  	}
  }

  func TestCheckoutFailureDetection(t *testing.T) {
  	mux := http.NewServeMux()
  	mux.HandleFunc("/cart", func(w http.ResponseWriter, r *http.Request) {
  		if r.Method == "POST" {
  			http.Redirect(w, r, "/cart?error=1", http.StatusSeeOther)
  			return
  		}
  		w.Write([]byte(`<input name="csrf_test_name" value="t">`))
  	})
  	srv := httptest.NewServer(mux)
  	defer srv.Close()
  	c := newTestClient(t, srv)
  	ok, err := c.Checkout("x")
  	if err != nil {
  		t.Fatal(err)
  	}
  	if ok {
  		t.Fatal("Checkout should report failure when final URL lacks /cart/success")
  	}
  }
  ```

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestAddToCart|TestCheckout' 2>&1 | head
  ```

  Expected: `undefined: c.AddToCart`.

- [ ] Implement (add `"net/url"` and `"strings"` to `cart.go` imports):

  ```go
  // append to internal/reboks/cart.go

  // AddToCart ports addToCart with the spec §6 3x retry: GET the add-to-cart URL
  // built from the current csrf; success = res.ok. Retries up to 3 attempts.
  func (c *Client) AddToCart(resultRows, params string) (bool, error) {
  	var lastErr error
  	for attempt := 0; attempt < 3; attempt++ {
  		path := BuildAddToCartURL(c.CSRF(), resultRows, params)
  		ok, err := c.Get(path)
  		if err != nil {
  			lastErr = err
  			continue
  		}
  		if ok {
  			return true, nil
  		}
  	}
  	return false, lastErr
  }

  // Checkout ports checkout: refresh csrf via GET /cart, POST /cart with
  // {csrf_test_name, remark, pay:"SUBMIT NOW"} following redirects; success =
  // final URL contains /cart/success.
  func (c *Client) Checkout(remark string) (bool, error) {
  	if _, err := c.GetHTML("/cart"); err != nil {
  		return false, err
  	}
  	final, err := c.PostFollowRedirect("/cart", url.Values{
  		"csrf_test_name": {c.CSRF()},
  		"remark":         {remark},
  		"pay":            {"SUBMIT NOW"},
  	})
  	if err != nil {
  		return false, err
  	}
  	return strings.Contains(final, "/cart/success"), nil
  }
  ```

  Add `"strings"` to `cart.go` imports (already has `"net/url"` from Task 11).

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestAddToCart|TestCheckout' -v 2>&1 | tail -20
  ```

  Expected: `--- PASS` for all 4 tests.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): AddToCart 3x retry + Checkout success detection"
  ```

### Task 13: SelectGroup + InitExclusiveSession

**Files:**
- `internal/reboks/flow_test.go` (create)
- `internal/reboks/flow.go` (create)

**Interfaces:**
- Consumes: `func (c *Client) GetHTML(path string) (string, error)`, `func (c *Client) PostHTML(path string, form url.Values) (string, error)`, `func (c *Client) CSRF() string`
- Produces: `func (c *Client) SelectGroup(sid string) error`, `func (c *Client) InitExclusiveSession() error`

`SelectGroup` (spec §3 step 2): GET `/profile/supplementary` (refreshes csrf), then POST `/profile/supplementary` with `{csrf_test_name, sid}`. `InitExclusiveSession` ports `initExclusiveSession` (`booking.ts:157-161`): GET `/facilities/group_exclusive_booking`.

Steps:

- [ ] Write failing test asserting the GET-then-POST verb sequence and that the POST carries the fresh csrf + sid:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/reboks/flow_test.go
  package reboks

  import (
  	"net/http"
  	"net/http/httptest"
  	"testing"
  )

  func TestSelectGroupGetThenPost(t *testing.T) {
  	var methods []string
  	var postForm string
  	mux := http.NewServeMux()
  	mux.HandleFunc("/profile/supplementary", func(w http.ResponseWriter, r *http.Request) {
  		methods = append(methods, r.Method)
  		if r.Method == "GET" {
  			w.Write([]byte(`<input name="csrf_test_name" value="grpTok">`))
  			return
  		}
  		r.ParseForm()
  		postForm = r.PostForm.Encode()
  		w.Write([]byte(`<div>ok</div>`))
  	})
  	srv := httptest.NewServer(mux)
  	defer srv.Close()
  	c := newTestClient(t, srv)
  	if err := c.SelectGroup("5456-104358"); err != nil {
  		t.Fatal(err)
  	}
  	if len(methods) != 2 || methods[0] != "GET" || methods[1] != "POST" {
  		t.Fatalf("methods = %v, want [GET POST]", methods)
  	}
  	for _, want := range []string{"csrf_test_name=grpTok", "sid=5456-104358"} {
  		if !containsSub(postForm, want) {
  			t.Errorf("post form %q missing %q", postForm, want)
  		}
  	}
  }

  func TestInitExclusiveSession(t *testing.T) {
  	var path string
  	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		path = r.URL.Path
  		w.Write([]byte("<html>exclusive</html>"))
  	}))
  	defer srv.Close()
  	c := newTestClient(t, srv)
  	if err := c.InitExclusiveSession(); err != nil {
  		t.Fatal(err)
  	}
  	want := "/nus_public_web/public/index.php/facilities/group_exclusive_booking"
  	if path != want {
  		t.Fatalf("path = %q, want %q", path, want)
  	}
  }

  func containsSub(s, sub string) bool {
  	for i := 0; i+len(sub) <= len(s); i++ {
  		if s[i:i+len(sub)] == sub {
  			return true
  		}
  	}
  	return false
  }
  ```

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestSelectGroup|TestInitExclusive' 2>&1 | head
  ```

  Expected: `undefined: c.SelectGroup`.

- [ ] Implement:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/reboks/flow.go
  package reboks

  import "net/url"

  const profileSupplementaryPath = "/profile/supplementary"

  // SelectGroup performs the group-selection POST. CodeIgniter rotates the csrf
  // after every POST, so GET the page first to scrape a fresh token, then POST it
  // with the group sid.
  func (c *Client) SelectGroup(sid string) error {
  	if _, err := c.GetHTML(profileSupplementaryPath); err != nil {
  		return err
  	}
  	_, err := c.PostHTML(profileSupplementaryPath, url.Values{
  		"csrf_test_name": {c.CSRF()},
  		"sid":            {sid},
  	})
  	return err
  }

  // InitExclusiveSession ports initExclusiveSession: GET the exclusive-booking page
  // (establishes the exclusive session + refreshes csrf).
  func (c *Client) InitExclusiveSession() error {
  	_, err := c.GetHTML(groupExclusivePath)
  	return err
  }
  ```

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run 'TestSelectGroup|TestInitExclusive' -v 2>&1 | tail
  ```

  Expected: `--- PASS: TestSelectGroupGetThenPost`, `--- PASS: TestInitExclusiveSession`.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): SelectGroup + InitExclusiveSession flow helpers"
  ```

### Task 14: The 4 catalog AJAX getters

**Files:**
- `internal/reboks/catalog_ajax_test.go` (create)
- `internal/reboks/catalog_ajax.go` (create)

**Interfaces:**
- Consumes: `func (c *Client) GetJSON(path string, out any) error`
- Produces: `func (c *Client) GetCategories(groupOneID string) ([]struct{ ID, Name string }, error)`, `func (c *Client) GetActivities(categoryID string) ([]struct{ ID, Name string }, error)`, `func (c *Client) GetVenues(activityID string) ([]struct{ ID, Name string }, error)`, `func (c *Client) GetSubVenues(venueID, activityID string) ([]struct{ ID, Name string }, error)`

Ports the 4 endpoints + JSON shapes from `filters.ts`/`catalog.ts`:
- categories: GET `/facilities/ajax/getGroupFilterLevelTwoByFilterOne/{groupOneID}` -> `{categories:[{category_id,category_name}]}`
- activities: GET `/facilities/ajax/getGroupActivityByFilterTwo/{categoryID}` -> `{activities:[{activity_id,name}]}`
- venues: GET `/ajax/getVenues/{activityID}` -> `{venues:[{venue_id,name}]}`
- subvenues: GET `/facilities/ajax/getSubvenueVenue/{venueID}/{activityID}` -> `{venues:[{venue_id,name}]}`

Names are trimmed (filters.ts/catalog.ts trim on use; we trim at the boundary). Each returns `[]struct{ ID, Name string }`.

Steps:

- [ ] Write failing test with one server that routes all four endpoints and asserts both the path and the mapped ID/Name:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/reboks/catalog_ajax_test.go
  package reboks

  import (
  	"net/http"
  	"net/http/httptest"
  	"strings"
  	"testing"
  )

  func TestCatalogAJAXGetters(t *testing.T) {
  	mux := http.NewServeMux()
  	const pfx = "/nus_public_web/public/index.php"
  	mux.HandleFunc(pfx+"/facilities/ajax/getGroupFilterLevelTwoByFilterOne/94", func(w http.ResponseWriter, r *http.Request) {
  		w.Write([]byte(`{"categories":[{"category_id":"108","category_name":" Other Sports Activity "}]}`))
  	})
  	mux.HandleFunc(pfx+"/facilities/ajax/getGroupActivityByFilterTwo/108", func(w http.ResponseWriter, r *http.Request) {
  		w.Write([]byte(`{"activities":[{"activity_id":"284","name":"Field No 1 (Halls/RCs) - After Hours (Start 9.30pm"}]}`))
  	})
  	mux.HandleFunc(pfx+"/ajax/getVenues/284", func(w http.ResponseWriter, r *http.Request) {
  		w.Write([]byte(`{"venues":[{"venue_id":"9","name":"Kent Ridge - Stadium"}],"max_date":"2026-08-30"}`))
  	})
  	mux.HandleFunc(pfx+"/facilities/ajax/getSubvenueVenue/9/284", func(w http.ResponseWriter, r *http.Request) {
  		w.Write([]byte(`{"venues":[{"venue_id":"73","name":"Stadium Field 1"}]}`))
  	})
  	srv := httptest.NewServer(mux)
  	defer srv.Close()
  	c := newTestClient(t, srv)

  	cats, err := c.GetCategories("94")
  	if err != nil || len(cats) != 1 || cats[0].ID != "108" || cats[0].Name != "Other Sports Activity" {
  		t.Fatalf("cats = %+v err=%v", cats, err)
  	}
  	acts, err := c.GetActivities("108")
  	if err != nil || len(acts) != 1 || acts[0].ID != "284" ||
  		acts[0].Name != "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm" {
  		t.Fatalf("acts = %+v err=%v", acts, err)
  	}
  	vens, err := c.GetVenues("284")
  	if err != nil || len(vens) != 1 || vens[0].ID != "9" || vens[0].Name != "Kent Ridge - Stadium" {
  		t.Fatalf("vens = %+v err=%v", vens, err)
  	}
  	subs, err := c.GetSubVenues("9", "284")
  	if err != nil || len(subs) != 1 || subs[0].ID != "73" || subs[0].Name != "Stadium Field 1" {
  		t.Fatalf("subs = %+v err=%v", subs, err)
  	}
  	_ = strings.TrimSpace // keep import if unused elsewhere
  }
  ```

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run TestCatalogAJAXGetters 2>&1 | head
  ```

  Expected: `undefined: c.GetCategories`.

- [ ] Implement:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/reboks/catalog_ajax.go
  package reboks

  import "strings"

  type idName = struct {
  	ID   string
  	Name string
  }

  // GetCategories: /facilities/ajax/getGroupFilterLevelTwoByFilterOne/{groupOneID}.
  func (c *Client) GetCategories(groupOneID string) ([]idName, error) {
  	var resp struct {
  		Categories []struct {
  			CategoryID   string `json:"category_id"`
  			CategoryName string `json:"category_name"`
  		} `json:"categories"`
  	}
  	if err := c.GetJSON("/facilities/ajax/getGroupFilterLevelTwoByFilterOne/"+groupOneID, &resp); err != nil {
  		return nil, err
  	}
  	out := make([]idName, 0, len(resp.Categories))
  	for _, x := range resp.Categories {
  		out = append(out, idName{ID: x.CategoryID, Name: strings.TrimSpace(x.CategoryName)})
  	}
  	return out, nil
  }

  // GetActivities: /facilities/ajax/getGroupActivityByFilterTwo/{categoryID}.
  func (c *Client) GetActivities(categoryID string) ([]idName, error) {
  	var resp struct {
  		Activities []struct {
  			ActivityID string `json:"activity_id"`
  			Name       string `json:"name"`
  		} `json:"activities"`
  	}
  	if err := c.GetJSON("/facilities/ajax/getGroupActivityByFilterTwo/"+categoryID, &resp); err != nil {
  		return nil, err
  	}
  	out := make([]idName, 0, len(resp.Activities))
  	for _, x := range resp.Activities {
  		out = append(out, idName{ID: x.ActivityID, Name: strings.TrimSpace(x.Name)})
  	}
  	return out, nil
  }

  // GetVenues: /ajax/getVenues/{activityID}.
  func (c *Client) GetVenues(activityID string) ([]idName, error) {
  	var resp struct {
  		Venues []struct {
  			VenueID string `json:"venue_id"`
  			Name    string `json:"name"`
  		} `json:"venues"`
  	}
  	if err := c.GetJSON("/ajax/getVenues/"+activityID, &resp); err != nil {
  		return nil, err
  	}
  	out := make([]idName, 0, len(resp.Venues))
  	for _, x := range resp.Venues {
  		out = append(out, idName{ID: x.VenueID, Name: strings.TrimSpace(x.Name)})
  	}
  	return out, nil
  }

  // GetSubVenues: /facilities/ajax/getSubvenueVenue/{venueID}/{activityID}.
  func (c *Client) GetSubVenues(venueID, activityID string) ([]idName, error) {
  	var resp struct {
  		Venues []struct {
  			VenueID string `json:"venue_id"`
  			Name    string `json:"name"`
  		} `json:"venues"`
  	}
  	if err := c.GetJSON("/facilities/ajax/getSubvenueVenue/"+venueID+"/"+activityID, &resp); err != nil {
  		return nil, err
  	}
  	out := make([]idName, 0, len(resp.Venues))
  	for _, x := range resp.Venues {
  		out = append(out, idName{ID: x.VenueID, Name: strings.TrimSpace(x.Name)})
  	}
  	return out, nil
  }
  ```

  Note: the contract types the returns as `[]struct{ ID, Name string }`. The `type idName = struct{ID, Name string}` is a **type alias** (with `=`), so `[]idName` is identical to `[]struct{ ID, Name string }` for callers — assignment-compatible, no deviation.

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ -run TestCatalogAJAXGetters -v 2>&1 | tail
  ```

  Expected: `--- PASS: TestCatalogAJAXGetters`.

- [ ] Run the whole reboks package to confirm no regressions:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/reboks/ 2>&1 | tail -5
  ```

  Expected: `ok  github.com/ShearesWeb/reboks-booking/internal/reboks`.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/reboks && git commit -m "feat(reboks): 4 catalog AJAX getters (categories/activities/venues/subvenues)"
  ```

### Task 15: notify — escapeHTML + extractReplyText (Telegram reply filter)

**Files:**
- `internal/notify/telegram_test.go` (create)
- `internal/notify/telegram.go` (create)

**Interfaces:**
- Consumes: nothing
- Produces: `func escapeHTML(s string) string`, `func extractReplyText(raw []byte, channelID, linkedChatID string, botID int64) string`

Ports `escapeHtml` (`telegram.ts:9-14`: `&`->`&amp;`, `<`->`&lt;`, `>`->`&gt;`) and `extractReplyText` (`telegram.ts:38-55`). Filter rules (verbatim): scan `message`/`edited_message`/`channel_post`/`edited_channel_post` newest-first; accept chat id ∈ {channelID, linkedChatID}; reject `is_automatic_forward==true`, `from.id==777000`, `sender_chat.id==channelID`, `from.id==botID`; return trimmed text. Do **not** filter on `is_bot`/sender_chat presence.

Steps:

- [ ] Write the failing test porting `telegram.test.ts` cases (configured-chat, other-chat, empty, trim, edited, anon-comment-in-group, auto-forward-ignored, service-777000-ignored, channel-echo-ignored, own-bot-ignored, no-linked-id bug, channel_post route):

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/notify/telegram_test.go
  package notify

  import "testing"

  func TestEscapeHTML(t *testing.T) {
  	if got := escapeHTML(`a & b < c > d`); got != "a &amp; b &lt; c &gt; d" {
  		t.Fatalf("escapeHTML = %q", got)
  	}
  }

  func TestExtractReplyText(t *testing.T) {
  	cases := []struct {
  		name         string
  		raw          string
  		channelID    string
  		linkedChatID string
  		botID        int64
  		want         string
  	}{
  		{
  			name:      "latest from configured chat",
  			raw:       `{"result":[{"update_id":1,"message":{"chat":{"id":555},"text":"ABCD"}},{"update_id":2,"message":{"chat":{"id":555},"text":"WXYZ"}}]}`,
  			channelID: "555", want: "WXYZ",
  		},
  		{
  			name:      "ignores other chats",
  			raw:       `{"result":[{"update_id":1,"message":{"chat":{"id":999},"text":"nope"}}]}`,
  			channelID: "555", want: "",
  		},
  		{
  			name:      "no updates",
  			raw:       `{"result":[]}`,
  			channelID: "555", want: "",
  		},
  		{
  			name:      "trims whitespace",
  			raw:       `{"result":[{"update_id":1,"message":{"chat":{"id":555},"text":"  AB12  "}}]}`,
  			channelID: "555", want: "AB12",
  		},
  		{
  			name:      "edited_message",
  			raw:       `{"result":[{"update_id":1,"edited_message":{"chat":{"id":555},"text":"ED99"}}]}`,
  			channelID: "555", want: "ED99",
  		},
  		{
  			name:         "anon comment in linked group",
  			raw:          `{"result":[{"update_id":199,"message":{"message_id":218,"from":{"id":777000},"sender_chat":{"id":-1002437243104,"type":"channel"},"chat":{"id":-1003810419798},"is_automatic_forward":true,"text":"forward"}},{"update_id":200,"message":{"from":{"id":1087968824,"is_bot":true},"sender_chat":{"id":-1003810419798},"chat":{"id":-1003810419798},"text":"ai2wL"}}]}`,
  			channelID:    "-1002437243104", linkedChatID: "-1003810419798", want: "ai2wL",
  		},
  		{
  			name:         "auto-forward ignored",
  			raw:          `{"result":[{"update_id":199,"message":{"from":{"id":777000},"sender_chat":{"id":-1002437243104},"chat":{"id":-1003810419798},"is_automatic_forward":true,"text":"forward"}}]}`,
  			channelID:    "-1002437243104", linkedChatID: "-1003810419798", want: "",
  		},
  		{
  			name:         "service 777000 ignored",
  			raw:          `{"result":[{"update_id":5,"message":{"chat":{"id":-1003810419798},"from":{"id":777000},"text":"service"}}]}`,
  			channelID:    "-1002437243104", linkedChatID: "-1003810419798", want: "",
  		},
  		{
  			name:         "channel echo ignored",
  			raw:          `{"result":[{"update_id":6,"message":{"chat":{"id":-1003810419798},"sender_chat":{"id":-1002437243104},"text":"echo"}}]}`,
  			channelID:    "-1002437243104", linkedChatID: "-1003810419798", want: "",
  		},
  		{
  			name:         "own bot ignored",
  			raw:          `{"result":[{"update_id":7,"message":{"chat":{"id":-1003810419798},"from":{"id":42},"text":"mine"}}]}`,
  			channelID:    "-1002437243104", linkedChatID: "-1003810419798", botID: 42, want: "",
  		},
  		{
  			name:      "no linkedChatId does not read group (original bug)",
  			raw:       `{"result":[{"update_id":200,"message":{"from":{"id":1087968824,"is_bot":true},"sender_chat":{"id":-1003810419798},"chat":{"id":-1003810419798},"text":"ai2wL"}}]}`,
  			channelID: "-1002437243104", want: "",
  		},
  		{
  			name:      "channel_post route",
  			raw:       `{"result":[{"update_id":9,"channel_post":{"chat":{"id":-1002437243104,"type":"channel"},"text":"Zx9Qa"}}]}`,
  			channelID: "-1002437243104", want: "Zx9Qa",
  		},
  	}
  	for _, c := range cases {
  		t.Run(c.name, func(t *testing.T) {
  			got := extractReplyText([]byte(c.raw), c.channelID, c.linkedChatID, c.botID)
  			if got != c.want {
  				t.Fatalf("extractReplyText = %q, want %q", got, c.want)
  			}
  		})
  	}
  }
  ```

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/notify/ 2>&1 | head
  ```

  Expected: `undefined: escapeHTML` / build failure.

- [ ] Implement. JSON ids arrive as numbers; compare as int64 stringified so `"555"` matches `555`:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/notify/telegram.go
  package notify

  import (
  	"encoding/json"
  	"strconv"
  	"strings"
  )

  const telegramServiceID int64 = 777000

  func escapeHTML(s string) string {
  	s = strings.ReplaceAll(s, "&", "&amp;")
  	s = strings.ReplaceAll(s, "<", "&lt;")
  	s = strings.ReplaceAll(s, ">", "&gt;")
  	return s
  }

  type tgID int64

  // UnmarshalJSON accepts a JSON number or numeric string id.
  func (id *tgID) UnmarshalJSON(b []byte) error {
  	s := strings.Trim(string(b), `"`)
  	if s == "" || s == "null" {
  		*id = 0
  		return nil
  	}
  	n, err := strconv.ParseInt(s, 10, 64)
  	if err != nil {
  		return err
  	}
  	*id = tgID(n)
  	return nil
  }

  type tgChat struct {
  	ID tgID `json:"id"`
  }
  type tgFrom struct {
  	ID tgID `json:"id"`
  }
  type tgMessage struct {
  	Chat               tgChat  `json:"chat"`
  	From               *tgFrom `json:"from"`
  	SenderChat         *tgChat `json:"sender_chat"`
  	IsAutomaticForward bool    `json:"is_automatic_forward"`
  	Text               *string `json:"text"`
  }
  type tgUpdate struct {
  	UpdateID         int64      `json:"update_id"`
  	Message          *tgMessage `json:"message"`
  	EditedMessage    *tgMessage `json:"edited_message"`
  	ChannelPost      *tgMessage `json:"channel_post"`
  	EditedChannelPost *tgMessage `json:"edited_channel_post"`
  }
  type tgUpdates struct {
  	Result []tgUpdate `json:"result"`
  }

  // extractReplyText ports extractReplyText: scan 4 update kinds newest-first,
  // accept channelID + linkedChatID, reject auto-forward / service 777000 /
  // channel-echo / own-bot. Returns trimmed text or "".
  func extractReplyText(raw []byte, channelID, linkedChatID string, botID int64) string {
  	var u tgUpdates
  	if err := json.Unmarshal(raw, &u); err != nil {
  		return ""
  	}
  	accept := map[string]bool{channelID: true}
  	if linkedChatID != "" {
  		accept[linkedChatID] = true
  	}
  	for i := len(u.Result) - 1; i >= 0; i-- {
  		up := u.Result[i]
  		msg := up.Message
  		if msg == nil {
  			msg = up.EditedMessage
  		}
  		if msg == nil {
  			msg = up.ChannelPost
  		}
  		if msg == nil {
  			msg = up.EditedChannelPost
  		}
  		if msg == nil || msg.Text == nil {
  			continue
  		}
  		if !accept[strconv.FormatInt(int64(msg.Chat.ID), 10)] {
  			continue
  		}
  		if msg.IsAutomaticForward {
  			continue
  		}
  		if msg.From != nil && int64(msg.From.ID) == telegramServiceID {
  			continue
  		}
  		if msg.SenderChat != nil && strconv.FormatInt(int64(msg.SenderChat.ID), 10) == channelID {
  			continue
  		}
  		if botID != 0 && msg.From != nil && int64(msg.From.ID) == botID {
  			continue
  		}
  		return strings.TrimSpace(*msg.Text)
  	}
  	return ""
  }
  ```

- [ ] Run — must pass (all 12 subtests):

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/notify/ -run 'TestEscapeHTML|TestExtractReplyText' -v 2>&1 | tail -30
  ```

  Expected: 12 `--- PASS` subtests under `TestExtractReplyText` plus `TestEscapeHTML`.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/notify && git commit -m "feat(notify): escapeHTML + extractReplyText reply filter port"
  ```

### Task 16: notify — Telegram struct (SendMessage / SendPhoto / AwaitReply)

**Files:**
- `internal/notify/telegram_send_test.go` (create)
- `internal/notify/telegram.go` (edit)

**Interfaces:**
- Consumes: `func escapeHTML(s string) string`, `func extractReplyText(raw []byte, channelID, linkedChatID string, botID int64) string`
- Produces: `func NewTelegram(token, chatID, linkedChatID string) *Telegram`, `func (t *Telegram) SendMessage(text string) error`, `func (t *Telegram) SendPhoto(png []byte, caption string) error`, `func (t *Telegram) AwaitReply(ctx context.Context, timeout time.Duration) (string, error)`

`SendMessage` ports `send` (`telegram.ts:70-91`): POST `sendMessage` JSON `{chat_id, text, parse_mode:"HTML", disable_web_page_preview:true}`. `SendPhoto` ports `sendPhoto` (`telegram.ts:93-109`): multipart `chat_id`, `caption`, `photo` (`captcha.png`). `AwaitReply` ports `awaitReply` (`telegram.ts:152-181`): resolve context (getMe -> botID; getChat -> linkedChatId if unset), seed offset to skip backlog, long-poll `getUpdates?timeout=20&offset=` until a reply or deadline/ctx. The Telegram API base is overridable (`t.base`) so the test points it at an `httptest.Server`.

Steps:

- [ ] Write the failing test. It stands up a fake Telegram API and asserts: `SendMessage` posts the right JSON; `SendPhoto` posts multipart with the photo bytes; `AwaitReply` returns the human reply from `getUpdates`:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/notify/telegram_send_test.go
  package notify

  import (
  	"context"
  	"encoding/json"
  	"io"
  	"net/http"
  	"net/http/httptest"
  	"strings"
  	"testing"
  	"time"
  )

  func newTestTelegram(t *testing.T, h http.HandlerFunc) (*Telegram, *httptest.Server) {
  	t.Helper()
  	srv := httptest.NewServer(h)
  	tg := NewTelegram("TESTTOKEN", "555", "")
  	tg.base = srv.URL
  	tg.httpc = srv.Client()
  	return tg, srv
  }

  func TestSendMessage(t *testing.T) {
  	var body map[string]any
  	tg, srv := newTestTelegram(t, func(w http.ResponseWriter, r *http.Request) {
  		if !strings.HasSuffix(r.URL.Path, "/sendMessage") {
  			t.Errorf("path = %q", r.URL.Path)
  		}
  		b, _ := io.ReadAll(r.Body)
  		json.Unmarshal(b, &body)
  		w.Write([]byte(`{"ok":true}`))
  	})
  	defer srv.Close()
  	if err := tg.SendMessage("hi"); err != nil {
  		t.Fatal(err)
  	}
  	if body["chat_id"] != "555" || body["text"] != "hi" || body["parse_mode"] != "HTML" {
  		t.Fatalf("body = %+v", body)
  	}
  	if body["disable_web_page_preview"] != true {
  		t.Fatalf("disable_web_page_preview = %v", body["disable_web_page_preview"])
  	}
  }

  func TestSendPhoto(t *testing.T) {
  	var gotPhoto []byte
  	var gotCaption string
  	tg, srv := newTestTelegram(t, func(w http.ResponseWriter, r *http.Request) {
  		if !strings.HasSuffix(r.URL.Path, "/sendPhoto") {
  			t.Errorf("path = %q", r.URL.Path)
  		}
  		r.ParseMultipartForm(10 << 20)
  		gotCaption = r.FormValue("caption")
  		f, _, err := r.FormFile("photo")
  		if err != nil {
  			t.Fatalf("photo file: %v", err)
  		}
  		gotPhoto, _ = io.ReadAll(f)
  		w.Write([]byte(`{"ok":true}`))
  	})
  	defer srv.Close()
  	if err := tg.SendPhoto([]byte("PNGBYTES"), "captcha"); err != nil {
  		t.Fatal(err)
  	}
  	if string(gotPhoto) != "PNGBYTES" || gotCaption != "captcha" {
  		t.Fatalf("photo=%q caption=%q", gotPhoto, gotCaption)
  	}
  }

  func TestAwaitReplyReturnsHumanReply(t *testing.T) {
  	var pollCount int
  	tg, srv := newTestTelegram(t, func(w http.ResponseWriter, r *http.Request) {
  		switch {
  		case strings.HasSuffix(r.URL.Path, "/getMe"):
  			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
  		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
  			pollCount++
  			// First call is the backlog seed (no offset) -> return nothing.
  			if r.URL.Query().Get("offset") == "" {
  				w.Write([]byte(`{"result":[]}`))
  				return
  			}
  			w.Write([]byte(`{"result":[{"update_id":11,"message":{"chat":{"id":555},"text":"GG88"}}]}`))
  		default:
  			w.Write([]byte(`{"ok":true}`))
  		}
  	})
  	defer srv.Close()
  	got, err := tg.AwaitReply(context.Background(), 5*time.Second)
  	if err != nil {
  		t.Fatal(err)
  	}
  	if got != "GG88" {
  		t.Fatalf("AwaitReply = %q, want GG88", got)
  	}
  }

  func TestAwaitReplyTimeout(t *testing.T) {
  	tg, srv := newTestTelegram(t, func(w http.ResponseWriter, r *http.Request) {
  		if strings.HasSuffix(r.URL.Path, "/getMe") {
  			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
  			return
  		}
  		w.Write([]byte(`{"result":[]}`))
  	})
  	defer srv.Close()
  	_, err := tg.AwaitReply(context.Background(), 300*time.Millisecond)
  	if err == nil {
  		t.Fatal("expected timeout error")
  	}
  }
  ```

- [ ] Run — must fail:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/notify/ -run 'TestSendMessage|TestSendPhoto|TestAwaitReply' 2>&1 | head
  ```

  Expected: `undefined: NewTelegram` / `tg.base undefined`.

- [ ] Implement. Append the struct + methods to `telegram.go` and extend its import block to `context`, `bytes`, `mime/multipart`, `net/http`, `time` (alongside existing `encoding/json`, `strconv`, `strings`):

  ```go
  // append to internal/notify/telegram.go

  // Telegram is the bot client + reply context. base/httpc are overridable for tests.
  type Telegram struct {
  	token        string
  	chatID       string
  	linkedChatID string
  	botID        int64
  	base         string
  	httpc        *http.Client
  	ctxResolved  bool
  	mu           sync.Mutex
  }

  // NewTelegram builds a Telegram client. linkedChatID may be "" (resolved lazily).
  func NewTelegram(token, chatID, linkedChatID string) *Telegram {
  	return &Telegram{
  		token:        token,
  		chatID:       chatID,
  		linkedChatID: linkedChatID,
  		base:         "https://api.telegram.org",
  		httpc:        &http.Client{},
  	}
  }

  func (t *Telegram) api(method string) string {
  	return t.base + "/bot" + t.token + "/" + method
  }

  // SendMessage ports send: HTML message with preview disabled.
  func (t *Telegram) SendMessage(text string) error {
  	payload, _ := json.Marshal(map[string]any{
  		"chat_id":                  t.chatID,
  		"text":                     text,
  		"parse_mode":               "HTML",
  		"disable_web_page_preview": true,
  	})
  	req, err := http.NewRequest(http.MethodPost, t.api("sendMessage"), bytes.NewReader(payload))
  	if err != nil {
  		return err
  	}
  	req.Header.Set("Content-Type", "application/json")
  	res, err := t.httpc.Do(req)
  	if err != nil {
  		return err
  	}
  	defer res.Body.Close()
  	io.Copy(io.Discard, res.Body)
  	if res.StatusCode < 200 || res.StatusCode >= 300 {
  		return fmt.Errorf("telegram sendMessage: status %d", res.StatusCode)
  	}
  	return nil
  }

  // SendPhoto ports sendPhoto: multipart chat_id/caption/photo(captcha.png).
  func (t *Telegram) SendPhoto(png []byte, caption string) error {
  	var buf bytes.Buffer
  	mw := multipart.NewWriter(&buf)
  	mw.WriteField("chat_id", t.chatID)
  	mw.WriteField("caption", caption)
  	fw, err := mw.CreateFormFile("photo", "captcha.png")
  	if err != nil {
  		return err
  	}
  	fw.Write(png)
  	mw.Close()
  	req, err := http.NewRequest(http.MethodPost, t.api("sendPhoto"), &buf)
  	if err != nil {
  		return err
  	}
  	req.Header.Set("Content-Type", mw.FormDataContentType())
  	res, err := t.httpc.Do(req)
  	if err != nil {
  		return err
  	}
  	defer res.Body.Close()
  	io.Copy(io.Discard, res.Body)
  	if res.StatusCode < 200 || res.StatusCode >= 300 {
  		return fmt.Errorf("telegram sendPhoto: status %d", res.StatusCode)
  	}
  	return nil
  }

  func (t *Telegram) getJSON(rawurl string) ([]byte, error) {
  	res, err := t.httpc.Get(rawurl)
  	if err != nil {
  		return nil, err
  	}
  	defer res.Body.Close()
  	return io.ReadAll(res.Body)
  }

  // resolveContext ports resolveContext: getMe -> botID; getChat -> linkedChatId.
  func (t *Telegram) resolveContext() {
  	t.mu.Lock()
  	defer t.mu.Unlock()
  	if t.ctxResolved {
  		return
  	}
  	t.ctxResolved = true
  	if b, err := t.getJSON(t.api("getMe")); err == nil {
  		var me struct {
  			OK     bool `json:"ok"`
  			Result struct {
  				ID int64 `json:"id"`
  			} `json:"result"`
  		}
  		if json.Unmarshal(b, &me) == nil && me.OK {
  			t.botID = me.Result.ID
  		}
  	}
  	if t.linkedChatID == "" {
  		if b, err := t.getJSON(t.api("getChat") + "?chat_id=" + t.chatID); err == nil {
  			var chat struct {
  				OK     bool `json:"ok"`
  				Result struct {
  					LinkedChatID *int64 `json:"linked_chat_id"`
  				} `json:"result"`
  			}
  			if json.Unmarshal(b, &chat) == nil && chat.OK && chat.Result.LinkedChatID != nil {
  				t.linkedChatID = strconv.FormatInt(*chat.Result.LinkedChatID, 10)
  			}
  		}
  	}
  }

  type tgSeed struct {
  	Result []struct {
  		UpdateID int64 `json:"update_id"`
  	} `json:"result"`
  }

  // AwaitReply ports awaitReply: seed offset past the backlog, then long-poll
  // getUpdates until a captcha reply, the deadline, or ctx cancellation.
  func (t *Telegram) AwaitReply(ctx context.Context, timeout time.Duration) (string, error) {
  	t.resolveContext()
  	deadline := time.Now().Add(timeout)
  	var offset int64
  	if b, err := t.getJSON(t.api("getUpdates")); err == nil {
  		var seed tgSeed
  		if json.Unmarshal(b, &seed) == nil && len(seed.Result) > 0 {
  			offset = seed.Result[len(seed.Result)-1].UpdateID + 1
  		}
  	}
  	for time.Now().Before(deadline) {
  		select {
  		case <-ctx.Done():
  			return "", ctx.Err()
  		default:
  		}
  		b, err := t.getJSON(t.api("getUpdates") + "?timeout=20&offset=" + strconv.FormatInt(offset, 10))
  		if err != nil {
  			select {
  			case <-ctx.Done():
  				return "", ctx.Err()
  			case <-time.After(time.Second):
  			}
  			continue
  		}
  		if text := extractReplyText(b, t.chatID, t.linkedChatID, t.botID); text != "" {
  			return text, nil
  		}
  		var ups tgSeed
  		if json.Unmarshal(b, &ups) == nil && len(ups.Result) > 0 {
  			offset = ups.Result[len(ups.Result)-1].UpdateID + 1
  		} else {
  			select {
  			case <-ctx.Done():
  				return "", ctx.Err()
  			case <-time.After(500 * time.Millisecond):
  			}
  		}
  	}
  	return "", fmt.Errorf("no captcha code received from Telegram within timeout")
  }
  ```

  Update the `telegram.go` import block to:

  ```go
  import (
  	"bytes"
  	"context"
  	"encoding/json"
  	"fmt"
  	"io"
  	"mime/multipart"
  	"net/http"
  	"strconv"
  	"strings"
  	"sync"
  	"time"
  )
  ```

- [ ] Run — must pass:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/notify/ -run 'TestSendMessage|TestSendPhoto|TestAwaitReply' -v 2>&1 | tail -20
  ```

  Expected: `--- PASS` for SendMessage, SendPhoto, AwaitReplyReturnsHumanReply, AwaitReplyTimeout.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/notify && git commit -m "feat(notify): Telegram SendMessage/SendPhoto/AwaitReply"
  ```

### Task 17: notify — singleflight CaptchaSolver + concurrency test (exactly ONE photo)

**Files:**
- `internal/notify/solver_test.go` (create)
- `internal/notify/solver.go` (create)

**Interfaces:**
- Consumes: `func (t *Telegram) SendPhoto(png []byte, caption string) error`, `func (t *Telegram) SendMessage(text string) error`, `func (t *Telegram) AwaitReply(ctx context.Context, timeout time.Duration) (string, error)`, `func escapeHTML(s string) string`
- Produces: `type CaptchaSolver interface { Solve(ctx context.Context) (string, error); Invalidate(code string); Confirm(code string) }`, `func NewCaptchaSolver(t *Telegram, fetchImage func() ([]byte, error)) CaptchaSolver`

Ports `createCaptchaSolver` (`booking.ts:236-318`) using `golang.org/x/sync/singleflight` for the in-flight join, a cached solved code reused by every later `Solve`, and sha256 image dedup (never re-send a byte-identical image). `Invalidate(code)` drops the cached code + image hash + sends the rejected echo (once, only if it was the human code). `Confirm(code)` sends the accepted echo (once). The captcha-assist messaging strings are ported verbatim: `📥 Got captcha code "<code>X</code>" — submitting…`, `❌ Captcha code "<code>X</code>" was rejected — please reply with a new one.`, `✅ Captcha accepted — "<code>X</code>" worked.`.

**Captcha reply timeout:** `CAPTCHA_REPLY_TIMEOUT_MS = 120000` -> `captchaReplyTimeout = 120 * time.Second` (from `booking.ts:187`).

To make the solver testable without a live Telegram, `NewCaptchaSolver` takes the concrete `*Telegram`; the **test injects a fake** by defining `*Telegram` with `base`/`httpc` pointed at a counting `httptest.Server`. The singleflight + cache logic is what the concurrency test exercises: under N concurrent `Solve` calls, exactly ONE `sendPhoto` HTTP call and ONE `getUpdates`-derived reply happen.

Steps:

- [ ] Write the failing concurrency test. A fake Telegram server counts `sendPhoto` calls and always returns the same reply; 50 goroutines call `Solve` simultaneously and must all get the same code while `sendPhoto` is hit exactly once:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/notify/solver_test.go
  package notify

  import (
  	"context"
  	"net/http"
  	"net/http/httptest"
  	"strings"
  	"sync"
  	"sync/atomic"
  	"testing"
  )

  func TestCaptchaSolverSingleFlightOnePhoto(t *testing.T) {
  	var photoCalls int32
  	mux := http.NewServeMux()
  	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
  		switch {
  		case strings.HasSuffix(r.URL.Path, "/sendPhoto"):
  			atomic.AddInt32(&photoCalls, 1)
  			w.Write([]byte(`{"ok":true}`))
  		case strings.HasSuffix(r.URL.Path, "/getMe"):
  			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
  		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
  			if r.URL.Query().Get("offset") == "" {
  				w.Write([]byte(`{"result":[]}`))
  				return
  			}
  			w.Write([]byte(`{"result":[{"update_id":7,"message":{"chat":{"id":555},"text":"ZX42"}}]}`))
  		default:
  			w.Write([]byte(`{"ok":true}`))
  		}
  	})
  	srv := httptest.NewServer(mux)
  	defer srv.Close()

  	tg := NewTelegram("T", "555", "")
  	tg.base = srv.URL
  	tg.httpc = srv.Client()

  	var fetchCalls int32
  	fetch := func() ([]byte, error) {
  		atomic.AddInt32(&fetchCalls, 1)
  		return []byte("SAME-IMAGE-BYTES"), nil
  	}
  	solver := NewCaptchaSolver(tg, fetch)

  	const N = 50
  	var wg sync.WaitGroup
  	results := make([]string, N)
  	errs := make([]error, N)
  	wg.Add(N)
  	for i := 0; i < N; i++ {
  		go func(i int) {
  			defer wg.Done()
  			results[i], errs[i] = solver.Solve(context.Background())
  		}(i)
  	}
  	wg.Wait()

  	for i := 0; i < N; i++ {
  		if errs[i] != nil {
  			t.Fatalf("Solve[%d] err: %v", i, errs[i])
  		}
  		if results[i] != "ZX42" {
  			t.Fatalf("Solve[%d] = %q, want ZX42", i, results[i])
  		}
  	}
  	if got := atomic.LoadInt32(&photoCalls); got != 1 {
  		t.Fatalf("sendPhoto called %d times, want exactly 1", got)
  	}
  }

  func TestCaptchaSolverCachesAcrossCalls(t *testing.T) {
  	var photoCalls int32
  	mux := http.NewServeMux()
  	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
  		switch {
  		case strings.HasSuffix(r.URL.Path, "/sendPhoto"):
  			atomic.AddInt32(&photoCalls, 1)
  			w.Write([]byte(`{"ok":true}`))
  		case strings.HasSuffix(r.URL.Path, "/getMe"):
  			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
  		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
  			if r.URL.Query().Get("offset") == "" {
  				w.Write([]byte(`{"result":[]}`))
  				return
  			}
  			w.Write([]byte(`{"result":[{"update_id":7,"message":{"chat":{"id":555},"text":"CC11"}}]}`))
  		default:
  			w.Write([]byte(`{"ok":true}`))
  		}
  	})
  	srv := httptest.NewServer(mux)
  	defer srv.Close()
  	tg := NewTelegram("T", "555", "")
  	tg.base = srv.URL
  	tg.httpc = srv.Client()
  	solver := NewCaptchaSolver(tg, func() ([]byte, error) { return []byte("IMG"), nil })

  	a, err := solver.Solve(context.Background())
  	if err != nil || a != "CC11" {
  		t.Fatalf("first solve = %q err=%v", a, err)
  	}
  	b, err := solver.Solve(context.Background())
  	if err != nil || b != "CC11" {
  		t.Fatalf("second solve = %q err=%v", b, err)
  	}
  	if got := atomic.LoadInt32(&photoCalls); got != 1 {
  		t.Fatalf("sendPhoto called %d times across 2 solves, want 1 (cached)", got)
  	}
  	// After invalidate, the next solve re-arms and sends a fresh photo.
  	solver.Invalidate("CC11")
  	c, err := solver.Solve(context.Background())
  	if err != nil || c != "CC11" {
  		t.Fatalf("third solve = %q err=%v", c, err)
  	}
  	if got := atomic.LoadInt32(&photoCalls); got != 2 {
  		t.Fatalf("sendPhoto called %d times after invalidate, want 2", got)
  	}
  }
  ```

- [ ] Run — must fail (also pulls the dep). First wire the dep:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go get golang.org/x/sync/singleflight@latest 2>&1 | tail -2
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/notify/ -run TestCaptchaSolver 2>&1 | head
  ```

  Expected: `undefined: NewCaptchaSolver`.

- [ ] Implement. The sha256 dedup guards the photo; `singleflight.Group` collapses concurrent first-solves; `solved` caches the code for every later caller:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/notify/solver.go
  package notify

  import (
  	"context"
  	"crypto/sha256"
  	"encoding/hex"
  	"fmt"
  	"sync"
  	"time"

  	"golang.org/x/sync/singleflight"
  )

  const captchaReplyTimeout = 120 * time.Second

  // CaptchaSolver is a sticky single-flight gate over one Telegram round-trip.
  type CaptchaSolver interface {
  	// Solve returns the captcha code. Concurrent callers join the SAME in-flight
  	// solve (one photo, one reply); once solved, the code is cached and handed to
  	// every later caller until Invalidate drops it.
  	Solve(ctx context.Context) (string, error)
  	// Invalidate reports that code was rejected: drop the cached code + image hash
  	// so the next Solve re-arms; echo the rejection to the human (once).
  	Invalidate(code string)
  	// Confirm reports that code cleared the captcha: echo acceptance (once).
  	Confirm(code string)
  }

  type captchaSolver struct {
  	tg         *Telegram
  	fetchImage func() ([]byte, error)
  	sf         singleflight.Group

  	mu            sync.Mutex
  	solved        string
  	lastImageHash string
  	humanCode     string
  }

  // NewCaptchaSolver builds the shared solver. fetchImage returns the current
  // captcha PNG bytes (caller fetches from the live page via the reboks client).
  func NewCaptchaSolver(t *Telegram, fetchImage func() ([]byte, error)) CaptchaSolver {
  	return &captchaSolver{tg: t, fetchImage: fetchImage}
  }

  func (s *captchaSolver) Solve(ctx context.Context) (string, error) {
  	s.mu.Lock()
  	if s.solved != "" {
  		code := s.solved
  		s.mu.Unlock()
  		return code, nil
  	}
  	s.mu.Unlock()

  	v, err, _ := s.sf.Do("captcha", func() (any, error) {
  		// Double-check inside the flight: a prior flight may have just solved it.
  		s.mu.Lock()
  		if s.solved != "" {
  			code := s.solved
  			s.mu.Unlock()
  			return code, nil
  		}
  		s.mu.Unlock()
  		return s.run(ctx)
  	})
  	if err != nil {
  		return "", err
  	}
  	return v.(string), nil
  }

  func (s *captchaSolver) run(ctx context.Context) (string, error) {
  	img, err := s.fetchImage()
  	if err != nil {
  		return "", err
  	}
  	sum := sha256.Sum256(img)
  	hash := hex.EncodeToString(sum[:])

  	s.mu.Lock()
  	send := hash != s.lastImageHash
  	if send {
  		s.lastImageHash = hash
  	}
  	s.mu.Unlock()

  	if send {
  		if err := s.tg.SendPhoto(img, "REBOKS captcha — reply with the code"); err != nil {
  			return "", err
  		}
  	}
  	code, err := s.tg.AwaitReply(ctx, captchaReplyTimeout)
  	if err != nil {
  		return "", err
  	}
  	if code == "" {
  		return "", fmt.Errorf("no captcha code received from Telegram within timeout")
  	}
  	s.mu.Lock()
  	s.solved = code
  	s.humanCode = code
  	s.mu.Unlock()
  	// Acknowledge so the human can spot a mistyped code.
  	_ = s.tg.SendMessage(`📥 Got captcha code "<code>` + escapeHTML(code) + `</code>" — submitting…`)
  	return code, nil
  }

  func (s *captchaSolver) Invalidate(code string) {
  	s.mu.Lock()
  	if s.solved == code {
  		s.solved = ""
  		s.lastImageHash = ""
  	}
  	notify := s.humanCode == code
  	if notify {
  		s.humanCode = ""
  	}
  	s.mu.Unlock()
  	if notify {
  		_ = s.tg.SendMessage(`❌ Captcha code "<code>` + escapeHTML(code) + `</code>" was rejected — please reply with a new one.`)
  	}
  }

  func (s *captchaSolver) Confirm(code string) {
  	s.mu.Lock()
  	notify := s.humanCode == code
  	if notify {
  		s.humanCode = ""
  	}
  	s.mu.Unlock()
  	if notify {
  		_ = s.tg.SendMessage(`✅ Captcha accepted — "<code>` + escapeHTML(code) + `</code>" worked.`)
  	}
  }
  ```

- [ ] Run with the race detector (the concurrency invariant must hold under `-race`):

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test -race ./internal/notify/ -run TestCaptchaSolver -v 2>&1 | tail -20
  ```

  Expected: `--- PASS: TestCaptchaSolverSingleFlightOnePhoto`, `--- PASS: TestCaptchaSolverCachesAcrossCalls`, no `DATA RACE`.

- [ ] Tidy modules and run the full notify + reboks suites:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go mod tidy && go test ./internal/notify/ ./internal/reboks/ 2>&1 | tail -5
  ```

  Expected: two `ok` lines.

- [ ] Commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add internal/notify go.mod go.sum && git commit -m "feat(notify): singleflight CaptchaSolver (one photo per burst)"
  ```

### Task 18: auth — chromedp Login (SAML selector/URL-wait contract)

**Files:**
- `internal/auth/login.go` (create)
- `internal/auth/login_test.go` (create)

**Interfaces:**
- Consumes: nothing
- Produces: `func Login(ctx context.Context, baseURL, username, password string) (cookies map[string]string, err error)`

Ports `authenticate` (`saml.ts`) to chromedp, reproducing the exact selector/URL-wait contract from spec §7: navigate `baseURL` -> click the *Sign in as NUS Student* anchor via XPath `//a[contains(text(),"Sign in as NUS Student")]` (chromedp has no `:has-text`) -> wait for URL substring `vafs.u.nus.edu` -> fill `input[name=UserName]` / `input[name=Password]` -> click `#submitButton` -> wait for URL substring `/home` -> export cookies for the reboks domain via `network.GetCookies`. This runs in pre-warm, not the hot path, so browser startup latency is fine. It is not unit-tested against a live browser; the test asserts the function exists with the right signature and that an unreachable target fails fast under a short context.

Steps:

- [ ] Add the chromedp dep:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go get github.com/chromedp/chromedp@latest 2>&1 | tail -2
  ```

  Expected: a `go: added github.com/chromedp/chromedp` line (or already present).

- [ ] Write the implementation:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/auth/login.go
  package auth

  import (
  	"context"

  	"github.com/chromedp/cdproto/network"
  	"github.com/chromedp/chromedp"
  )

  // Login drives the ADFS/SAML flow with headless Chrome and returns the
  // reboks.nus.edu.sg cookies as a name->value map. Reproduces the saml.ts
  // selector/URL-wait contract: click the NUS Student anchor (XPath, since
  // chromedp has no :has-text), wait for the ADFS host, fill UserName/Password,
  // submit, wait for /home, then export cookies.
  func Login(ctx context.Context, baseURL, username, password string) (map[string]string, error) {
  	allocCtx, cancelAlloc := chromedp.NewContext(ctx)
  	defer cancelAlloc()

  	cookies := map[string]string{}
  	err := chromedp.Run(allocCtx,
  		chromedp.Navigate(baseURL),
  		chromedp.WaitVisible(`//a[contains(text(),"Sign in as NUS Student")]`, chromedp.BySearch),
  		chromedp.Click(`//a[contains(text(),"Sign in as NUS Student")]`, chromedp.BySearch),
  		waitURLContains("vafs.u.nus.edu"),
  		chromedp.WaitVisible(`input[name="UserName"]`, chromedp.ByQuery),
  		chromedp.SendKeys(`input[name="UserName"]`, username, chromedp.ByQuery),
  		chromedp.SendKeys(`input[name="Password"]`, password, chromedp.ByQuery),
  		chromedp.Click(`#submitButton`, chromedp.ByQuery),
  		waitURLContains("/home"),
  		chromedp.ActionFunc(func(ctx context.Context) error {
  			cs, err := network.GetCookies().Do(ctx)
  			if err != nil {
  				return err
  			}
  			for _, c := range cs {
  				cookies[c.Name] = c.Value
  			}
  			return nil
  		}),
  	)
  	if err != nil {
  		return nil, err
  	}
  	return cookies, nil
  }

  // waitURLContains polls the current location until it contains sub.
  func waitURLContains(sub string) chromedp.Action {
  	return chromedp.ActionFunc(func(ctx context.Context) error {
  		for {
  			if err := ctx.Err(); err != nil {
  				return err
  			}
  			var loc string
  			if err := chromedp.Location(&loc).Do(ctx); err == nil {
  				if containsURL(loc, sub) {
  					return nil
  				}
  			}
  			select {
  			case <-ctx.Done():
  				return ctx.Err()
  			default:
  			}
  		}
  	})
  }

  func containsURL(loc, sub string) bool {
  	for i := 0; i+len(sub) <= len(loc); i++ {
  		if loc[i:i+len(sub)] == sub {
  			return true
  		}
  	}
  	return false
  }
  ```

- [ ] Write a lightweight test that compiles the package and asserts a short-context call fails fast (does not launch a real browser successfully because the context is already cancelled). This validates the signature + import graph without a network/browser dependency:

  ```go
  // /Users/bytedance/shearesweb/reboks-booking/internal/auth/login_test.go
  package auth

  import (
  	"context"
  	"testing"
  	"time"
  )

  func TestLoginSignatureAndFastFail(t *testing.T) {
  	// Pre-cancelled context: Login must return an error quickly and never panic.
  	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Millisecond)
  	defer cancel()
  	time.Sleep(2 * time.Millisecond)
  	_, err := Login(ctx, "https://reboks.nus.edu.sg/nus_public_web/public/index.php", "u", "p")
  	if err == nil {
  		t.Fatal("expected error for cancelled context")
  	}
  }
  ```

- [ ] Run — must compile and pass. (If Chrome is not installed in CI, the pre-cancelled context still forces an early error before any browser launch succeeds.)

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test ./internal/auth/ -run TestLoginSignature -v 2>&1 | tail -15
  ```

  Expected: `--- PASS: TestLoginSignatureAndFastFail` (or a non-nil error path that the test asserts). If the build itself fails, fix imports before proceeding.

- [ ] Verify the whole module builds and vet is clean:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go build ./... && go vet ./internal/... 2>&1 | tail -5
  ```

  Expected: no output.

- [ ] Tidy and commit:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go mod tidy && git add internal/auth go.mod go.sum && git commit -m "feat(auth): chromedp SAML Login (selector + URL-wait contract)"
  ```

### Task 19: Phase verification — full suite green

**Files:**
- none (verification only)

**Interfaces:**
- Consumes: everything produced above
- Produces: nothing

Steps:

- [ ] Run the full Phase 2 test surface with the race detector:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go test -race ./internal/reboks/ ./internal/notify/ ./internal/auth/ 2>&1 | tail -10
  ```

  Expected: three `ok` lines (auth may print `ok` quickly since its test is signature-only), no `FAIL`, no `DATA RACE`.

- [ ] Confirm `go vet` and build across the module:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && go vet ./... && go build ./... 2>&1 | tail -5
  ```

  Expected: no output.

- [ ] Final commit if `go.sum`/`go.mod` changed during tidy:

  ```bash
  cd /Users/bytedance/shearesweb/reboks-booking && git add -A && git diff --cached --quiet || git commit -m "chore(phase2): tidy + verify reboks/auth/notify suites green"
  ```

---

## Phase 3 — catalog scrape + facilities reconcile

This phase builds two leaf packages and wires two CLI subcommands:

- `internal/catalog.Scrape` walks the four nested REBOKS AJAX endpoints (via the Phase-2 `reboks.Client` getters), produces a `*model.Catalog` (full activity-grained ID tree) plus a deduped `[]model.Facility` (distinct `(venue, sub_venue)`, `type=reboks`, `active=true`), and serializes the catalog to `config/reboks-catalog.json`.
- `internal/reconcile.Run` keys desired/actual `Facility` maps by `venue + "\x00" + subVenue`, runs `diff.ComputePlanDiff` + `apply.ExecuteOperations` (OnAdd/OnUpdate/OnDelete → `*db.Store`), inspects `report.Failure`, and returns a `Report{Added,Updated,Deactivated,Failed}`.
- `cmd/reboks` gains `catalog` and `reconcile [--apply]` subcommands.

**INVARIANT — exact strings.** Activity names contain deliberate typos (e.g. `"Field No 1 (Halls/RCs) - After Hours (Start 9.30pm"` missing its closing paren). Preserve them byte-for-byte through the catalog and into the JSON; the fixtures below encode them exactly.

**GOTCHA — report.Failure.** `apply.ExecuteOperations` returns `nil` error even when individual ops fail; the per-op failures live in `report.Failure`. `reconcile.Run` MUST count `report.Failure` into `Report.Failed`.

Assumes Phase 1 (`internal/model`, `internal/config`) and Phase 2 (`internal/reboks`, `internal/db`) types already exist with the contract signatures. All commands run from the module root `/Users/bytedance/shearesweb/reboks-booking`.

---

### Task 1: Catalog JSON serialization round-trip

**Files:**
- create `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/catalog.go`
- create `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/catalog_test.go`

**Interfaces:**
- Consumes: `model.Catalog`, `model.CatalogVenue`, `model.CatalogSubVenue`, `model.CatalogActivity` (Phase 1)
- Produces: `func WriteCatalogJSON(path string, cat *model.Catalog) error`

Steps:

- [ ] Write the failing test. Create `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/catalog_test.go`:

```go
package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func sampleCatalog() *model.Catalog {
	return &model.Catalog{
		GeneratedAt:  "2026-06-22T09:00:00+08:00",
		GroupOneID:   "94",
		GroupOneName: "NUS Halls & Residential Colleges",
		Venues: []model.CatalogVenue{
			{
				Venue: "Kent Ridge - Stadium",
				SubVenues: []model.CatalogSubVenue{
					{
						SubVenue: "Stadium Field 1",
						Activities: []model.CatalogActivity{
							{Activity: "Stadium Field No 1 (Halls/RCs)", ActivityID: "260", VenueID: "9", SubVenueID: "73"},
							{Activity: "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm", ActivityID: "249", VenueID: "9", SubVenueID: "73"},
						},
					},
				},
			},
		},
	}
}

func TestWriteCatalogJSON_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "reboks-catalog.json")
	if err := WriteCatalogJSON(path, sampleCatalog()); err != nil {
		t.Fatalf("WriteCatalogJSON: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	// INVARIANT: the typo'd activity name must survive byte-for-byte.
	if !strings.Contains(string(raw), `Field No 1 (Halls/RCs) - After Hours (Start 9.30pm`) {
		t.Fatalf("typo activity name not preserved in JSON:\n%s", raw)
	}
	if !strings.Contains(string(raw), "\n") {
		t.Fatalf("expected indented JSON, got single line")
	}

	got, err := config.LoadCatalog(path)
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	if got.GroupOneID != "94" {
		t.Fatalf("GroupOneID = %q, want 94", got.GroupOneID)
	}
	if len(got.Venues) != 1 || len(got.Venues[0].SubVenues) != 1 {
		t.Fatalf("venue/subvenue shape mismatch: %+v", got.Venues)
	}
	acts := got.Venues[0].SubVenues[0].Activities
	if len(acts) != 2 || acts[1].ActivityID != "249" {
		t.Fatalf("activities mismatch: %+v", acts)
	}
}
```

- [ ] Run it; expect a build failure (no `WriteCatalogJSON`):

```bash
go test ./internal/catalog/ 2>&1 | head -20
```

Expected output contains:

```
internal/catalog/catalog_test.go:...: undefined: WriteCatalogJSON
FAIL	github.com/ShearesWeb/reboks-booking/internal/catalog [build failed]
```

- [ ] Write minimal impl. Create `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/catalog.go`:

```go
// Package catalog walks the REBOKS facility AJAX endpoints and produces the
// reboks-catalog.json artifact plus a deduped desired-state []model.Facility.
package catalog

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

// WriteCatalogJSON serializes cat to path as indented JSON. The JSON struct
// tags on model.Catalog (set in Phase 1) drive the on-disk field names so the
// file matches config.LoadCatalog's expectations.
func WriteCatalogJSON(path string, cat *model.Catalog) error {
	b, err := json.MarshalIndent(cat, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal catalog: %w", err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
```

- [ ] Run it; expect pass:

```bash
go test ./internal/catalog/ -run TestWriteCatalogJSON_RoundTrip 2>&1 | tail -3
```

Expected output:

```
ok  	github.com/ShearesWeb/reboks-booking/internal/catalog	0.00Xs
```

- [ ] Commit:

```bash
git add internal/catalog/catalog.go internal/catalog/catalog_test.go && git commit -m "catalog: WriteCatalogJSON serializer + round-trip test"
```

---

### Task 2: facility derivation — dedupe distinct (venue, sub_venue)

**Files:**
- modify `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/catalog.go`
- modify `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/catalog_test.go`

**Interfaces:**
- Consumes: `model.Catalog`, `model.Facility`, `model.FacilityReboks` (Phase 1)
- Produces: `func deriveFacilities(cat *model.Catalog) []model.Facility`

Steps:

- [ ] Write the failing test. Append to `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/catalog_test.go`:

```go
func TestDeriveFacilities_DedupesAndMarksReboks(t *testing.T) {
	cat := sampleCatalog()
	// Add a second subVenue under the same venue, and a duplicate (venue,sub)
	// reachable via a different activity to prove dedupe.
	cat.Venues[0].SubVenues = append(cat.Venues[0].SubVenues, model.CatalogSubVenue{
		SubVenue: "Stadium Field 1", // same key as the first sub-venue
		Activities: []model.CatalogActivity{
			{Activity: "Some Other Activity", ActivityID: "999", VenueID: "9", SubVenueID: "73"},
		},
	})
	cat.Venues = append(cat.Venues, model.CatalogVenue{
		Venue: "University Sports Centre - Sports Hall",
		SubVenues: []model.CatalogSubVenue{
			{SubVenue: "Whole USC Sport Halls", Activities: []model.CatalogActivity{
				{Activity: "USC Hall (Halls/RCs) - After Hours (Start 9.30pm)", ActivityID: "296", VenueID: "40", SubVenueID: "163"},
			}},
		},
	})

	facs := deriveFacilities(cat)
	if len(facs) != 2 {
		t.Fatalf("expected 2 distinct facilities, got %d: %+v", len(facs), facs)
	}
	for _, f := range facs {
		if f.Type != model.FacilityReboks {
			t.Errorf("facility %q/%q type = %q, want reboks", f.Venue, f.SubVenue, f.Type)
		}
		if !f.Active {
			t.Errorf("facility %q/%q not active", f.Venue, f.SubVenue)
		}
		if f.ID != 0 {
			t.Errorf("facility %q/%q ID = %d, want 0 (catalog carries no DB id)", f.Venue, f.SubVenue, f.ID)
		}
	}
	// Deterministic order: first-seen wins.
	if facs[0].Venue != "Kent Ridge - Stadium" || facs[0].SubVenue != "Stadium Field 1" {
		t.Fatalf("facs[0] = %+v, want Kent Ridge - Stadium / Stadium Field 1", facs[0])
	}
	if facs[1].Venue != "University Sports Centre - Sports Hall" {
		t.Fatalf("facs[1] = %+v, want USC venue", facs[1])
	}
}
```

- [ ] Run it; expect a build failure (no `deriveFacilities`):

```bash
go test ./internal/catalog/ -run TestDeriveFacilities 2>&1 | head -5
```

Expected output contains:

```
undefined: deriveFacilities
```

- [ ] Write minimal impl. Append to `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/catalog.go`:

```go
// deriveFacilities collapses the activity-grained catalog into distinct
// (venue, sub_venue) pairs, each tagged type=reboks, active=true. Order is
// first-seen so the output is deterministic for tests and diffs. ID stays 0:
// the numeric REBOKS IDs live in the JSON, not the Facility row.
func deriveFacilities(cat *model.Catalog) []model.Facility {
	seen := make(map[string]bool)
	var out []model.Facility
	for _, v := range cat.Venues {
		for _, sv := range v.SubVenues {
			key := v.Venue + "\x00" + sv.SubVenue
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, model.Facility{
				Venue:    v.Venue,
				SubVenue: sv.SubVenue,
				Type:     model.FacilityReboks,
				Active:   true,
			})
		}
	}
	return out
}
```

- [ ] Run it; expect pass:

```bash
go test ./internal/catalog/ -run TestDeriveFacilities 2>&1 | tail -3
```

Expected output:

```
ok  	github.com/ShearesWeb/reboks-booking/internal/catalog	0.00Xs
```

- [ ] Commit:

```bash
git add internal/catalog/ && git commit -m "catalog: deriveFacilities dedupes distinct (venue,sub_venue)"
```

---

### Task 3: Scrape — nested 4-level walk against a fake getter client

**Files:**
- modify `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/catalog.go`
- create `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/scrape_test.go`

**Interfaces:**
- Consumes: `reboks.Client` getters `SelectGroup`/`InitExclusiveSession`/`GetCategories`/`GetActivities`/`GetVenues`/`GetSubVenues` (Phase 2)
- Produces: `func Scrape(ctx context.Context, c *reboks.Client, groupOneID, groupOneName string) (*model.Catalog, []model.Facility, error)`; `const groupOneId = "94"` (default constant; `Scrape` takes the id as a param per the contract but the CLI passes this constant)

**GOTCHA — getter return shape.** The Phase-2 getters return `[]struct{ ID, Name string }` (anonymous fields named `ID`, `Name`). `Scrape` consumes those fields directly. The `*reboks.Client` is a concrete struct, so the test drives `Scrape` through a small seam: we factor the walk into an unexported `scrapeWith` that takes an interface implemented by both `*reboks.Client` and a fake.

Steps:

- [ ] Write the failing test. Create `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/scrape_test.go`:

```go
package catalog

import (
	"context"
	"fmt"
	"testing"
)

// fakeFilters is a deterministic in-memory stand-in for the REBOKS AJAX
// endpoints, exercising the 4-level walk. Activity names embed the deliberate
// typo to assert it survives the walk.
type fakeFilters struct {
	selectGroupCalls int
	initSessionCalls int
}

func (f *fakeFilters) SelectGroup(sid string) error      { f.selectGroupCalls++; return nil }
func (f *fakeFilters) InitExclusiveSession() error       { f.initSessionCalls++; return nil }

func (f *fakeFilters) GetCategories(groupOneID string) ([]struct{ ID, Name string }, error) {
	if groupOneID != "94" {
		return nil, fmt.Errorf("unexpected groupOneID %q", groupOneID)
	}
	return []struct{ ID, Name string }{{ID: "10", Name: "Other Sports Activity"}}, nil
}

func (f *fakeFilters) GetActivities(categoryID string) ([]struct{ ID, Name string }, error) {
	if categoryID != "10" {
		return nil, fmt.Errorf("unexpected categoryID %q", categoryID)
	}
	return []struct{ ID, Name string }{
		{ID: "260", Name: "Stadium Field No 1 (Halls/RCs)"},
		{ID: "249", Name: "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm"},
	}, nil
}

func (f *fakeFilters) GetVenues(activityID string) ([]struct{ ID, Name string }, error) {
	switch activityID {
	case "260", "249":
		return []struct{ ID, Name string }{{ID: "9", Name: "Kent Ridge - Stadium"}}, nil
	}
	return nil, fmt.Errorf("unexpected activityID %q", activityID)
}

func (f *fakeFilters) GetSubVenues(venueID, activityID string) ([]struct{ ID, Name string }, error) {
	if venueID != "9" {
		return nil, fmt.Errorf("unexpected venueID %q", venueID)
	}
	return []struct{ ID, Name string }{{ID: "73", Name: "Stadium Field 1"}}, nil
}

func TestScrapeWith_BuildsCatalogAndFacilities(t *testing.T) {
	ff := &fakeFilters{}
	cat, facs, err := scrapeWith(context.Background(), ff, "5456-104358", "94", "NUS Halls & Residential Colleges")
	if err != nil {
		t.Fatalf("scrapeWith: %v", err)
	}
	if ff.selectGroupCalls != 1 || ff.initSessionCalls != 1 {
		t.Fatalf("session setup calls = select:%d init:%d, want 1/1", ff.selectGroupCalls, ff.initSessionCalls)
	}
	if cat.GroupOneID != "94" || cat.GroupOneName != "NUS Halls & Residential Colleges" {
		t.Fatalf("group one mismatch: %+v", cat)
	}
	if cat.GeneratedAt == "" {
		t.Fatalf("GeneratedAt not set")
	}
	if len(cat.Venues) != 1 {
		t.Fatalf("venues = %d, want 1", len(cat.Venues))
	}
	acts := cat.Venues[0].SubVenues[0].Activities
	if len(acts) != 2 {
		t.Fatalf("activities = %d, want 2", len(acts))
	}
	if acts[1].Activity != "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm" {
		t.Fatalf("typo activity name corrupted: %q", acts[1].Activity)
	}
	if acts[1].ActivityID != "249" || acts[1].VenueID != "9" || acts[1].SubVenueID != "73" {
		t.Fatalf("activity IDs mismatch: %+v", acts[1])
	}
	// Two activities collapse to one distinct (venue, sub_venue) facility.
	if len(facs) != 1 || facs[0].Venue != "Kent Ridge - Stadium" || facs[0].SubVenue != "Stadium Field 1" {
		t.Fatalf("facilities mismatch: %+v", facs)
	}
}
```

- [ ] Run it; expect a build failure (no `scrapeWith`):

```bash
go test ./internal/catalog/ -run TestScrapeWith 2>&1 | head -5
```

Expected output contains:

```
undefined: scrapeWith
```

- [ ] Write minimal impl. Append to `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/catalog.go`. First add imports for `context`, `time`, and the reboks package — edit the import block at the top of the file so it reads:

```go
import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)
```

Then append:

```go
// groupOneId is the REBOKS "NUS Halls & Residential Colleges" group-one filter
// id; constant for this bot. The CLI passes it into Scrape.
const groupOneId = "94"

// filterClient is the subset of *reboks.Client that Scrape needs: session
// setup plus the four nested AJAX getters. *reboks.Client satisfies it; tests
// substitute a fake.
type filterClient interface {
	SelectGroup(sid string) error
	InitExclusiveSession() error
	GetCategories(groupOneID string) ([]struct{ ID, Name string }, error)
	GetActivities(categoryID string) ([]struct{ ID, Name string }, error)
	GetVenues(activityID string) ([]struct{ ID, Name string }, error)
	GetSubVenues(venueID, activityID string) ([]struct{ ID, Name string }, error)
}

// Scrape logs the client into the group + exclusive session, then walks the
// four nested AJAX endpoints to build the full activity-grained catalog plus a
// deduped desired-state []model.Facility. sid is the supplementary group id
// used for SelectGroup.
func Scrape(ctx context.Context, c *reboks.Client, sid, groupOneID, groupOneName string) (*model.Catalog, []model.Facility, error) {
	return scrapeWith(ctx, c, sid, groupOneID, groupOneName)
}

func scrapeWith(ctx context.Context, c filterClient, sid, groupOneID, groupOneName string) (*model.Catalog, []model.Facility, error) {
	if err := c.SelectGroup(sid); err != nil {
		return nil, nil, fmt.Errorf("select group: %w", err)
	}
	if err := c.InitExclusiveSession(); err != nil {
		return nil, nil, fmt.Errorf("init exclusive session: %w", err)
	}

	cat := &model.Catalog{
		GeneratedAt:  time.Now().Format(time.RFC3339),
		GroupOneID:   groupOneID,
		GroupOneName: groupOneName,
	}

	// venueIdx[venue] -> index into cat.Venues; subIdx[venue\x00sub] -> index
	// into that venue's SubVenues. Keeps the tree merged across activities that
	// share a (venue, sub_venue).
	venueIdx := make(map[string]int)
	subIdx := make(map[string]int)

	cats, err := c.GetCategories(groupOneID)
	if err != nil {
		return nil, nil, fmt.Errorf("get categories: %w", err)
	}
	for _, category := range cats {
		acts, err := c.GetActivities(category.ID)
		if err != nil {
			return nil, nil, fmt.Errorf("get activities for category %s: %w", category.ID, err)
		}
		for _, act := range acts {
			venues, err := c.GetVenues(act.ID)
			if err != nil {
				return nil, nil, fmt.Errorf("get venues for activity %s: %w", act.ID, err)
			}
			for _, ven := range venues {
				subs, err := c.GetSubVenues(ven.ID, act.ID)
				if err != nil {
					return nil, nil, fmt.Errorf("get sub-venues for venue %s/activity %s: %w", ven.ID, act.ID, err)
				}
				for _, sub := range subs {
					vi, ok := venueIdx[ven.Name]
					if !ok {
						cat.Venues = append(cat.Venues, model.CatalogVenue{Venue: ven.Name})
						vi = len(cat.Venues) - 1
						venueIdx[ven.Name] = vi
					}
					sk := ven.Name + "\x00" + sub.Name
					si, ok := subIdx[sk]
					if !ok {
						cat.Venues[vi].SubVenues = append(cat.Venues[vi].SubVenues, model.CatalogSubVenue{SubVenue: sub.Name})
						si = len(cat.Venues[vi].SubVenues) - 1
						subIdx[sk] = si
					}
					cat.Venues[vi].SubVenues[si].Activities = append(
						cat.Venues[vi].SubVenues[si].Activities,
						model.CatalogActivity{
							Activity:   act.Name,
							ActivityID: act.ID,
							VenueID:    ven.ID,
							SubVenueID: sub.ID,
						},
					)
				}
			}
		}
	}

	return cat, deriveFacilities(cat), nil
}
```

- [ ] Run it; expect pass:

```bash
go test ./internal/catalog/ 2>&1 | tail -3
```

Expected output:

```
ok  	github.com/ShearesWeb/reboks-booking/internal/catalog	0.00Xs
```

- [ ] Confirm `*reboks.Client` actually satisfies the `filterClient` interface (the `_ = filterClient(...)` line lives only as a compile check via the public `Scrape`; build the package):

```bash
go build ./internal/catalog/ && echo OK
```

Expected output:

```
OK
```

- [ ] Commit:

```bash
git add internal/catalog/ && git commit -m "catalog: Scrape 4-level AJAX walk into catalog + facilities"
```

---

### Task 4: reconcile key derivation

**Files:**
- create `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile.go`
- create `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile_test.go`

**Interfaces:**
- Produces: `func facilityKey(venue, subVenue string) string` (key = `venue + "\x00" + subVenue`); `type Report struct { Added, Updated, Deactivated, Failed int }`

Steps:

- [ ] Write the failing test. Create `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile_test.go`:

```go
package reconcile

import "testing"

func TestFacilityKey(t *testing.T) {
	got := facilityKey("Kent Ridge - Stadium", "Stadium Field 1")
	want := "Kent Ridge - Stadium\x00Stadium Field 1"
	if got != want {
		t.Fatalf("facilityKey = %q, want %q", got, want)
	}
	// NUL separator avoids ambiguity that a plain "/" or "|" would create.
	a := facilityKey("a", "b\x00c")
	b := facilityKey("a\x00b", "c")
	if a == b {
		t.Fatalf("expected distinct keys for ambiguous concat, both = %q", a)
	}
}

func TestReportZeroValue(t *testing.T) {
	var r Report
	if r.Added != 0 || r.Updated != 0 || r.Deactivated != 0 || r.Failed != 0 {
		t.Fatalf("zero Report not all-zero: %+v", r)
	}
}
```

- [ ] Run it; expect a build failure:

```bash
go test ./internal/reconcile/ 2>&1 | head -5
```

Expected output contains:

```
undefined: facilityKey
```

- [ ] Write minimal impl. Create `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile.go`:

```go
// Package reconcile syncs the scraped REBOKS catalog into the intranet
// facilities table (type='reboks') via the planear diff/apply engine.
package reconcile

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
```

- [ ] Run it; expect pass:

```bash
go test ./internal/reconcile/ 2>&1 | tail -3
```

Expected output:

```
ok  	github.com/ShearesWeb/reboks-booking/internal/reconcile	0.00Xs
```

- [ ] Commit:

```bash
git add internal/reconcile/ && git commit -m "reconcile: Report struct + facilityKey derivation"
```

---

### Task 5: reconcile.Run plan-only mode (apply=false) against a fake store

**Files:**
- modify `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile.go`
- create `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/fakestore_test.go`
- modify `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile_test.go`

**Interfaces:**
- Consumes: `db.Store.ListReboksFacilities` (read only when planning); `diff.ComputePlanDiff`; `apply.ExecuteOperations`; `model.Facility`
- Produces: `func Run(ctx context.Context, store storeIface, desired []model.Facility, apply bool) (*Report, error)`

**Note on the store seam.** The contract signature is `Run(ctx, *db.Store, ...)`. To unit-test without a live DB we introduce an unexported `storeIface` covering the four methods `Run` uses; `*db.Store` satisfies it. The exported `Run` keeps the contract signature by delegating. We write the exported wrapper here but exercise the logic through `run` (lowercase) with the fake.

Steps:

- [ ] Write the fake store. Create `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/fakestore_test.go`:

```go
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
```

- [ ] Write the plan-only test. Append to `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile_test.go`:

```go
import (
	"context"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func reboksFac(id int, venue, sub string, active bool) model.Facility {
	return model.Facility{ID: id, Venue: venue, SubVenue: sub, Type: model.FacilityReboks, Active: active}
}

func TestRun_PlanOnly_NoWrites(t *testing.T) {
	fs := &fakeStore{
		existing: []model.Facility{reboksFac(1, "V1", "S1", true)},
	}
	desired := []model.Facility{
		reboksFac(0, "V1", "S1", true), // unchanged
		reboksFac(0, "V2", "S2", true), // would-be add
	}
	rep, err := run(context.Background(), fs, desired, false /* apply */)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if rep.Added != 1 {
		t.Fatalf("Added = %d, want 1 (planned)", rep.Added)
	}
	if len(fs.inserted) != 0 || len(fs.updated) != 0 || len(fs.deactivated) != 0 {
		t.Fatalf("plan-only must not write: inserted=%d updated=%d deactivated=%d",
			len(fs.inserted), len(fs.updated), len(fs.deactivated))
	}
}
```

Note: the `import` line above merges into the existing test file's import block — add `context` and the model import to the block created in Task 4 (which currently has none). After editing, the file's import block reads:

```go
import (
	"context"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)
```

- [ ] Run it; expect a build failure (no `run`/`storeIface`):

```bash
go test ./internal/reconcile/ -run TestRun_PlanOnly 2>&1 | head -5
```

Expected output contains:

```
undefined: run
```

- [ ] Write minimal impl. Append to `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile.go`. Add imports at the top so the import block reads:

```go
import (
	"context"

	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/algebananazzzzz/planear/pkg/core/apply"
	"github.com/algebananazzzzz/planear/pkg/core/diff"
	"github.com/algebananazzzzz/planear/pkg/types"
)
```

Then append:

```go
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
```

(`applyPlan` is added in Task 6; this task only proves plan-only. To compile now, add a temporary stub at the end of the file:)

```go
func applyPlan(ctx context.Context, store storeIface, actual []model.Facility, plan types.Plan[model.Facility]) (*Report, error) {
	return &Report{}, nil
}
```

(`apply` and `types` are imported but `types`/`apply` are not yet used by `applyPlan` stub — keep the import block as written; Task 6 uses both. Until then add `var _ = apply.ExecuteOperations[model.Facility]` is unnecessary since `applyPlan` references `types.Plan`. Confirm `apply` is used: it is not yet, so temporarily blank-reference it by adding `var _ = apply.ExecuteOperations[model.Facility]` directly under the import block.)

- [ ] Run it; expect pass:

```bash
go test ./internal/reconcile/ -run TestRun_PlanOnly 2>&1 | tail -3
```

Expected output:

```
ok  	github.com/ShearesWeb/reboks-booking/internal/reconcile	0.00Xs
```

- [ ] Commit:

```bash
git add internal/reconcile/ && git commit -m "reconcile: Run plan-only mode + fake store"
```

---

### Task 6: reconcile.Run apply mode — add/update/deactivate via planear, surface report.Failure

**Files:**
- modify `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile.go`
- modify `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile_test.go`

**Interfaces:**
- Consumes: `apply.ExecuteOperations`, `apply.ExecuteOperationsParams[model.Facility]`, `types.RecordAddition/RecordUpdate/RecordDeletion`, `types.FinalizeOnAnySuccess`; `store.InsertFacility/UpdateFacility/DeactivateFacility`
- Produces: `func applyPlan(ctx context.Context, store storeIface, actual []model.Facility, plan types.Plan[model.Facility]) (*Report, error)`

Steps:

- [ ] Replace the temporary `applyPlan` stub. Open `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile.go`, delete the stub `func applyPlan(...) { return &Report{}, nil }` and the `var _ = apply.ExecuteOperations[model.Facility]` blank-reference, and append the real implementation:

```go
func applyPlan(ctx context.Context, store storeIface, actual []model.Facility, plan types.Plan[model.Facility]) (*Report, error) {
	// actualByID lets OnDelete find the DB id for a deleted key (planD.Old.ID
	// is the diff record whose id we zeroed in run(); look it up by key).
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

	// GOTCHA: per-op failures do NOT surface in err; they live in report.Failure.
	rep := &Report{
		Added:       len(report.Success.Additions),
		Updated:     len(report.Success.Updates),
		Deactivated: len(report.Success.Deletions),
		Failed: len(report.Failure.Additions) +
			len(report.Failure.Updates) +
			len(report.Failure.Deletions),
	}
	return rep, nil
}
```

- [ ] Write the apply-mode tests. Append to `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile_test.go`:

```go
func TestRun_Apply_AddUpdateDeactivate(t *testing.T) {
	fs := &fakeStore{
		existing: []model.Facility{
			reboksFac(1, "V1", "S1", true),  // will be updated (active flips)
			reboksFac(2, "Gone", "X", true), // not in desired -> deactivate
		},
	}
	desired := []model.Facility{
		reboksFac(0, "V1", "S1", true),  // present; but actual is active=true too...
		reboksFac(0, "V3", "S3", true),  // add
	}
	// Force an update: make actual V1 differ (active=false) so the diff fires.
	fs.existing[0].Active = false

	rep, err := run(context.Background(), fs, desired, true /* apply */)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if rep.Added != 1 {
		t.Errorf("Added = %d, want 1", rep.Added)
	}
	if rep.Updated != 1 {
		t.Errorf("Updated = %d, want 1", rep.Updated)
	}
	if rep.Deactivated != 1 {
		t.Errorf("Deactivated = %d, want 1", rep.Deactivated)
	}
	if rep.Failed != 0 {
		t.Errorf("Failed = %d, want 0", rep.Failed)
	}
	// Verify the right DB calls happened.
	if len(fs.inserted) != 1 || fs.inserted[0].Venue != "V3" || !fs.inserted[0].Active || fs.inserted[0].Type != model.FacilityReboks {
		t.Errorf("inserted = %+v", fs.inserted)
	}
	if len(fs.updated) != 1 || fs.updated[0].ID != 1 || !fs.updated[0].Active {
		t.Errorf("updated = %+v (want id=1 active=true)", fs.updated)
	}
	if len(fs.deactivated) != 1 || fs.deactivated[0] != 2 {
		t.Errorf("deactivated = %+v (want [2])", fs.deactivated)
	}
}

func TestRun_Apply_SurfacesFailure(t *testing.T) {
	fs := &fakeStore{
		existing:          nil,
		failOnInsertVenue: "BAD",
	}
	desired := []model.Facility{
		reboksFac(0, "GOOD", "S", true),
		reboksFac(0, "BAD", "S", true),
	}
	rep, err := run(context.Background(), fs, desired, true)
	if err != nil {
		// planear returns nil err even on per-op failure; Run must too.
		t.Fatalf("run returned err, want nil (failure must be in Report): %v", err)
	}
	if rep.Failed != 1 {
		t.Fatalf("Failed = %d, want 1 (the BAD insert)", rep.Failed)
	}
	if rep.Added != 1 {
		t.Fatalf("Added = %d, want 1 (the GOOD insert)", rep.Added)
	}
}
```

- [ ] Run them; expect pass:

```bash
go test ./internal/reconcile/ 2>&1 | tail -5
```

Expected output:

```
ok  	github.com/ShearesWeb/reboks-booking/internal/reconcile	0.00Xs
```

- [ ] Vet to confirm the apply/types imports are now genuinely used:

```bash
go vet ./internal/reconcile/ && echo OK
```

Expected output:

```
OK
```

- [ ] Commit:

```bash
git add internal/reconcile/ && git commit -m "reconcile: apply mode add/update/soft-delete + surface report.Failure"
```

---

### Task 7: reconcile DB integration test (dockerized Postgres, build-tagged)

**Files:**
- create `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile_db_test.go`

**Interfaces:**
- Consumes: `db.New`, `*db.Store` real methods (`ListReboksFacilities`/`InsertFacility`/`UpdateFacility`/`DeactivateFacility`), `Run` (exported, real `*db.Store`)

**Note.** This test is gated behind `//go:build dbtest` so the default `go test ./...` stays hermetic. It expects `TEST_DATABASE_URL` to point at a Postgres with the intranet facilities schema applied (per spec §9). It proves the real `*db.Store` satisfies `storeIface` and that add/update/soft-delete land in the table.

Steps:

- [ ] Write the test. Create `/Users/bytedance/shearesweb/reboks-booking/internal/reconcile/reconcile_db_test.go`:

```go
//go:build dbtest

package reconcile_test

import (
	"context"
	"os"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile"
)

func TestReconcile_DB_AddUpdateDeactivate(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	store, err := db.New(ctx, dsn)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	defer store.Close()

	// Seed one stale reboks facility that should be deactivated.
	if err := store.InsertFacility(ctx, model.Facility{
		Venue: "ZZ Stale Venue", SubVenue: "Stale Sub", Type: model.FacilityReboks, Active: true,
	}); err != nil {
		t.Fatalf("seed insert: %v", err)
	}

	desired := []model.Facility{
		{Venue: "ZZ Reconcile Venue", SubVenue: "Sub A", Type: model.FacilityReboks, Active: true},
	}

	// First apply: adds the new one, deactivates the stale one.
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

	// Verify the new facility exists and is active.
	id, err := store.FacilityIDByVenue(ctx, "ZZ Reconcile Venue", "Sub A")
	if err != nil {
		t.Fatalf("FacilityIDByVenue: %v", err)
	}
	if id == 0 {
		t.Fatalf("new facility not found")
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
```

- [ ] Confirm it builds under the tag (no DB needed to compile-check):

```bash
go vet -tags dbtest ./internal/reconcile/ && echo OK
```

Expected output:

```
OK
```

- [ ] Confirm the default run still skips it (hermetic):

```bash
go test ./internal/reconcile/ 2>&1 | tail -2
```

Expected output:

```
ok  	github.com/ShearesWeb/reboks-booking/internal/reconcile	0.00Xs
```

- [ ] (Optional, when Docker is available) run against a throwaway Postgres:

```bash
docker run --rm -d --name reboks-pg -e POSTGRES_PASSWORD=pg -p 55432:5432 postgres:16 >/dev/null \
  && sleep 3 \
  && TEST_DATABASE_URL='postgres://postgres:pg@localhost:55432/postgres' go test -tags dbtest -run TestReconcile_DB ./internal/reconcile/ 2>&1 | tail -5 ; \
  docker rm -f reboks-pg >/dev/null
```

Expected (if the schema is applied): `ok` line; otherwise the test skips/fails on a missing `facilities` table — apply the intranet Liquibase changelog first (spec §8 runbook).

- [ ] Commit:

```bash
git add internal/reconcile/reconcile_db_test.go && git commit -m "reconcile: dockerized Postgres integration test (dbtest tag)"
```

---

### Task 8: cmd/reboks — `catalog` subcommand

**Files:**
- create `/Users/bytedance/shearesweb/reboks-booking/cmd/reboks/main.go` (if not already created by an earlier phase; this phase adds the `catalog`/`reconcile` cases — if `main.go` exists, add the cases and helpers instead of recreating)
- create `/Users/bytedance/shearesweb/reboks-booking/cmd/reboks/main_test.go`

**Interfaces:**
- Consumes: `config.LoadEnv`, `config.LoadSettings`, `auth.Login`, `reboks.NewClient`, `catalog.Scrape`, `catalog.WriteCatalogJSON`
- Produces: `func runCatalog(ctx context.Context, args []string) error`; `func main()` dispatch

**Note on coupling.** `main.go` is shared with Phases that add `seed-schedules` and `book`. This phase OWNS the canonical `main()` dispatch (shown below): it asserts the `Asia/Singapore` timezone at startup, builds the single `ctx`, and switches over all four commands. The `seed-schedules` / `book` cases delegate to `runSeedSchedules` / `runBook`, which Phases 4 and 5 define — those phases only ADD their `runX` function (and any flag parser), they do NOT redefine `main()`. All `runX` funcs share the signature `func runX(ctx context.Context, args []string) error`. If `main.go` already exists with a dispatch switch, ADD `case "catalog"` / `case "reconcile"` and the two helper funcs; do not duplicate `main`.

Steps:

- [ ] Write the failing test (flag parsing is the unit-testable seam; the live scrape needs a network, so we test the flag wiring of a pure parse helper). Create `/Users/bytedance/shearesweb/reboks-booking/cmd/reboks/main_test.go`:

```go
package main

import "testing"

func TestParseCatalogFlags_Defaults(t *testing.T) {
	out, err := parseCatalogFlags(nil)
	if err != nil {
		t.Fatalf("parseCatalogFlags: %v", err)
	}
	if out.outPath != "config/reboks-catalog.json" {
		t.Fatalf("outPath = %q, want config/reboks-catalog.json", out.outPath)
	}
}

func TestParseCatalogFlags_Override(t *testing.T) {
	out, err := parseCatalogFlags([]string{"--out", "/tmp/cat.json"})
	if err != nil {
		t.Fatalf("parseCatalogFlags: %v", err)
	}
	if out.outPath != "/tmp/cat.json" {
		t.Fatalf("outPath = %q, want /tmp/cat.json", out.outPath)
	}
}
```

- [ ] Run it; expect a build failure:

```bash
go test ./cmd/reboks/ 2>&1 | head -5
```

Expected output contains:

```
undefined: parseCatalogFlags
```

- [ ] Write the impl. Create (or extend) `/Users/bytedance/shearesweb/reboks-booking/cmd/reboks/main.go`. If creating fresh:

```go
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/auth"
	"github.com/ShearesWeb/reboks-booking/internal/catalog"
	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
	"github.com/ShearesWeb/reboks-booking/internal/reconcile"
)

// baseURL is the REBOKS CodeIgniter entrypoint; paths are concatenated onto it.
const baseURL = "https://reboks.nus.edu.sg/nus_public_web/public/index.php"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: reboks <catalog|reconcile|seed-schedules|book> [flags]")
		os.Exit(2)
	}
	if _, err := time.LoadLocation("Asia/Singapore"); err != nil {
		log.Fatalf("Asia/Singapore timezone unavailable: %v", err)
	}
	ctx := context.Background()
	var err error
	switch os.Args[1] {
	case "catalog":
		err = runCatalog(ctx, os.Args[2:])
	case "reconcile":
		err = runReconcile(ctx, os.Args[2:])
	case "seed-schedules":
		err = runSeedSchedules(ctx, os.Args[2:])
	case "book":
		err = runBook(ctx, os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}

type catalogFlags struct {
	outPath string
}

func parseCatalogFlags(args []string) (catalogFlags, error) {
	fs := flag.NewFlagSet("catalog", flag.ContinueOnError)
	out := fs.String("out", "config/reboks-catalog.json", "path to write the catalog JSON")
	if err := fs.Parse(args); err != nil {
		return catalogFlags{}, err
	}
	return catalogFlags{outPath: *out}, nil
}

func runCatalog(ctx context.Context, args []string) error {
	cf, err := parseCatalogFlags(args)
	if err != nil {
		return err
	}

	env, err := config.LoadEnv()
	if err != nil {
		return fmt.Errorf("load env: %w", err)
	}
	settings, err := config.LoadSettings("config/settings.yaml")
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}

	cookies, err := auth.Login(ctx, baseURL, env.ReboksUser, env.ReboksPass)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	client := reboks.NewClient(cookies)

	cat, facs, err := catalog.Scrape(ctx, client, settings.GroupSID, "94", settings.GroupOne)
	if err != nil {
		return fmt.Errorf("scrape: %w", err)
	}
	if err := catalog.WriteCatalogJSON(cf.outPath, cat); err != nil {
		return err
	}
	fmt.Printf("catalog: wrote %s — %d venues, %d distinct facilities\n",
		cf.outPath, len(cat.Venues), len(facs))
	return nil
}
```

(Note: `db` and `reconcile` are imported here for use by `runReconcile` in Task 9. If creating `main.go` fresh in THIS task without Task 9 yet, temporarily omit those two imports and the `reconcile` case, then add them in Task 9. Cleaner: do Tasks 8 and 9 back-to-back so the file compiles with both. The expected-output below assumes both cases present.)

- [ ] To keep the file compiling between Task 8 and Task 9, add the `runReconcile` skeleton now (filled in Task 9):

```go
func runReconcile(ctx context.Context, args []string) error {
	_ = ctx
	_ = db.Store{}
	_ = reconcile.Report{}
	return fmt.Errorf("reconcile: not yet implemented")
}
```

- [ ] Run the flag tests; expect pass:

```bash
go test ./cmd/reboks/ -run TestParseCatalogFlags 2>&1 | tail -3
```

Expected output:

```
ok  	github.com/ShearesWeb/reboks-booking/cmd/reboks	0.00Xs
```

- [ ] Commit:

```bash
git add cmd/reboks/ && git commit -m "cmd/reboks: catalog subcommand + dispatch skeleton"
```

---

### Task 9: cmd/reboks — `reconcile [--apply]` subcommand

**Files:**
- modify `/Users/bytedance/shearesweb/reboks-booking/cmd/reboks/main.go`
- modify `/Users/bytedance/shearesweb/reboks-booking/cmd/reboks/main_test.go`

**Interfaces:**
- Consumes: `config.LoadEnv`, `config.LoadCatalog`, `db.New`, `*db.Store.Close`, `reconcile.Run`
- Produces: `func parseReconcileFlags(args []string) (reconcileFlags, error)`; `func runReconcile(ctx context.Context, args []string) error`

**Note on desired source.** Per spec §3/§4, `reconcile` consumes the in-memory `[]Facility` from catalog OR re-reads the JSON. Since `catalog` and `reconcile` are separate subcommand invocations, `runReconcile` re-reads `config/reboks-catalog.json` via `config.LoadCatalog`, then derives facilities. We expose `catalog.DeriveFacilities` (exported wrapper of `deriveFacilities`) so the CLI can build the desired set from the loaded catalog.

Steps:

- [ ] Export the derive helper. In `/Users/bytedance/shearesweb/reboks-booking/internal/catalog/catalog.go`, add right after `deriveFacilities`:

```go
// DeriveFacilities is the exported form of deriveFacilities for callers (the
// reconcile CLI) that load a catalog from disk and need its desired-state
// facility set without re-scraping.
func DeriveFacilities(cat *model.Catalog) []model.Facility {
	return deriveFacilities(cat)
}
```

- [ ] Write the failing flag test. Append to `/Users/bytedance/shearesweb/reboks-booking/cmd/reboks/main_test.go`:

```go
func TestParseReconcileFlags(t *testing.T) {
	def, err := parseReconcileFlags(nil)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if def.apply {
		t.Fatalf("apply default = true, want false")
	}
	if def.catalogPath != "config/reboks-catalog.json" {
		t.Fatalf("catalogPath = %q", def.catalogPath)
	}

	on, err := parseReconcileFlags([]string{"--apply"})
	if err != nil {
		t.Fatalf("parse --apply: %v", err)
	}
	if !on.apply {
		t.Fatalf("apply = false after --apply")
	}
}
```

- [ ] Run it; expect a build failure:

```bash
go test ./cmd/reboks/ -run TestParseReconcileFlags 2>&1 | head -5
```

Expected output contains:

```
undefined: parseReconcileFlags
```

- [ ] Replace the `runReconcile` skeleton in `/Users/bytedance/shearesweb/reboks-booking/cmd/reboks/main.go` with the real implementation and the flag parser:

```go
type reconcileFlags struct {
	apply       bool
	catalogPath string
}

func parseReconcileFlags(args []string) (reconcileFlags, error) {
	fs := flag.NewFlagSet("reconcile", flag.ContinueOnError)
	apply := fs.Bool("apply", false, "execute the plan (default: print plan only)")
	catalogPath := fs.String("catalog", "config/reboks-catalog.json", "path to the catalog JSON")
	if err := fs.Parse(args); err != nil {
		return reconcileFlags{}, err
	}
	return reconcileFlags{apply: *apply, catalogPath: *catalogPath}, nil
}

func runReconcile(ctx context.Context, args []string) error {
	rf, err := parseReconcileFlags(args)
	if err != nil {
		return err
	}

	env, err := config.LoadEnv()
	if err != nil {
		return fmt.Errorf("load env: %w", err)
	}
	cat, err := config.LoadCatalog(rf.catalogPath)
	if err != nil {
		return fmt.Errorf("load catalog %s: %w", rf.catalogPath, err)
	}
	desired := catalog.DeriveFacilities(cat)

	store, err := db.New(ctx, env.DatabaseURL)
	if err != nil {
		return fmt.Errorf("db connect: %w", err)
	}
	defer store.Close()

	rep, err := reconcile.Run(ctx, store, desired, rf.apply)
	if err != nil {
		return fmt.Errorf("reconcile: %w", err)
	}

	mode := "PLAN"
	if rf.apply {
		mode = "APPLY"
	}
	fmt.Printf("reconcile [%s]: added=%d updated=%d deactivated=%d failed=%d\n",
		mode, rep.Added, rep.Updated, rep.Deactivated, rep.Failed)
	if rep.Failed > 0 {
		return fmt.Errorf("reconcile completed with %d failed operations", rep.Failed)
	}
	return nil
}
```

- [ ] Run the flag tests; expect pass:

```bash
go test ./cmd/reboks/ 2>&1 | tail -3
```

Expected output:

```
ok  	github.com/ShearesWeb/reboks-booking/cmd/reboks	0.00Xs
```

- [ ] Full build + vet across the new packages:

```bash
go build ./... && go vet ./internal/catalog/ ./internal/reconcile/ ./cmd/reboks/ && echo OK
```

Expected output:

```
OK
```

- [ ] Commit:

```bash
git add internal/catalog/ cmd/reboks/ && git commit -m "cmd/reboks: reconcile [--apply] subcommand; export DeriveFacilities"
```

---

### Task 10: full-phase verification

**Files:** none (verification only)

Steps:

- [ ] Run the whole test suite for this phase's packages:

```bash
go test ./internal/catalog/ ./internal/reconcile/ ./cmd/reboks/ 2>&1 | tail -6
```

Expected output (three `ok` lines):

```
ok  	github.com/ShearesWeb/reboks-booking/internal/catalog	0.0XXs
ok  	github.com/ShearesWeb/reboks-booking/internal/reconcile	0.0XXs
ok  	github.com/ShearesWeb/reboks-booking/cmd/reboks	0.0XXs
```

- [ ] Confirm the dbtest-tagged file still compiles:

```bash
go vet -tags dbtest ./internal/reconcile/ && echo OK
```

Expected output:

```
OK
```

- [ ] Confirm `go vet ./...` is clean for the whole module (other phases' packages must already exist for this to pass; if earlier phases are incomplete, scope to this phase's dirs):

```bash
go vet ./internal/catalog/ ./internal/reconcile/ ./cmd/reboks/ && echo VET_OK
```

Expected output:

```
VET_OK
```

- [ ] No commit needed (verification only).

---

## Phase 4 — booking_schedules priority migration + seed-schedules

This phase ports the yaml "wave" priority model into the intranet `booking_schedules` table. It produces:
1. The intranet Liquibase migration file that adds `priority` + `reboks_activity` columns.
2. The `internal/seed` package: parse `bookings.yaml`, expand each `(activity, venue, sub_venue, hour)` to all 7 weekdays with `priority = wave index`, collision-guard, preflight the schema, and upsert via the Phase 3 `db.Store`.
3. The `seed-schedules` subcommand wired into `cmd/reboks/main.go`.

**Prerequisites (from earlier phases — must already exist):** `go.mod` at module `github.com/ShearesWeb/reboks-booking` (Phase 1); `internal/model` with `BookingSchedule`, `Facility`, `FacilityReboks` (Phase 1); `internal/db` with `Store`, `New`, `Close`, `FacilityIDByVenue`, `UpsertSchedule`, `HasColumn`, `ListReboksFacilities`, `ReadSchedules`, `ScheduleRow` (Phase 3). `gopkg.in/yaml.v3` and `github.com/jackc/pgx/v5` are already in `go.mod`.

**Fixtures (verified against the live yaml):** `bookings.yaml` has 41 booking entries across 4 waves (sizes 5/4/23/9). Expansion yields **92 distinct `(facility, hour)` rows → 644 total rows** (× 7 weekdays). There are **zero** real collisions today (a data coincidence the guard protects).

Copy `src/config/bookings.yaml` into the Go config location once at the start of Task 4 so the binary and tests have a stable path: `cp /Users/bytedance/shearesweb/reboks-booking/src/config/bookings.yaml /Users/bytedance/shearesweb/reboks-booking/config/bookings.yaml` (the `config/` dir is created by the catalog phase; create it here if absent).

---

### Task 1 — Intranet Liquibase migration: add `priority` + `reboks_activity`

This is the **only** file in this phase that lives in the **intranet** repo (`/Users/bytedance/shearesweb/intranet`). It is auto-discovered by `<includeAll path="table/facilities">` in all three master changelogs (verified in `db/changelogs/qa.changelog-master.xml:33`) — **no master-XML edit**. House style matches the sibling files `01.facilities.sql` and `02.booking-schedules.sql` exactly: `--liquibase formatted sql` header, `--changeset daniel:N`, `--comment:`, and per-changeset `--rollback`.

**Files:**
- `/Users/bytedance/shearesweb/intranet/db/changelogs/table/facilities/05.booking-schedules-priority.sql` (new)

**Interfaces:**
- Consumes: existing table `booking_schedules` (from `02.booking-schedules.sql`).
- Produces: columns `booking_schedules.priority SMALLINT NOT NULL DEFAULT 100`, `booking_schedules.reboks_activity TEXT` (nullable). (file: `db/changelogs/table/facilities/05.booking-schedules-priority.sql`)

**Steps:**

- [ ] Write the migration file `/Users/bytedance/shearesweb/intranet/db/changelogs/table/facilities/05.booking-schedules-priority.sql` with exactly this content:

```sql
--liquibase formatted sql

--changeset daniel:1
--comment: Wave priority for booking_schedules (lower fires first); REBOKS activity per row
ALTER TABLE booking_schedules ADD COLUMN priority SMALLINT NOT NULL DEFAULT 100;
ALTER TABLE booking_schedules ADD COLUMN reboks_activity TEXT;
--rollback ALTER TABLE booking_schedules DROP COLUMN IF EXISTS reboks_activity;
--rollback ALTER TABLE booking_schedules DROP COLUMN IF EXISTS priority;
```

- [ ] Verify the SQL is syntactically valid by applying it to a throwaway Postgres alongside the prior table DDL. Run:

```bash
docker rm -f reboks-mig-check >/dev/null 2>&1; \
docker run -d --name reboks-mig-check -e POSTGRES_PASSWORD=pw -p 55440:5432 postgres:16 >/dev/null && \
until docker exec reboks-mig-check pg_isready -U postgres >/dev/null 2>&1; do sleep 1; done && \
docker exec reboks-mig-check psql -U postgres -v ON_ERROR_STOP=1 -c \
  "CREATE TABLE booking_schedules (id SERIAL PRIMARY KEY, facility_id INTEGER NOT NULL, day_of_week SMALLINT NOT NULL, hour SMALLINT NOT NULL);" && \
grep -v '^--' /Users/bytedance/shearesweb/intranet/db/changelogs/table/facilities/05.booking-schedules-priority.sql | docker exec -i reboks-mig-check psql -U postgres -v ON_ERROR_STOP=1 && \
docker exec reboks-mig-check psql -U postgres -tAc \
  "SELECT column_name||':'||data_type||':'||is_nullable FROM information_schema.columns WHERE table_name='booking_schedules' AND column_name IN ('priority','reboks_activity') ORDER BY column_name;"; \
docker rm -f reboks-mig-check >/dev/null 2>&1
```

  Expected output (the last block prints, before cleanup):

```
priority:smallint:NO
reboks_activity:text:YES
```

- [ ] Commit in the intranet repo (separate from the reboks-booking commits). Run:

```bash
git -C /Users/bytedance/shearesweb/intranet add db/changelogs/table/facilities/05.booking-schedules-priority.sql && \
git -C /Users/bytedance/shearesweb/intranet commit -m "feat(facilities): add priority + reboks_activity to booking_schedules"
```

  Expected output: `1 file changed, 1 insertion(+)` (or similar; one new file committed).

---

### Task 2 — `seed.parseConfig` + types: parse bookings.yaml

Parse the yaml into Go structs. Only the fields the seed needs (`activity`, `venue`, `sub_venue`, `hours`); `remark`/`settings` are ignored. TDD with a small inline fixture first, then assert the full real file parses to 4 waves.

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/internal/seed/seed.go` (new)
- `/Users/bytedance/shearesweb/reboks-booking/internal/seed/seed_test.go` (new)

**Interfaces:**
- Consumes: `gopkg.in/yaml.v3`.
- Produces:
  - `type yamlBooking struct { Activity string \`yaml:"activity"\`; Venue string \`yaml:"venue"\`; SubVenue string \`yaml:"sub_venue"\`; Hours []string \`yaml:"hours"\` }`
  - `type yamlWave struct { Name string \`yaml:"name"\`; Bookings []yamlBooking \`yaml:"bookings"\` }`
  - `type yamlConfig struct { Waves []yamlWave \`yaml:"waves"\` }`
  - `func parseConfig(data []byte) (yamlConfig, error)`

**Steps:**

- [ ] Write the failing test `internal/seed/seed_test.go`:

```go
package seed

import "testing"

const sampleYAML = `
settings:
  fire_time: "09:00:00"
waves:
  - name: "Wave 1"
    bookings:
      - activity: "Stadium Field No 1 (Halls/RCs)"
        venue: "Kent Ridge - Stadium"
        sub_venue: "Stadium Field 1"
        hours: ["19:00", "20:00"]
        remark: "Sheares IHG Training"
  - name: "Wave 2"
    bookings:
      - activity: "Field (Halls/RCs) - After Hours (Start 9.30pm)"
        venue: "Kent Ridge - Multi-purpose Fields"
        sub_venue: "Multipurpose Field 2"
        hours: ["21:00", "22:00"]
        remark: "Sheares IHG Training"
`

func TestParseConfig(t *testing.T) {
	cfg, err := parseConfig([]byte(sampleYAML))
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	if len(cfg.Waves) != 2 {
		t.Fatalf("waves = %d, want 2", len(cfg.Waves))
	}
	b := cfg.Waves[0].Bookings[0]
	if b.Activity != "Stadium Field No 1 (Halls/RCs)" {
		t.Errorf("activity = %q", b.Activity)
	}
	if b.Venue != "Kent Ridge - Stadium" || b.SubVenue != "Stadium Field 1" {
		t.Errorf("venue/sub = %q / %q", b.Venue, b.SubVenue)
	}
	if len(b.Hours) != 2 || b.Hours[0] != "19:00" || b.Hours[1] != "20:00" {
		t.Errorf("hours = %v", b.Hours)
	}
}
```

- [ ] Run it; expect a build failure (no `parseConfig` / `yamlConfig` yet):

```bash
go test ./internal/seed/ -run TestParseConfig
```

  Expected output contains: `undefined: parseConfig` (build failed).

- [ ] Write the minimal implementation in `internal/seed/seed.go`:

```go
// Package seed performs the one-time port of bookings.yaml into the
// intranet booking_schedules table (priority + reboks_activity per row).
package seed

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

type yamlBooking struct {
	Activity string   `yaml:"activity"`
	Venue    string   `yaml:"venue"`
	SubVenue string   `yaml:"sub_venue"`
	Hours    []string `yaml:"hours"`
}

type yamlWave struct {
	Name     string        `yaml:"name"`
	Bookings []yamlBooking `yaml:"bookings"`
}

type yamlConfig struct {
	Waves []yamlWave `yaml:"waves"`
}

func parseConfig(data []byte) (yamlConfig, error) {
	var cfg yamlConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return yamlConfig{}, fmt.Errorf("parse bookings yaml: %w", err)
	}
	if len(cfg.Waves) == 0 {
		return yamlConfig{}, fmt.Errorf("parse bookings yaml: no waves")
	}
	return cfg, nil
}
```

- [ ] Run the test; expect pass:

```bash
go test ./internal/seed/ -run TestParseConfig
```

  Expected output: `ok  	github.com/ShearesWeb/reboks-booking/internal/seed`

- [ ] Add a test that the real file parses to exactly 4 waves of sizes 5/4/23/9. Append to `seed_test.go`:

```go
import (
	"os"
	"path/filepath"
)

func TestParseRealFile(t *testing.T) {
	path := filepath.Join("..", "..", "config", "bookings.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("config/bookings.yaml not present yet: %v", err)
	}
	cfg, err := parseConfig(data)
	if err != nil {
		t.Fatalf("parseConfig real: %v", err)
	}
	wantSizes := []int{5, 4, 23, 9}
	if len(cfg.Waves) != len(wantSizes) {
		t.Fatalf("waves = %d, want %d", len(cfg.Waves), len(wantSizes))
	}
	for i, w := range cfg.Waves {
		if len(w.Bookings) != wantSizes[i] {
			t.Errorf("wave %d bookings = %d, want %d", i, len(w.Bookings), wantSizes[i])
		}
	}
}
```

  Note: merge the two `import` blocks into one at the top of the file (`testing`, `os`, `path/filepath`) so the file compiles.

- [ ] Run both tests; expect pass (or `TestParseRealFile` SKIP if the file isn't copied yet — it gets copied in Task 4):

```bash
go test ./internal/seed/ -run 'TestParseConfig|TestParseRealFile' -v
```

  Expected output: `--- PASS: TestParseConfig` and `--- PASS: TestParseRealFile` (or `--- SKIP: TestParseRealFile`); final `ok`.

- [ ] Commit. Run:

```bash
git -C /Users/bytedance/shearesweb/reboks-booking add internal/seed/ && \
git -C /Users/bytedance/shearesweb/reboks-booking commit -m "feat(seed): parse bookings.yaml into wave/booking structs"
```

---

### Task 3 — `seed.expand`: weekday expansion (0..6) + collision guard

`expand` flattens the parsed config into one `plannedRow` per `(venue, sub_venue, day_of_week, hour)`. `priority = wave index` (0-based). Each `(activity, venue, sub_venue, hour)` from the yaml is replicated across **all 7 weekdays 0..6** (0 = Sunday, Go `time.Weekday` convention — see spec §5). The collision guard fires when two yaml entries map to the same `(venue, sub_venue, day, hour)` with a **different** `priority` or `reboks_activity`; identical duplicates are allowed (deduped silently).

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/internal/seed/seed.go` (edit)
- `/Users/bytedance/shearesweb/reboks-booking/internal/seed/seed_test.go` (edit)

**Interfaces:**
- Consumes: `yamlConfig` (Task 2).
- Produces:
  - `type plannedRow struct { Venue string; SubVenue string; DayOfWeek int; Hour int; Priority int; ReboksActivity string }`
  - `func expand(cfg yamlConfig) ([]plannedRow, error)`

**Steps:**

- [ ] Write the failing tests. Append to `internal/seed/seed_test.go`:

```go
func TestExpandWeekdaysAndPriority(t *testing.T) {
	cfg, err := parseConfig([]byte(sampleYAML))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := expand(cfg)
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	// 2 bookings, each 2 hours -> 4 (facility,hour) combos * 7 weekdays = 28
	if len(rows) != 28 {
		t.Fatalf("rows = %d, want 28", len(rows))
	}
	// Every weekday 0..6 present for the wave-1 19:00 Stadium slot.
	seen := map[int]bool{}
	for _, r := range rows {
		if r.Venue == "Kent Ridge - Stadium" && r.Hour == 19 {
			seen[r.DayOfWeek] = true
			if r.Priority != 0 {
				t.Errorf("stadium priority = %d, want 0", r.Priority)
			}
			if r.ReboksActivity != "Stadium Field No 1 (Halls/RCs)" {
				t.Errorf("stadium activity = %q", r.ReboksActivity)
			}
		}
		if r.Venue == "Kent Ridge - Multi-purpose Fields" && r.Priority != 1 {
			t.Errorf("mpf priority = %d, want 1", r.Priority)
		}
	}
	for d := 0; d <= 6; d++ {
		if !seen[d] {
			t.Errorf("weekday %d missing for stadium 19:00", d)
		}
	}
}

func TestExpandCollisionGuard(t *testing.T) {
	const collide = `
waves:
  - name: "Wave 1"
    bookings:
      - activity: "Activity A"
        venue: "V"
        sub_venue: "S"
        hours: ["19:00"]
        remark: "r"
  - name: "Wave 2"
    bookings:
      - activity: "Activity B"
        venue: "V"
        sub_venue: "S"
        hours: ["19:00"]
        remark: "r"
`
	cfg, err := parseConfig([]byte(collide))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := expand(cfg); err == nil {
		t.Fatal("expected collision error, got nil")
	}
}

func TestExpandIdenticalDuplicateOK(t *testing.T) {
	const dup = `
waves:
  - name: "Wave 1"
    bookings:
      - activity: "Activity A"
        venue: "V"
        sub_venue: "S"
        hours: ["19:00", "19:00"]
        remark: "r"
`
	cfg, err := parseConfig([]byte(dup))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := expand(cfg)
	if err != nil {
		t.Fatalf("identical dup should not collide: %v", err)
	}
	if len(rows) != 7 {
		t.Fatalf("rows = %d, want 7 (one hour x 7 days, deduped)", len(rows))
	}
}
```

- [ ] Run; expect build failure (`undefined: expand`):

```bash
go test ./internal/seed/ -run TestExpand
```

  Expected output contains: `undefined: expand`.

- [ ] Implement `plannedRow` + `expand` in `internal/seed/seed.go`. Add `"strconv"` and `"strings"` to imports:

```go
type plannedRow struct {
	Venue          string
	SubVenue       string
	DayOfWeek      int
	Hour           int
	Priority       int
	ReboksActivity string
}

// expand flattens the parsed config into one plannedRow per
// (venue, sub_venue, day_of_week 0..6, hour). priority = wave index (0-based).
// It fails loudly if two yaml entries map to the same (venue, sub_venue, day,
// hour) with a different priority or reboks_activity; identical duplicates are
// deduped silently.
func expand(cfg yamlConfig) ([]plannedRow, error) {
	type key struct {
		venue, subVenue string
		day, hour       int
	}
	seen := make(map[key]plannedRow)
	for wave, w := range cfg.Waves {
		for _, b := range w.Bookings {
			if b.Activity == "" || b.Venue == "" || b.SubVenue == "" {
				return nil, fmt.Errorf("wave %d (%q): empty activity/venue/sub_venue", wave, w.Name)
			}
			for _, hs := range b.Hours {
				hour, err := parseHour(hs)
				if err != nil {
					return nil, fmt.Errorf("wave %d %q: %w", wave, b.SubVenue, err)
				}
				for day := 0; day <= 6; day++ {
					k := key{b.Venue, b.SubVenue, day, hour}
					row := plannedRow{
						Venue:          b.Venue,
						SubVenue:       b.SubVenue,
						DayOfWeek:      day,
						Hour:           hour,
						Priority:       wave,
						ReboksActivity: b.Activity,
					}
					if prev, ok := seen[k]; ok {
						if prev.Priority != row.Priority || prev.ReboksActivity != row.ReboksActivity {
							return nil, fmt.Errorf(
								"collision at (%q / %q day=%d hour=%d): priority %d activity %q vs priority %d activity %q",
								k.venue, k.subVenue, k.day, k.hour,
								prev.Priority, prev.ReboksActivity, row.Priority, row.ReboksActivity)
						}
						continue // identical duplicate
					}
					seen[k] = row
				}
			}
		}
	}
	out := make([]plannedRow, 0, len(seen))
	for _, r := range seen {
		out = append(out, r)
	}
	return out, nil
}

// parseHour turns "19:00" / "9:00" into the integer start hour 19 / 9.
func parseHour(s string) (int, error) {
	part := s
	if i := strings.IndexByte(s, ':'); i >= 0 {
		part = s[:i]
	}
	h, err := strconv.Atoi(strings.TrimSpace(part))
	if err != nil {
		return 0, fmt.Errorf("bad hour %q: %w", s, err)
	}
	if h < 0 || h > 23 {
		return 0, fmt.Errorf("hour %d out of range 0..23", h)
	}
	return h, nil
}
```

- [ ] Run the expand tests; expect pass:

```bash
go test ./internal/seed/ -run TestExpand -v
```

  Expected output: `--- PASS: TestExpandWeekdaysAndPriority`, `--- PASS: TestExpandCollisionGuard`, `--- PASS: TestExpandIdenticalDuplicateOK`; final `ok`.

- [ ] Add a test asserting the real file expands to exactly 644 rows (92 × 7) with no collision. Append to `seed_test.go`:

```go
func TestExpandRealFileRowCount(t *testing.T) {
	path := filepath.Join("..", "..", "config", "bookings.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("config/bookings.yaml not present yet: %v", err)
	}
	cfg, err := parseConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := expand(cfg)
	if err != nil {
		t.Fatalf("real expand must not collide: %v", err)
	}
	if len(rows) != 644 {
		t.Fatalf("rows = %d, want 644 (92 distinct facility/hour x 7 weekdays)", len(rows))
	}
}
```

- [ ] Run the full seed package unit tests; expect pass (real-file test may SKIP until Task 4 copies the file):

```bash
go test ./internal/seed/ -v
```

  Expected output: all `--- PASS` (with `TestExpandRealFileRowCount` and `TestParseRealFile` either PASS or SKIP); final `ok`.

- [ ] Commit. Run:

```bash
git -C /Users/bytedance/shearesweb/reboks-booking add internal/seed/ && \
git -C /Users/bytedance/shearesweb/reboks-booking commit -m "feat(seed): expand to 7 weekdays with priority + collision guard"
```

---

### Task 4 — `seed.Run`: preflight, resolve facility IDs, upsert (with dockerized Postgres test)

`Run` is the contract entry point: read the yaml file, parse + expand, **preflight** (schema columns `priority`/`reboks_activity` exist via `store.HasColumn`; reboks facilities exist via `store.ListReboksFacilities`), resolve each row's `facility_id` via `store.FacilityIDByVenue`, then `store.UpsertSchedule` every row. Idempotent (DO UPDATE) — verified against a dockerized Postgres carrying the real intranet `booking_schedules` DDL **plus this phase's migration**.

First copy the yaml into the Go config location so `Run` and the real-file tests have a stable path.

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/config/bookings.yaml` (copied from `src/config/bookings.yaml`)
- `/Users/bytedance/shearesweb/reboks-booking/internal/seed/seed.go` (edit)
- `/Users/bytedance/shearesweb/reboks-booking/internal/seed/seed_db_test.go` (new — build-tagged `//go:build dbtest`)

**Interfaces:**
- Consumes: `db.New(ctx, dsn) (*db.Store, error)`, `(*db.Store).HasColumn(ctx, table, column) (bool, error)`, `(*db.Store).ListReboksFacilities(ctx) ([]model.Facility, error)`, `(*db.Store).FacilityIDByVenue(ctx, venue, subVenue) (int, error)`, `(*db.Store).UpsertSchedule(ctx, model.BookingSchedule) error`, `(*db.Store).ReadSchedules(ctx) ([]db.ScheduleRow, error)`, `model.BookingSchedule`, `model.Facility`, `model.FacilityReboks`.
- Produces: `func Run(ctx context.Context, store *db.Store, yamlPath string) error`.

**Steps:**

- [ ] Copy the yaml into the Go config dir (create the dir if needed). Run:

```bash
mkdir -p /Users/bytedance/shearesweb/reboks-booking/config && \
cp /Users/bytedance/shearesweb/reboks-booking/src/config/bookings.yaml \
   /Users/bytedance/shearesweb/reboks-booking/config/bookings.yaml && \
ls -l /Users/bytedance/shearesweb/reboks-booking/config/bookings.yaml
```

  Expected output: a single line showing `config/bookings.yaml` exists.

- [ ] Now the previously-skipping real-file unit tests should run. Confirm:

```bash
go test ./internal/seed/ -run 'TestParseRealFile|TestExpandRealFileRowCount' -v
```

  Expected output: `--- PASS: TestParseRealFile` and `--- PASS: TestExpandRealFileRowCount`; final `ok`.

- [ ] Implement `Run` in `internal/seed/seed.go`. Add imports `"context"` and `"os"`, plus the module packages:

```go
import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/model"
	"gopkg.in/yaml.v3"
)
```

  (Merge with the existing import block; drop any duplicates.) Then add:

```go
// Run performs the one-time seed: bookings.yaml -> booking_schedules.
// It preflights the schema (priority/reboks_activity columns + reboks
// facilities must exist), resolves facility ids, and upserts every expanded
// row. Safe to re-run (upsert DO UPDATE).
func Run(ctx context.Context, store *db.Store, yamlPath string) error {
	data, err := os.ReadFile(yamlPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", yamlPath, err)
	}
	cfg, err := parseConfig(data)
	if err != nil {
		return err
	}
	rows, err := expand(cfg)
	if err != nil {
		return err
	}

	// Preflight: migration columns present.
	for _, col := range []string{"priority", "reboks_activity"} {
		ok, err := store.HasColumn(ctx, "booking_schedules", col)
		if err != nil {
			return fmt.Errorf("preflight HasColumn %s: %w", col, err)
		}
		if !ok {
			return fmt.Errorf("preflight: booking_schedules.%s missing — run the intranet migration first", col)
		}
	}
	// Preflight: reboks facilities populated (run catalog + reconcile first).
	facs, err := store.ListReboksFacilities(ctx)
	if err != nil {
		return fmt.Errorf("preflight ListReboksFacilities: %w", err)
	}
	if len(facs) == 0 {
		return fmt.Errorf("preflight: no reboks facilities — run catalog + reconcile first")
	}

	// Resolve facility ids (cache lookups) then upsert.
	idCache := make(map[string]int)
	for _, r := range rows {
		ck := r.Venue + "\x00" + r.SubVenue
		fid, ok := idCache[ck]
		if !ok {
			fid, err = store.FacilityIDByVenue(ctx, r.Venue, r.SubVenue)
			if err != nil {
				return fmt.Errorf("resolve facility (%q / %q): %w", r.Venue, r.SubVenue, err)
			}
			idCache[ck] = fid
		}
		if err := store.UpsertSchedule(ctx, model.BookingSchedule{
			FacilityID:     fid,
			DayOfWeek:      r.DayOfWeek,
			Hour:           r.Hour,
			Priority:       r.Priority,
			ReboksActivity: r.ReboksActivity,
		}); err != nil {
			return fmt.Errorf("upsert (%q / %q day=%d hour=%d): %w", r.Venue, r.SubVenue, r.DayOfWeek, r.Hour, err)
		}
	}
	return nil
}
```

- [ ] Verify the package compiles (and `model.FacilityReboks` import is actually used — it is referenced by `model` types only; remove the `model` import if `go vet` flags it unused, but `model.BookingSchedule` keeps it used):

```bash
go build ./internal/seed/
```

  Expected output: no output (exit 0).

- [ ] Write the dockerized-Postgres integration test `internal/seed/seed_db_test.go`. It is build-tagged so unit runs stay fast; it builds a **self-contained** schema (enum + facilities + the real `booking_schedules` DDL + this phase's migration columns), seeds two reboks facilities, runs `Run` twice, and asserts convergence + a sample row:

```go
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
```

  This is a real dockerized-Postgres test: it stands up a container whose schema has the migration columns but **zero** facilities, so `store.ListReboksFacilities` returns empty and `seed.Run`'s preflight returns the `no reboks facilities` error (implemented in the `Run` step above). The collision/expand unit tests and `TestRunIdempotent` stay as-is.

- [ ] Run the DB tests (requires Docker; the `dbtest` tag gates them). The preflight guard test should fail FIRST if `Run` does not yet return the `no reboks facilities` error — it passes once the preflight (implemented in the `Run` step above) is in place. Run:

```bash
go test -tags dbtest ./internal/seed/ -run 'TestRunIdempotent|TestRunPreflightNoReboksFacilities' -v -timeout 240s
```

  Expected output: `--- PASS: TestRunIdempotent` and `--- PASS: TestRunPreflightNoReboksFacilities`; final `ok`.

- [ ] Run the fast unit suite once more to confirm nothing regressed:

```bash
go test ./internal/seed/ -v
```

  Expected output: all `--- PASS`; final `ok`.

- [ ] Commit. Run:

```bash
git -C /Users/bytedance/shearesweb/reboks-booking add internal/seed/ config/bookings.yaml && \
git -C /Users/bytedance/shearesweb/reboks-booking commit -m "feat(seed): Run with preflight, id resolve, idempotent upsert + dockerized PG test"
```

---

### Task 5 — Wire `seed-schedules` into `cmd/reboks/main.go`

Add the `seed-schedules` subcommand. Per the contract it uses a dedicated `flag.NewFlagSet`, loads `DATABASE_URL` via `config.LoadEnv`, opens the `db.Store`, and calls `seed.Run`. The default yaml path is `config/bookings.yaml` with a `--file` override.

**Files:**
- `/Users/bytedance/shearesweb/reboks-booking/cmd/reboks/main.go` (edit — the subcommand switch already exists from Phase 1/earlier; add the `seed-schedules` case)
- `/Users/bytedance/shearesweb/reboks-booking/cmd/reboks/main_test.go` (edit/new — add an args-parse test for the subcommand)

**Interfaces:**
- Consumes: `config.LoadEnv() (config.Env, error)` (field `DatabaseURL`), `db.New(ctx, dsn) (*db.Store, error)`, `seed.Run(ctx, store, yamlPath) error`.
- Produces: `func runSeedSchedules(ctx context.Context, args []string) error`; subcommand `seed-schedules` reachable from the Phase 3 canonical `main()` dispatch.

**Steps:**

- [ ] Read the current `cmd/reboks/main.go` to find the subcommand dispatch switch (the canonical `main()` from Phase 3):

```bash
sed -n '1,200p' /Users/bytedance/shearesweb/reboks-booking/cmd/reboks/main.go
```

  Expected: the canonical `switch` over `os.Args[1]` from Phase 3, which already owns the single `ctx`, the `Asia/Singapore` startup assert, and a `case "seed-schedules": err = runSeedSchedules(ctx, os.Args[2:])` line delegating to the function THIS task defines. This task only ADDS the `runSeedSchedules` function; it does NOT redefine `main()`.

- [ ] Add the `runSeedSchedules` function (the `case "seed-schedules":` already exists in the Phase 3 canonical `main`). Insert this function (adjust import block to include `flag`, `context`, `log`, `github.com/ShearesWeb/reboks-booking/internal/config`, `.../internal/db`, `.../internal/seed` if not already present). It takes `ctx` from `main` — do NOT create an internal `context.Background()`:

```go
func runSeedSchedules(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("seed-schedules", flag.ContinueOnError)
	file := fs.String("file", "config/bookings.yaml", "path to bookings.yaml")
	if err := fs.Parse(args); err != nil {
		return err
	}
	env, err := config.LoadEnv()
	if err != nil {
		return err
	}
	store, err := db.New(ctx, env.DatabaseURL)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := seed.Run(ctx, store, *file); err != nil {
		return err
	}
	log.Println("seed-schedules: booking_schedules seeded from", *file)
	return nil
}
```

  The dispatch case is already present in the Phase 3 canonical `main` (and the usage string already lists `seed-schedules`):

```go
	case "seed-schedules":
		err = runSeedSchedules(ctx, os.Args[2:])
```

- [ ] Add/extend `cmd/reboks/main_test.go` with a flag-parse test (no DB; just verifies the flagset and default path). If `runSeedSchedules` opens DB before parsing, refactor so a small pure helper parses flags. Otherwise test the flagset directly:

```go
package main

import (
	"flag"
	"testing"
)

func TestSeedSchedulesDefaultFile(t *testing.T) {
	fs := flag.NewFlagSet("seed-schedules", flag.ContinueOnError)
	file := fs.String("file", "config/bookings.yaml", "path to bookings.yaml")
	if err := fs.Parse([]string{}); err != nil {
		t.Fatal(err)
	}
	if *file != "config/bookings.yaml" {
		t.Errorf("default file = %q, want config/bookings.yaml", *file)
	}
	if err := fs.Parse([]string{"--file", "/tmp/x.yaml"}); err != nil {
		t.Fatal(err)
	}
	if *file != "/tmp/x.yaml" {
		t.Errorf("override file = %q", *file)
	}
}
```

- [ ] Build the whole binary and run the cmd test:

```bash
go build ./cmd/reboks/ && go test ./cmd/reboks/ -run TestSeedSchedules -v
```

  Expected output: build succeeds (no output) then `--- PASS: TestSeedSchedulesDefaultFile`; final `ok`.

- [ ] Smoke the dispatch wiring: invoking with no DB env should reach the subcommand and fail at `LoadEnv`/`db.New`, not at "unknown subcommand". Run:

```bash
DATABASE_URL= go run ./cmd/reboks seed-schedules 2>&1 | head -3
```

  Expected output: an error from env/DB layer (e.g. `seed-schedules: ... DATABASE_URL` or a connection error) — **not** a usage/"unknown command" message. (Exact text depends on Phase 2 `LoadEnv`; the point is the subcommand routed correctly.)

- [ ] Run the full module test suite to confirm nothing regressed:

```bash
go test ./...
```

  Expected output: `ok` for each package (DB-tagged tests excluded without `-tags dbtest`).

- [ ] Commit. Run:

```bash
git -C /Users/bytedance/shearesweb/reboks-booking add cmd/reboks/ && \
git -C /Users/bytedance/shearesweb/reboks-booking commit -m "feat(cmd): wire seed-schedules subcommand"
```

---

### Phase 4 done — checklist

- [ ] Intranet migration `05.booking-schedules-priority.sql` committed in the **intranet** repo (separate from reboks-booking commits), auto-discovered by `includeAll`, verified to add `priority SMALLINT NOT NULL DEFAULT 100` + `reboks_activity TEXT`.
- [ ] `internal/seed`: `parseConfig`, `expand` (7 weekdays 0..6, priority = wave index, collision guard), `Run` (preflight `HasColumn` + `ListReboksFacilities`, resolve ids, idempotent upsert).
- [ ] Real `bookings.yaml` expands to exactly **644 rows** (92 × 7) with zero collisions (unit-asserted).
- [ ] Dockerized-Postgres test proves idempotent re-run (DO UPDATE) against the real `booking_schedules` DDL + this migration.
- [ ] `seed-schedules` subcommand wired into `cmd/reboks/main.go` with `--file` flag.

---

## Phase 5 — live-fire book + facility_bookings write

This phase ports the TS fire orchestration (`bot.ts`, `src/scheduler/timer.ts`) to `internal/booking`, fixing the known dry-run bug (TS clears the live cart at `bot.ts:326` *before* the dry-run guard at line 364 — we never clear/checkout/write in dry-run). All date and fire math is pinned to `Asia/Singapore`. Tests are pure: no network, no DB, no chromedp. We exercise the network-touching `Run` body only through a fake `searcher` that records mutating calls, so the dry-run contract is asserted directly.

**Contract notes for this phase:** `Run` takes `s config.Settings` and `ix *config.CatalogIndex` (the CONTRACT line abbreviates these as `Settings` / `*config.CatalogIndex`; we use the fully-qualified package types). The CONTRACT's `WaitUntil(ctx, target)` and `FireTimestamp(now, fireTime)` are honored verbatim. `keepalive` is an unexported helper `startKeepalive` returning a stop func (the CONTRACT lists "keepalive" descriptively, not as an exported symbol).

Prerequisite: `go.mod` exists with module `github.com/ShearesWeb/reboks-booking`, and packages `internal/model`, `internal/config`, `internal/db`, `internal/reboks`, `internal/notify`, `internal/auth` already compile (earlier phases). If `golang.org/x/sync` is not yet a dependency, Task 6 adds it.

---

### Task 1 — timer math: `CalcTargetDate`, `EnumerateDateWindow` (SGT), `sgt()` helper

**Files**
- `internal/booking/timer.go` (new)
- `internal/booking/timer_test.go` (new)

**Interfaces**
- Consumes: nothing.
- Produces:
  - `func sgt() *time.Location`
  - `func CalcTargetDate(now time.Time, windowDays int) time.Time`
  - `func EnumerateDateWindow(target time.Time, rangeDays int) []time.Time`

**Steps**

- [ ] Create the package dir: `mkdir -p internal/booking`
- [ ] Write the failing test `internal/booking/timer_test.go`:

```go
package booking

import (
	"testing"
	"time"
)

func TestCalcTargetDate_addsWindowDaysAtSGTMidnight(t *testing.T) {
	loc := sgt()
	// 2026-05-24 14:37 SGT -> +62 days -> 2026-07-25 00:00 SGT
	now := time.Date(2026, 5, 24, 14, 37, 12, 0, loc)
	got := CalcTargetDate(now, 62)
	want := time.Date(2026, 7, 25, 0, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("CalcTargetDate = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
	if got.Location().String() != "Asia/Singapore" {
		t.Fatalf("location = %s, want Asia/Singapore", got.Location())
	}
}

func TestCalcTargetDate_normalizesUTCInputToSGTWallClock(t *testing.T) {
	// 2026-05-24 23:30 UTC == 2026-05-25 07:30 SGT, so target is +62 from the 25th.
	now := time.Date(2026, 5, 24, 23, 30, 0, 0, time.UTC)
	got := CalcTargetDate(now, 62)
	want := time.Date(2026, 7, 26, 0, 0, 0, 0, sgt())
	if !got.Equal(want) {
		t.Fatalf("CalcTargetDate(UTC) = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
}

func TestEnumerateDateWindow_oldestFirstTargetLast(t *testing.T) {
	loc := sgt()
	target := time.Date(2026, 7, 10, 0, 0, 0, 0, loc)
	dates := EnumerateDateWindow(target, 7)
	if len(dates) != 7 {
		t.Fatalf("len = %d, want 7", len(dates))
	}
	if got := dates[0].Format("2006-01-02"); got != "2026-07-04" {
		t.Fatalf("dates[0] = %s, want 2026-07-04", got)
	}
	if got := dates[6].Format("2006-01-02"); got != "2026-07-10" {
		t.Fatalf("dates[6] = %s, want 2026-07-10", got)
	}
}

func TestEnumerateDateWindow_rangeOneIsJustTarget(t *testing.T) {
	target := time.Date(2026, 7, 10, 0, 0, 0, 0, sgt())
	dates := EnumerateDateWindow(target, 1)
	if len(dates) != 1 || dates[0].Format("2006-01-02") != "2026-07-10" {
		t.Fatalf("got %v, want single 2026-07-10", dates)
	}
}
```

- [ ] Run it and watch it fail to compile (no implementation yet):
  `go test ./internal/booking/ -run 'TestCalcTargetDate|TestEnumerateDateWindow' 2>&1 | head`
  Expected: `undefined: sgt`, `undefined: CalcTargetDate`, `undefined: EnumerateDateWindow`.
- [ ] Write the minimal implementation `internal/booking/timer.go`:

```go
package booking

import (
	"time"
)

// sgt returns the Asia/Singapore location. The whole booking domain pins this
// zone so a UTC container does not shift the target date or fire wall-clock.
func sgt() *time.Location {
	loc, err := time.LoadLocation("Asia/Singapore")
	if err != nil {
		// SGT has no DST; a fixed +08:00 zone is an exact substitute if the
		// tzdata is missing from the image.
		return time.FixedZone("Asia/Singapore", 8*60*60)
	}
	return loc
}

// CalcTargetDate returns local SGT midnight of (today + windowDays). today is
// derived from now interpreted in SGT, so callers may pass any zone.
func CalcTargetDate(now time.Time, windowDays int) time.Time {
	loc := sgt()
	t := now.In(loc).AddDate(0, 0, windowDays)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// EnumerateDateWindow returns rangeDays consecutive SGT midnights ending at
// target (inclusive), oldest first. For rangeDays=7 the result is
// [target-6 .. target].
func EnumerateDateWindow(target time.Time, rangeDays int) []time.Time {
	loc := sgt()
	t := target.In(loc)
	dates := make([]time.Time, 0, rangeDays)
	for i := rangeDays - 1; i >= 0; i-- {
		d := t.AddDate(0, 0, -i)
		dates = append(dates, time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc))
	}
	return dates
}
```

- [ ] Run it and watch it pass:
  `go test ./internal/booking/ -run 'TestCalcTargetDate|TestEnumerateDateWindow'`
  Expected: `ok  	github.com/ShearesWeb/reboks-booking/internal/booking`.
- [ ] Commit: `git add internal/booking/timer.go internal/booking/timer_test.go && git commit -m "booking: SGT target-date + date-window math"`

---

### Task 2 — `FireTimestamp` (SGT today at HH:MM:SS)

**Files**
- `internal/booking/timer.go` (edit)
- `internal/booking/timer_test.go` (edit)

**Interfaces**
- Consumes: `sgt()` (Task 1).
- Produces: `func FireTimestamp(now time.Time, fireTime string) time.Time`

**Steps**

- [ ] Append the failing test to `internal/booking/timer_test.go`:

```go
func TestFireTimestamp_todaySGTAtHHMMSS(t *testing.T) {
	loc := sgt()
	now := time.Date(2026, 6, 22, 3, 14, 59, 123, loc)
	got := FireTimestamp(now, "09:00:00")
	want := time.Date(2026, 6, 22, 9, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("FireTimestamp = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
}

func TestFireTimestamp_usesSGTCalendarDayFromUTCNow(t *testing.T) {
	// 2026-06-22 18:00 UTC == 2026-06-23 02:00 SGT -> fire is the 23rd 09:00 SGT.
	now := time.Date(2026, 6, 22, 18, 0, 0, 0, time.UTC)
	got := FireTimestamp(now, "09:00:00")
	want := time.Date(2026, 6, 23, 9, 0, 0, 0, sgt())
	if !got.Equal(want) {
		t.Fatalf("FireTimestamp(UTC) = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
}

func TestFireTimestamp_handlesNoonString(t *testing.T) {
	now := time.Date(2026, 6, 22, 1, 0, 0, 0, sgt())
	got := FireTimestamp(now, "12:00:00")
	if got.Hour() != 12 || got.Minute() != 0 || got.Second() != 0 {
		t.Fatalf("got %02d:%02d:%02d, want 12:00:00", got.Hour(), got.Minute(), got.Second())
	}
}
```

- [ ] Run it, watch it fail:
  `go test ./internal/booking/ -run TestFireTimestamp 2>&1 | head`
  Expected: `undefined: FireTimestamp`.
- [ ] Add to `internal/booking/timer.go` (add `"strconv"` and `"strings"` to the import block):

```go
// FireTimestamp returns the SGT wall-clock instant of today (the SGT calendar
// day of now) at fireTime ("HH:MM:SS"). A bad string falls back to 09:00:00.
func FireTimestamp(now time.Time, fireTime string) time.Time {
	loc := sgt()
	n := now.In(loc)
	h, m, s := 9, 0, 0
	parts := strings.Split(fireTime, ":")
	if len(parts) == 3 {
		if v, err := strconv.Atoi(parts[0]); err == nil {
			h = v
		}
		if v, err := strconv.Atoi(parts[1]); err == nil {
			m = v
		}
		if v, err := strconv.Atoi(parts[2]); err == nil {
			s = v
		}
	}
	return time.Date(n.Year(), n.Month(), n.Day(), h, m, s, 0, loc)
}
```

- [ ] Run it, watch it pass:
  `go test ./internal/booking/ -run TestFireTimestamp`
  Expected: `ok`.
- [ ] Commit: `git add internal/booking/timer.go internal/booking/timer_test.go && git commit -m "booking: FireTimestamp at SGT HH:MM:SS"`

---

### Task 3 — `WaitUntil` (coarse sleep to T-200ms, then busy-spin) + ctx cancel

**Files**
- `internal/booking/timer.go` (edit)
- `internal/booking/timer_test.go` (edit)

**Interfaces**
- Consumes: nothing.
- Produces: `func WaitUntil(ctx context.Context, target time.Time)`

**Steps**

- [ ] Append the failing test (add `"context"` to the test import block):

```go
func TestWaitUntil_returnsImmediatelyWhenPast(t *testing.T) {
	start := time.Now()
	WaitUntil(context.Background(), start.Add(-time.Second))
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("returned in %s, want immediate for past target", elapsed)
	}
}

func TestWaitUntil_blocksUntilTarget(t *testing.T) {
	start := time.Now()
	target := start.Add(150 * time.Millisecond)
	WaitUntil(context.Background(), target)
	elapsed := time.Since(start)
	if elapsed < 140*time.Millisecond {
		t.Fatalf("returned too early after %s, want >= ~150ms", elapsed)
	}
	if elapsed > 400*time.Millisecond {
		t.Fatalf("returned too late after %s", elapsed)
	}
}

func TestWaitUntil_returnsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	WaitUntil(ctx, start.Add(10*time.Second))
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("did not honor cancel; waited %s", elapsed)
	}
}
```

- [ ] Run it, watch it fail:
  `go test ./internal/booking/ -run TestWaitUntil 2>&1 | head`
  Expected: `undefined: WaitUntil`.
- [ ] Add to `internal/booking/timer.go` (add `"context"` to the import block):

```go
// WaitUntil blocks until target, or until ctx is cancelled, whichever first.
// It coarse-sleeps to T-200ms, then CPU busy-spins the final stretch for
// millisecond fire precision (the slot race is won on milliseconds).
func WaitUntil(ctx context.Context, target time.Time) {
	const spin = 200 * time.Millisecond
	remaining := time.Until(target)
	if remaining <= 0 {
		return
	}
	if remaining > spin {
		select {
		case <-time.After(remaining - spin):
		case <-ctx.Done():
			return
		}
	}
	for time.Now().Before(target) {
		select {
		case <-ctx.Done():
			return
		default:
		}
	}
}
```

- [ ] Run it, watch it pass:
  `go test ./internal/booking/ -run TestWaitUntil`
  Expected: `ok`.
- [ ] Commit: `git add internal/booking/timer.go internal/booking/timer_test.go && git commit -m "booking: WaitUntil coarse-sleep then busy-spin, ctx-aware"`

---

### Task 4 — schedule grouping by (facility, reboks_activity), priority-ordered hour sets

**Files**
- `internal/booking/group.go` (new)
- `internal/booking/group_test.go` (new)

**Interfaces**
- Consumes: `db.ScheduleRow{FacilityID int; Venue string; SubVenue string; DayOfWeek int; Hour int; Priority int; ReboksActivity string}`.
- Produces:
  - `type bookingGroup struct { FacilityID int; Venue string; SubVenue string; ReboksActivity string; Priority int; Hours map[int]bool }`
  - `func groupSchedules(rows []db.ScheduleRow) []bookingGroup`

**Steps**

- [ ] Write the failing test `internal/booking/group_test.go`:

```go
package booking

import (
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/db"
)

func TestGroupSchedules_collapsesHoursPerFacilityActivity(t *testing.T) {
	rows := []db.ScheduleRow{
		// Field 1 daytime, priority 0, hours 19 & 20 across two weekdays.
		{FacilityID: 1, Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", DayOfWeek: 1, Hour: 19, Priority: 0, ReboksActivity: "Stadium Field No 1 (Halls/RCs)"},
		{FacilityID: 1, Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", DayOfWeek: 2, Hour: 19, Priority: 0, ReboksActivity: "Stadium Field No 1 (Halls/RCs)"},
		{FacilityID: 1, Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", DayOfWeek: 1, Hour: 20, Priority: 0, ReboksActivity: "Stadium Field No 1 (Halls/RCs)"},
		// Same facility, DIFFERENT activity (after-hours) -> separate group.
		{FacilityID: 1, Venue: "Kent Ridge - Stadium", SubVenue: "Stadium Field 1", DayOfWeek: 1, Hour: 21, Priority: 0, ReboksActivity: "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm"},
		// Lower-priority overflow court.
		{FacilityID: 9, Venue: "Kent Ridge - Sports Hall", SubVenue: "Squash 3", DayOfWeek: 1, Hour: 18, Priority: 3, ReboksActivity: "Squash Court 3 (Halls/RCs)"},
	}
	groups := groupSchedules(rows)

	if len(groups) != 3 {
		t.Fatalf("len(groups) = %d, want 3", len(groups))
	}
	// Priority ascending (0 fires first); ties broken deterministically.
	if groups[0].Priority != 0 || groups[len(groups)-1].Priority != 3 {
		t.Fatalf("groups not priority-ordered: %+v", groups)
	}
	// The daytime Field 1 group has exactly hours {19,20} (dedup across weekdays).
	var daytime *bookingGroup
	for i := range groups {
		if groups[i].FacilityID == 1 && groups[i].ReboksActivity == "Stadium Field No 1 (Halls/RCs)" {
			daytime = &groups[i]
		}
	}
	if daytime == nil {
		t.Fatal("daytime Field 1 group missing")
	}
	if len(daytime.Hours) != 2 || !daytime.Hours[19] || !daytime.Hours[20] {
		t.Fatalf("daytime hours = %v, want {19,20}", daytime.Hours)
	}
	if daytime.Hours[21] {
		t.Fatal("after-hours hour 21 leaked into the daytime group")
	}
}

func TestGroupSchedules_stableOrderWithinSamePriority(t *testing.T) {
	rows := []db.ScheduleRow{
		{FacilityID: 5, Venue: "V", SubVenue: "B", Hour: 9, Priority: 2, ReboksActivity: "ActB"},
		{FacilityID: 4, Venue: "V", SubVenue: "A", Hour: 9, Priority: 2, ReboksActivity: "ActA"},
	}
	g1 := groupSchedules(rows)
	g2 := groupSchedules(rows)
	if len(g1) != 2 || len(g2) != 2 {
		t.Fatalf("len g1=%d g2=%d, want 2,2", len(g1), len(g2))
	}
	if g1[0].FacilityID != g2[0].FacilityID || g1[1].FacilityID != g2[1].FacilityID {
		t.Fatalf("ordering not stable: %v vs %v", g1, g2)
	}
}
```

- [ ] Run it, watch it fail:
  `go test ./internal/booking/ -run TestGroupSchedules 2>&1 | head`
  Expected: `undefined: groupSchedules` / `undefined: bookingGroup`.
- [ ] Write `internal/booking/group.go`:

```go
package booking

import (
	"sort"

	"github.com/ShearesWeb/reboks-booking/internal/db"
)

// bookingGroup is one (facility, reboks_activity) pair with its wanted START
// hours collapsed across all weekdays. The bot books any in-window slot whose
// start hour is in Hours, on every date in the window.
type bookingGroup struct {
	FacilityID     int
	Venue          string
	SubVenue       string
	ReboksActivity string
	Priority       int
	Hours          map[int]bool
}

// groupSchedules reduces ReadSchedules rows to per-(facility,activity) hour sets,
// ordered by Priority ascending (lower fires first) with a deterministic tie
// break on (FacilityID, ReboksActivity). The group's Priority is the minimum
// priority seen for that pair.
func groupSchedules(rows []db.ScheduleRow) []bookingGroup {
	type key struct {
		facilityID int
		activity   string
	}
	idx := map[key]*bookingGroup{}
	order := []key{}
	for _, r := range rows {
		k := key{r.FacilityID, r.ReboksActivity}
		g, ok := idx[k]
		if !ok {
			g = &bookingGroup{
				FacilityID:     r.FacilityID,
				Venue:          r.Venue,
				SubVenue:       r.SubVenue,
				ReboksActivity: r.ReboksActivity,
				Priority:       r.Priority,
				Hours:          map[int]bool{},
			}
			idx[k] = g
			order = append(order, k)
		}
		if r.Priority < g.Priority {
			g.Priority = r.Priority
		}
		g.Hours[r.Hour] = true
	}
	out := make([]bookingGroup, 0, len(order))
	for _, k := range order {
		out = append(out, *idx[k])
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		if out[i].FacilityID != out[j].FacilityID {
			return out[i].FacilityID < out[j].FacilityID
		}
		return out[i].ReboksActivity < out[j].ReboksActivity
	})
	return out
}
```

- [ ] Run it, watch it pass:
  `go test ./internal/booking/ -run TestGroupSchedules`
  Expected: `ok`.
- [ ] Commit: `git add internal/booking/group.go internal/booking/group_test.go && git commit -m "booking: group schedules by (facility,activity), priority-ordered hour sets"`

---

### Task 5 — in-window slot filter + per-hour `FacilityBooking` row generation

**Files**
- `internal/booking/rows.go` (new)
- `internal/booking/rows_test.go` (new)

**Interfaces**
- Consumes: `model.Slot{RowNum int; Venue string; SubVenue string; Date string; TimeFrom string; TimeTo string}`, `model.CartItem{Activity string; SubVenue string; Date string; TimeFrom string; TimeTo string}`, `model.FacilityBooking{FacilityID int; BookedDate time.Time; Hour int}`, `reboks.NormalizeHour(string) string`.
- Produces:
  - `func inWindowRows(slots []model.Slot, wantedHours map[int]bool) []model.Slot`
  - `func bookingRowsFromCart(items []model.CartItem, facilityIDByVenueSub map[string]int) ([]model.FacilityBooking, error)`

**Steps**

- [ ] Write the failing test `internal/booking/rows_test.go`:

```go
package booking

import (
	"testing"
	"time"
)

func TestInWindowRows_keepsOnlySlotsWhoseStartHourIsWanted(t *testing.T) {
	slots := []slotFixture{
		{Row: 1, From: "19:00", To: "20:00"},
		{Row: 2, From: "20:00", To: "21:00"},
		{Row: 3, From: "9:30 PM", To: "10:30 PM"}, // 21:30, not on the hour -> dropped
		{Row: 4, From: "7:00 AM", To: "8:00 AM"},  // 7:00, not wanted -> dropped
	}
	wanted := map[int]bool{19: true, 20: true, 21: true}
	got := inWindowRows(toModelSlots(slots), wanted)
	if len(got) != 2 {
		t.Fatalf("kept %d slots, want 2: %+v", len(got), got)
	}
	if got[0].RowNum != 1 || got[1].RowNum != 2 {
		t.Fatalf("kept rows %d,%d, want 1,2", got[0].RowNum, got[1].RowNum)
	}
}

func TestBookingRowsFromCart_onePerHourWithFacilityAndDate(t *testing.T) {
	items := []cartFixture{
		{SubVenue: "Stadium Field 1", Date: "2026-08-25", From: "19:00", To: "20:00"},
		{SubVenue: "Stadium Field 1", Date: "2026-08-25", From: "20:00", To: "21:00"},
		{SubVenue: "Whole USC Sport Halls", Date: "2026-08-25", From: "9:30 PM", To: "10:30 PM"}, // 21:30 -> hour 21
	}
	idByVenueSub := map[string]int{
		"Stadium Field 1":        1,
		"Whole USC Sport Halls":  7,
	}
	got, err := bookingRowsFromCart(toModelCart(items), idByVenueSub)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d rows, want 3", len(got))
	}
	want := time.Date(2026, 8, 25, 0, 0, 0, 0, sgt())
	for _, r := range got {
		if !r.BookedDate.Equal(want) {
			t.Fatalf("BookedDate = %s, want %s", r.BookedDate.Format(time.RFC3339), want.Format(time.RFC3339))
		}
	}
	if got[0].FacilityID != 1 || got[0].Hour != 19 {
		t.Fatalf("row0 = facility %d hour %d, want 1/19", got[0].FacilityID, got[0].Hour)
	}
	if got[2].FacilityID != 7 || got[2].Hour != 21 {
		t.Fatalf("row2 = facility %d hour %d, want 7/21", got[2].FacilityID, got[2].Hour)
	}
}

func TestBookingRowsFromCart_unknownSubVenueIsError(t *testing.T) {
	items := []cartFixture{{SubVenue: "Mystery Court", Date: "2026-08-25", From: "19:00", To: "20:00"}}
	_, err := bookingRowsFromCart(toModelCart(items), map[string]int{"Known": 1})
	if err == nil {
		t.Fatal("expected error for unknown sub-venue, got nil")
	}
}
```

- [ ] Add the fixture helpers in the same test file (kept separate from production code):

```go
type slotFixture struct {
	Row      int
	From, To string
}
type cartFixture struct {
	SubVenue, Date, From, To string
}

func toModelSlots(fs []slotFixture) []slot {
	out := make([]slot, len(fs))
	for i, f := range fs {
		out[i] = slot{RowNum: f.Row, TimeFrom: f.From, TimeTo: f.To}
	}
	return out
}
func toModelCart(fs []cartFixture) []cartItem {
	out := make([]cartItem, len(fs))
	for i, f := range fs {
		out[i] = cartItem{SubVenue: f.SubVenue, Date: f.Date, TimeFrom: f.From, TimeTo: f.To}
	}
	return out
}
```

  Note: `slot` and `cartItem` are type aliases for `model.Slot` / `model.CartItem` declared in `rows.go` (next step) so the test stays decoupled from the long import path.

- [ ] Run it, watch it fail:
  `go test ./internal/booking/ -run 'TestInWindowRows|TestBookingRowsFromCart' 2>&1 | head`
  Expected: `undefined: slot`, `undefined: inWindowRows`, `undefined: bookingRowsFromCart`.
- [ ] Write `internal/booking/rows.go`:

```go
package booking

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// Local aliases so tests and helpers avoid the long model import path.
type slot = model.Slot
type cartItem = model.CartItem

// startHour parses a normalized "H:MM" (reboks.NormalizeHour output, NOT
// zero-padded) into its integer start hour, and reports whether the slot starts
// exactly on the hour (MM == 00). Off-the-hour slots (e.g. 21:30 after-hours)
// are not bookable on the hour grid and are dropped by inWindowRows.
func startHour(timeStr string) (hour int, onHour bool) {
	norm := reboks.NormalizeHour(timeStr)
	parts := strings.SplitN(norm, ":", 2)
	if len(parts) != 2 {
		return 0, false
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, false
	}
	return h, parts[1] == "00"
}

// inWindowRows keeps only slots whose real start hour is on the hour AND is in
// wantedHours. A slot outside the window (a 7am or 9:30pm row) is never selected
// — this is the "book the real time, never a positional guess" guard from the TS
// bookVenue.
func inWindowRows(slots []model.Slot, wantedHours map[int]bool) []model.Slot {
	out := make([]model.Slot, 0, len(slots))
	for _, s := range slots {
		h, onHour := startHour(s.TimeFrom)
		if onHour && wantedHours[h] {
			out = append(out, s)
		}
	}
	return out
}

// bookingRowsFromCart turns secured cart items into one FacilityBooking per
// (facility, date, hour). BookedDate is SGT midnight of the item's ISO date;
// Hour is the slot's start hour. An item whose sub-venue is unknown is a hard
// error (we must not silently drop a secured booking from the DB write).
func bookingRowsFromCart(items []model.CartItem, facilityIDByVenueSub map[string]int) ([]model.FacilityBooking, error) {
	loc := sgt()
	out := make([]model.FacilityBooking, 0, len(items))
	for _, it := range items {
		fid, ok := facilityIDByVenueSub[it.SubVenue]
		if !ok {
			return nil, fmt.Errorf("bookingRowsFromCart: no facility id for sub-venue %q", it.SubVenue)
		}
		d, err := parseISODate(it.Date, loc)
		if err != nil {
			return nil, fmt.Errorf("bookingRowsFromCart: bad date %q: %w", it.Date, err)
		}
		h, onHour := startHour(it.TimeFrom)
		if !onHour {
			return nil, fmt.Errorf("bookingRowsFromCart: slot %q does not start on the hour", it.TimeFrom)
		}
		out = append(out, model.FacilityBooking{FacilityID: fid, BookedDate: d, Hour: h})
	}
	return out, nil
}
```

- [ ] Append the `parseISODate` helper to `internal/booking/timer.go` (it belongs with date math):

```go
// parseISODate parses "YYYY-MM-DD" as SGT midnight.
func parseISODate(iso string, loc *time.Location) (time.Time, error) {
	return time.ParseInLocation("2006-01-02", iso, loc)
}
```

- [ ] Run it, watch it pass:
  `go test ./internal/booking/ -run 'TestInWindowRows|TestBookingRowsFromCart'`
  Expected: `ok`.
- [ ] Commit: `git add internal/booking/rows.go internal/booking/rows_test.go internal/booking/timer.go && git commit -m "booking: in-window slot filter + per-hour FacilityBooking generation"`

---

### Task 6 — `searcher` seam + `startKeepalive` helper

**Files**
- `internal/booking/run.go` (new)
- `internal/booking/keepalive_test.go` (new)
- `go.mod` / `go.sum` (edit, if x/sync not yet present)

**Interfaces**
- Consumes: `reboks.Client` (concrete satisfies `searcher` structurally via methods `GetHTML`, `PostHTML`, `GetFullURL`, `AddToCart`, `GetCart`, `ClearCart`, `Checkout`; keepalive uses `Get`).
- Produces:
  - `type searcher interface { ... }`
  - `func startKeepalive(ctx context.Context, c *reboks.Client, intervalSeconds int) func()`

**Steps**

- [ ] Ensure x/sync is available (skip if already in go.mod):
  `go get golang.org/x/sync@latest`
  Expected: it resolves and updates go.mod/go.sum (CONTRACT pins x/sync as a dep).
- [ ] Write the failing test `internal/booking/keepalive_test.go`:

```go
package booking

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

func TestStartKeepalive_pingsThenStops(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	t.Setenv("REBOKS_BASE_URL", srv.URL)
	c := reboks.NewClient(map[string]string{})

	ctx, cancel := context.WithCancel(context.Background())
	// intervalSeconds=0 means "fast" in test mode: implementation treats <1s as
	// the literal interval via a millisecond floor (see note below).
	stop := startKeepalive(ctx, c, 0)
	time.Sleep(120 * time.Millisecond)
	stop()
	cancel()

	got := atomic.LoadInt32(&hits)
	if got < 1 {
		t.Fatalf("keepalive never pinged (hits=%d)", got)
	}
	after := atomic.LoadInt32(&hits)
	time.Sleep(120 * time.Millisecond)
	if atomic.LoadInt32(&hits) != after {
		t.Fatal("keepalive kept pinging after stop()")
	}
}
```

  Note: the reboks client honors the `REBOKS_BASE_URL` env override (Phase 2), so this test points the client at the httptest server via `t.Setenv("REBOKS_BASE_URL", srv.URL)`. The keepalive ping path is `/home` (matches `src/scheduler/timer.ts:67`).

- [ ] Run it, watch it fail:
  `go test ./internal/booking/ -run TestStartKeepalive 2>&1 | head`
  Expected: `undefined: startKeepalive`.
- [ ] Write `internal/booking/run.go` (the `searcher` seam + keepalive; `Run` body comes in Task 8):

```go
package booking

import (
	"context"
	"net/url"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// searcher is the subset of *reboks.Client the fire path uses. Splitting it out
// lets tests inject a fake that records every mutating call, so the --dry-run
// contract (no ClearCart, no Checkout, no AddToCart) is asserted directly.
type searcher interface {
	GetHTML(path string) (string, error)
	PostHTML(path string, form url.Values) (string, error)
	GetFullURL(rawurl string) ([]byte, error)
	AddToCart(resultRows, params string) (bool, error)
	GetCart() ([]model.CartItem, error)
	ClearCart() (int, error)
	Checkout(remark string) (success bool, err error)
}

// startKeepalive GETs /home every intervalSeconds while waiting for fire time,
// keeping the CodeIgniter session warm. Returns a stop func; the goroutine also
// exits on ctx cancel. An interval < 1s is floored to 50ms (test mode).
func startKeepalive(ctx context.Context, c *reboks.Client, intervalSeconds int) func() {
	d := time.Duration(intervalSeconds) * time.Second
	if d < time.Second {
		d = 50 * time.Millisecond
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(d)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-t.C:
				_, _ = c.Get("/home")
			}
		}
	}()
	var once bool
	return func() {
		if !once {
			once = true
			close(done)
		}
	}
}
```

- [ ] Run it, watch it pass:
  `go test ./internal/booking/ -run TestStartKeepalive`
  Expected: `ok`.
- [ ] Commit: `git add internal/booking/run.go internal/booking/keepalive_test.go go.mod go.sum && git commit -m "booking: searcher seam + /home keepalive goroutine"`

---

### Task 7 — dry-run guard via fake searcher (asserts no mutating calls)

**Files**
- `internal/booking/fire.go` (new)
- `internal/booking/fire_test.go` (new)

**Interfaces**
- Consumes: `searcher` (Task 6), `reboks.IsCaptchaPage`, `reboks.ParseSearchResults`, `notify.CaptchaSolver`.
- Produces:
  - `func fireGroup(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL, fallbackParams string, wanted map[int]bool, dryRun bool) (added bool, err error)`

This factors the TS `bookVenue` body so dry-run is testable in isolation. The full burst orchestration in `Run` (Task 8) calls this.

**Steps**

- [ ] Write the failing test `internal/booking/fire_test.go`:

```go
package booking

import (
	"context"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

// fakeSearcher records mutating calls; GetHTML returns a canned search page.
type fakeSearcher struct {
	searchHTML  string
	addCalls    int32
	cartCalls   int32
	clearCalls  int32
	checkoutN   int32
}

func (f *fakeSearcher) GetHTML(path string) (string, error) { return f.searchHTML, nil }
func (f *fakeSearcher) PostHTML(path string, form url.Values) (string, error) {
	return f.searchHTML, nil
}
func (f *fakeSearcher) GetFullURL(rawurl string) ([]byte, error) { return []byte{}, nil }
func (f *fakeSearcher) AddToCart(result, params string) (bool, error) {
	atomic.AddInt32(&f.addCalls, 1)
	return true, nil
}
func (f *fakeSearcher) GetCart() ([]model.CartItem, error) {
	atomic.AddInt32(&f.cartCalls, 1)
	return nil, nil
}
func (f *fakeSearcher) ClearCart() (int, error) {
	atomic.AddInt32(&f.clearCalls, 1)
	return 0, nil
}
func (f *fakeSearcher) Checkout(remark string) (bool, error) {
	atomic.AddInt32(&f.checkoutN, 1)
	return true, nil
}

// noopSolver satisfies notify.CaptchaSolver; never invoked when no captcha page.
type noopSolver struct{}

func (noopSolver) Solve(ctx context.Context) (string, error) { return "", nil }
func (noopSolver) Invalidate(code string)                    {}
func (noopSolver) Confirm(code string)                       {}

// A search page with one bookable 19:00 row (RowNum 1) and the params hidden field.
const oneRowSearchHTML = `<html><body>
<input type="hidden" id="params" value="732|260|9|2026-08-25|2026-08-25||5|73||"/>
<table><tr><td>1</td><td>Kent Ridge - Stadium</td><td>Stadium Field 1</td><td>Mon, 25 Aug 2026</td><td>7:00 PM</td><td>8:00 PM</td></tr></table>
</body></html>`

func TestFireGroup_dryRunDoesNotAddToCart(t *testing.T) {
	f := &fakeSearcher{searchHTML: oneRowSearchHTML}
	added, err := fireGroup(context.Background(), f, noopSolver{}, "/search?x=1", "fallback", map[int]bool{19: true}, true)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if added {
		t.Fatal("dry-run reported a booking added")
	}
	if n := atomic.LoadInt32(&f.addCalls); n != 0 {
		t.Fatalf("dry-run called AddToCart %d times, want 0", n)
	}
}

func TestFireGroup_liveAddsInWindowRow(t *testing.T) {
	f := &fakeSearcher{searchHTML: oneRowSearchHTML}
	added, err := fireGroup(context.Background(), f, noopSolver{}, "/search?x=1", "fallback", map[int]bool{19: true}, false)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !added {
		t.Fatal("live fire did not add the 19:00 row")
	}
	if n := atomic.LoadInt32(&f.addCalls); n != 1 {
		t.Fatalf("AddToCart called %d times, want 1", n)
	}
}

func TestFireGroup_noInWindowRowsSkips(t *testing.T) {
	f := &fakeSearcher{searchHTML: oneRowSearchHTML}
	// wanted hour 9 is not present in the page (only 19:00) -> nothing to add.
	added, err := fireGroup(context.Background(), f, noopSolver{}, "/search?x=1", "fallback", map[int]bool{9: true}, false)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if added {
		t.Fatal("reported added when no in-window rows")
	}
	if n := atomic.LoadInt32(&f.addCalls); n != 0 {
		t.Fatalf("AddToCart called %d times, want 0", n)
	}
}

// captchaThenResultsSearcher serves a captcha page (carrying a fresh
// csrf_test_name) on GET, captures the resubmit POST form, then returns the
// results page.
type captchaThenResultsSearcher struct {
	captchaHTML string
	resultsHTML string
	lastForm    url.Values
}

func (s *captchaThenResultsSearcher) GetHTML(path string) (string, error) { return s.captchaHTML, nil }
func (s *captchaThenResultsSearcher) PostHTML(path string, form url.Values) (string, error) {
	s.lastForm = form
	return s.resultsHTML, nil
}
func (s *captchaThenResultsSearcher) GetFullURL(rawurl string) ([]byte, error)      { return []byte{}, nil }
func (s *captchaThenResultsSearcher) AddToCart(result, params string) (bool, error) { return true, nil }
func (s *captchaThenResultsSearcher) GetCart() ([]model.CartItem, error)            { return nil, nil }
func (s *captchaThenResultsSearcher) ClearCart() (int, error)                       { return 0, nil }
func (s *captchaThenResultsSearcher) Checkout(remark string) (bool, error)          { return true, nil }

// codeSolver returns a fixed captcha code.
type codeSolver struct{ code string }

func (c codeSolver) Solve(ctx context.Context) (string, error) { return c.code, nil }
func (codeSolver) Invalidate(string)                           {}
func (codeSolver) Confirm(string)                              {}

func TestFireGroup_captchaResubmitCarriesFreshCSRF(t *testing.T) {
	s := &captchaThenResultsSearcher{
		captchaHTML: `<html><body>Solving Captcha
<input name="csrf_test_name" value="freshtok123">
<img src="/securimage/captcha_setup?x=1"></body></html>`,
		resultsHTML: oneRowSearchHTML,
	}
	if _, err := fireGroup(context.Background(), s, codeSolver{code: "AB12"}, "/search?x=1", "fallback", map[int]bool{19: true}, false); err != nil {
		t.Fatalf("err: %v", err)
	}
	if got := s.lastForm.Get("csrf_test_name"); got == "" {
		t.Fatal("resubmit POST body missing csrf_test_name")
	} else if got != "freshtok123" {
		t.Fatalf("csrf_test_name = %q, want the fresh token scraped from the captcha page", got)
	}
	if got := s.lastForm.Get("captcha_response"); got != "AB12" {
		t.Fatalf("captcha_response = %q, want AB12", got)
	}
}
```

- [ ] Run it, watch it fail:
  `go test ./internal/booking/ -run TestFireGroup 2>&1 | head`
  Expected: `undefined: fireGroup`.
- [ ] Write `internal/booking/fire.go`:

```go
package booking

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/notify"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

const (
	captchaRetries = 4
	addRetries     = 3
)

// lastSearchHTML holds the most recent search/captcha page HTML so the captcha
// solver's fetchImage closure can resolve the per-challenge image URL from the
// live page (the image is never a static path). htmlMu guards it.
var (
	lastSearchHTML string
	htmlMu         sync.Mutex
)

func setLastSearchHTML(h string) {
	htmlMu.Lock()
	lastSearchHTML = h
	htmlMu.Unlock()
}

// LastSearchHTML returns the most recent search/captcha page HTML, for the
// captcha solver's fetchImage closure (bound in cmd/reboks).
func LastSearchHTML() string {
	htmlMu.Lock()
	h := lastSearchHTML
	htmlMu.Unlock()
	return h
}

// searchWithCaptcha GETs searchURL; on a captcha page it solves via the shared
// solver and POSTs the resubmit (captcha resubmit is POST, per the INVARIANT),
// re-arming the solver on a still-captcha page. Returns parsed slots + the
// page's add-to-cart params token.
func searchWithCaptcha(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL string) (slots []reboksSlot, paramsToken string, err error) {
	html, err := sr.GetHTML(searchURL)
	if err != nil {
		return nil, "", err
	}
	setLastSearchHTML(html) // share the live page HTML with the captcha fetchImage closure
	for attempt := 1; attempt <= captchaRetries && reboks.IsCaptchaPage(html); attempt++ {
		code, serr := solver.Solve(ctx)
		if serr != nil {
			return nil, "", fmt.Errorf("captcha solve: %w", serr)
		}
		// CSRF rotates on the captcha page; scrape it fresh from the current page
		// HTML and include it in the resubmit POST body (INVARIANT).
		freshCSRF := reboks.ExtractCaptchaFormCSRF(html)
		form := url.Values{}
		form.Set("csrf_test_name", freshCSRF)
		form.Set("captcha_response", code)
		html, err = sr.PostHTML(searchURL, form)
		if err != nil {
			return nil, "", err
		}
		setLastSearchHTML(html) // refresh shared HTML so the next challenge re-fetches its image
		if reboks.IsCaptchaPage(html) {
			solver.Invalidate(code)
		} else {
			solver.Confirm(code)
		}
	}
	if reboks.IsCaptchaPage(html) {
		return nil, "", fmt.Errorf("captcha still present after %d retries", captchaRetries)
	}
	s, tok := reboks.ParseSearchResults(html)
	return s, tok, nil
}

type reboksSlot = slot // model.Slot alias from rows.go

// fireGroup searches one (booking,date), filters in-window rows, builds the
// add-to-cart `result` token, and (unless dryRun) AddToCart with 3x backoff.
// In dry-run it returns after the read-only search: NO AddToCart. Returns
// whether a non-empty add succeeded.
func fireGroup(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL, fallbackParams string, wanted map[int]bool, dryRun bool) (bool, error) {
	slots, serverParams, err := searchWithCaptcha(ctx, sr, solver, searchURL)
	if err != nil {
		return false, err
	}
	inWin := inWindowRows(slots, wanted)
	if len(inWin) == 0 {
		return false, nil
	}
	result := buildResultToken(inWin)
	if result == "" {
		return false, nil
	}
	if dryRun {
		// --dry-run contract: read-only search done; do not mutate cart.
		return false, nil
	}
	params := serverParams
	if params == "" {
		params = fallbackParams
	}
	var lastErr error
	for attempt := 1; attempt <= addRetries; attempt++ {
		ok, aerr := sr.AddToCart(result, params)
		if aerr == nil && ok {
			return true, nil
		}
		lastErr = aerr
		if attempt < addRetries {
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(time.Duration(1<<(attempt-1)) * time.Second):
			}
		}
	}
	if lastErr != nil {
		return false, lastErr
	}
	return false, nil
}

// buildResultToken joins the in-window slot RowNums into the pipe-delimited
// `result` field the add-to-cart URL expects (e.g. "1|2").
func buildResultToken(slots []reboksSlot) string {
	parts := make([]string, 0, len(slots))
	for _, s := range slots {
		parts = append(parts, strconv.Itoa(s.RowNum))
	}
	return strings.Join(parts, "|")
}
```

  Note: `notify.CaptchaSolver.Solve(ctx)` takes no html/client args — it fetches the captcha image via the `fetchImage` closure bound at solver construction (the notify phase's `NewCaptchaSolver(t, fetchImage)`), matching the CONTRACT `Solve(ctx) (string, error)`. The image is fetched **per-challenge from the live page HTML**: `searchWithCaptcha` records the latest search/captcha page via `setLastSearchHTML`, and the closure (bound in `cmd/reboks`) resolves+downloads the per-challenge image through `reboks.FetchCaptchaImage(c, booking.LastSearchHTML())`. There is no hardcoded image path.

- [ ] Run it, watch it pass:
  `go test ./internal/booking/ -run TestFireGroup`
  Expected: `ok`.
- [ ] Run the whole package to confirm nothing regressed:
  `go test ./internal/booking/`
  Expected: `ok`.
- [ ] Commit: `git add internal/booking/fire.go internal/booking/fire_test.go && git commit -m "booking: fireGroup search+filter+add with dry-run guard (no cart mutation)"`

---

### Task 8 — `Run`: pre-warm, wait, prime-then-burst, checkout, FB write (dry-run honored)

**Files**
- `internal/booking/run.go` (edit — add `Run`)
- `internal/booking/run_test.go` (new)

**Interfaces**
- Consumes: `db.Store.ReadSchedules`, `db.Store.InsertBooking`, `reboks.Client.SelectGroup/InitExclusiveSession/CSRF`, `reboks.BuildSearchURL`, `reboks.BuildParams`, `reboks.FormatDateHuman`, `config.CatalogIndex.Lookup`, `config.Settings`, `notify.CaptchaSolver`.
- Produces: `func Run(ctx context.Context, store *db.Store, c *reboks.Client, s config.Settings, ix *config.CatalogIndex, solver notify.CaptchaSolver, dryRun bool) error`

The test here is pure: it drives only the helper that maps a group+date to a search URL and the dry-run checkout/write gate, via the same fake `searcher`. The full `Run` wires real `*db.Store` and `*reboks.Client`, exercised manually (spec §9 "one live --dry-run fire").

**Steps**

- [ ] Write the failing test `internal/booking/run_test.go`:

```go
package booking

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestFinalize_dryRunSkipsCheckoutAndClear(t *testing.T) {
	f := &fakeSearcher{searchHTML: oneRowSearchHTML}
	rows, err := finalize(context.Background(), f, true /*dryRun*/, "remark", map[string]int{})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if rows != nil {
		t.Fatalf("dry-run produced %d booking rows, want nil", len(rows))
	}
	if n := atomic.LoadInt32(&f.clearCalls); n != 0 {
		t.Fatalf("dry-run called ClearCart %d times, want 0", n)
	}
	if n := atomic.LoadInt32(&f.cartCalls); n != 0 {
		t.Fatalf("dry-run called GetCart %d times, want 0", n)
	}
	if n := atomic.LoadInt32(&f.checkoutN); n != 0 {
		t.Fatalf("dry-run called Checkout %d times, want 0", n)
	}
}

func TestFinalize_liveCheckoutBuildsBookingRows(t *testing.T) {
	f := &checkoutSearcher{
		fakeSearcher: fakeSearcher{},
		cart: []model.CartItem{
			{SubVenue: "Stadium Field 1", Date: "2026-08-25", TimeFrom: "7:00 PM", TimeTo: "8:00 PM"},
		},
		ok: true,
	}
	rows, err := finalize(context.Background(), f, false /*dryRun*/, "remark", map[string]int{"Stadium Field 1": 1})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(rows) != 1 || rows[0].FacilityID != 1 || rows[0].Hour != 19 {
		t.Fatalf("rows = %+v, want one facility 1 hour 19", rows)
	}
	if atomic.LoadInt32(&f.checkoutN) != 1 {
		t.Fatal("Checkout not called once in live mode")
	}
}

func TestFinalize_liveCheckoutFailureNoRows(t *testing.T) {
	f := &checkoutSearcher{
		fakeSearcher: fakeSearcher{},
		cart:         []model.CartItem{{SubVenue: "Stadium Field 1", Date: "2026-08-25", TimeFrom: "7:00 PM", TimeTo: "8:00 PM"}},
		ok:           false, // checkout fails
	}
	rows, err := finalize(context.Background(), f, false, "remark", map[string]int{"Stadium Field 1": 1})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if rows != nil {
		t.Fatalf("checkout failure still produced %d rows", len(rows))
	}
}

// checkoutSearcher returns a fixed cart and a configurable checkout result.
type checkoutSearcher struct {
	fakeSearcher
	cart []model.CartItem
	ok   bool
}

func (c *checkoutSearcher) GetCart() ([]model.CartItem, error) {
	atomic.AddInt32(&c.cartCalls, 1)
	return c.cart, nil
}
func (c *checkoutSearcher) Checkout(remark string) (bool, error) {
	atomic.AddInt32(&c.checkoutN, 1)
	return c.ok, nil
}
```

- [ ] Run it, watch it fail:
  `go test ./internal/booking/ -run TestFinalize 2>&1 | head`
  Expected: `undefined: finalize`.
- [ ] Add `finalize` and `Run` to `internal/booking/run.go` (extend the import block with `"github.com/ShearesWeb/reboks-booking/internal/config"`, `"github.com/ShearesWeb/reboks-booking/internal/db"`, `"github.com/ShearesWeb/reboks-booking/internal/notify"`, `"golang.org/x/sync/semaphore"`, `"log"`):

```go
// finalize runs the post-fire step. In dry-run it is a strict no-op (no GetCart,
// no Checkout, no ClearCart, no DB rows) — fixing the TS bug where the live cart
// was cleared before the dry-run guard. In live mode it reads the cart, checks
// out, and on success returns the per-hour FacilityBooking rows to insert.
func finalize(ctx context.Context, sr searcher, dryRun bool, remark string, facilityIDByVenueSub map[string]int) ([]model.FacilityBooking, error) {
	if dryRun {
		return nil, nil
	}
	cart, err := sr.GetCart()
	if err != nil {
		return nil, fmt.Errorf("get cart: %w", err)
	}
	if len(cart) == 0 {
		return nil, nil
	}
	ok, err := sr.Checkout(remark)
	if err != nil {
		return nil, fmt.Errorf("checkout: %w", err)
	}
	if !ok {
		return nil, nil
	}
	return bookingRowsFromCart(cart, facilityIDByVenueSub)
}

// Run is the live-fire orchestration. Pre-warm is assumed done by the caller for
// auth (cookies already on c); here we SelectGroup + InitExclusiveSession, read
// and group schedules, wait for fire, then prime-then-burst per window date.
func Run(ctx context.Context, store *db.Store, c *reboks.Client, s config.Settings, ix *config.CatalogIndex, solver notify.CaptchaSolver, dryRun bool) error {
	// --- PRE-WARM ---
	if err := c.SelectGroup(s.GroupSID); err != nil {
		return fmt.Errorf("select group: %w", err)
	}
	if err := c.InitExclusiveSession(); err != nil {
		return fmt.Errorf("init exclusive session: %w", err)
	}

	rows, err := store.ReadSchedules(ctx)
	if err != nil {
		return fmt.Errorf("read schedules: %w", err)
	}
	groups := groupSchedules(rows)
	if len(groups) == 0 {
		return fmt.Errorf("no active reboks schedules to fire")
	}

	// facility id lookup by sub-venue, for the post-checkout FB write.
	facilityIDByVenueSub := map[string]int{}
	for _, g := range groups {
		facilityIDByVenueSub[g.SubVenue] = g.FacilityID
	}

	now := time.Now()
	target := CalcTargetDate(now, s.BookingWindowDays)
	window := EnumerateDateWindow(target, s.BookingRangeDays)
	log.Printf("target=%s window=%d dates", target.Format("2006-01-02"), len(window))

	// --- WAIT FOR FIRE ---
	stop := startKeepalive(ctx, c, s.KeepaliveIntervalSeconds)
	defer stop()
	WaitUntil(ctx, FireTimestamp(now, s.FireTime))
	if err := ctx.Err(); err != nil {
		return err
	}

	// --- CLEAR STALE CART (live only; dry-run never mutates server state) ---
	if !dryRun {
		if n, _ := c.ClearCart(); n > 0 {
			log.Printf("cleared %d stale cart items", n)
		}
	}

	// --- FIRE: per date, prime-then-burst across groups ---
	log.Print("=== FIRING ===")
	sem := semaphore.NewWeighted(int64(maxInt(1, s.SearchConcurrency)))
	for di, date := range window {
		human := reboks.FormatDateHuman(date)
		iso := date.Format("2006-01-02")
		fire := func(g bookingGroup) {
			ids, ok := ix.Lookup(g.Venue, g.SubVenue, g.ReboksActivity)
			if !ok {
				log.Printf("  %s %s: no catalog ids for activity %q — skipping", g.SubVenue, iso, g.ReboksActivity)
				return
			}
			searchURL := reboks.BuildSearchURL(s, ids, human, human, c.CSRF())
			fallback := reboks.BuildParams(ids, iso, iso)
			added, ferr := fireGroup(ctx, c, solver, searchURL, fallback, g.Hours, dryRun)
			if ferr != nil {
				log.Printf("  %s %s: %v", g.SubVenue, iso, ferr)
				return
			}
			if added {
				log.Printf("  %s %s: added", g.SubVenue, iso)
			}
		}

		// First date: solo prime (one search via the shared solver) before the
		// burst, so exactly one captcha photo goes out and the burst rides the
		// solved session. Later dates: straight burst.
		var wg sync.WaitGroup
		runOne := func(g bookingGroup) {
			defer wg.Done()
			defer sem.Release(1)
			fire(g)
		}
		start := 0
		if di == 0 && len(groups) > 1 {
			fire(groups[0]) // solo prime, blocking
			start = 1
		}
		for i := start; i < len(groups); i++ {
			if err := sem.Acquire(ctx, 1); err != nil {
				break
			}
			wg.Add(1)
			go runOne(groups[i])
		}
		wg.Wait()
	}

	// --- CHECKOUT + WRITE (live only) ---
	remark := "booking"
	bookings, err := finalize(ctx, c, dryRun, remark, facilityIDByVenueSub)
	if err != nil {
		return err
	}
	if dryRun {
		log.Print("DRY RUN — no checkout, no DB write")
		return nil
	}
	for _, b := range bookings {
		if ierr := store.InsertBooking(ctx, b); ierr != nil {
			log.Printf("  insert booking facility=%d %s h=%d: %v", b.FacilityID, b.BookedDate.Format("2006-01-02"), b.Hour, ierr)
		}
	}
	log.Printf("wrote %d facility_bookings rows", len(bookings))
	return nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
```

  Add `"sync"` to the import block (used by `wg`).

- [ ] Run it, watch it pass:
  `go test ./internal/booking/ -run TestFinalize`
  Expected: `ok`.
- [ ] Run the full package + vet:
  `go test ./internal/booking/ && go vet ./internal/booking/`
  Expected: `ok` and no vet output.
- [ ] Commit: `git add internal/booking/run.go internal/booking/run_test.go && git commit -m "booking: Run prime-then-burst + dry-run-safe finalize + FB write"`

---

### Task 9 — wire `book [--dry-run]` in cmd/reboks (auth.Login then booking.Run)

**Files**
- `cmd/reboks/book.go` (new)
- `cmd/reboks/main.go` (edit — add the `book` case to the subcommand switch)
- `cmd/reboks/book_test.go` (new)

**Interfaces**
- Consumes: `config.LoadSettings`, `config.LoadCatalog`, `config.NewCatalogIndex`, `config.LoadEnv`, `auth.Login`, `reboks.NewClient`, `db.New`, `notify.NewTelegram`, `notify.NewCaptchaSolver`, `booking.Run`.
- Produces: `func runBook(ctx context.Context, args []string) error`

**Steps**

- [ ] Write the failing test `cmd/reboks/book_test.go` (pure: only flag parsing, no network — `runBook` must return a config error before touching the network when env is unset):

```go
package main

import (
	"context"
	"strings"
	"testing"
)

func TestRunBook_parsesDryRunFlag(t *testing.T) {
	// No DATABASE_URL/creds in the test env -> runBook must fail at config load,
	// proving the flag parse happened and we did not attempt auth/network first.
	t.Setenv("DATABASE_URL", "")
	t.Setenv("NUS_USERNAME", "")
	t.Setenv("NUS_PASSWORD", "")
	err := runBook(context.Background(), []string{"--dry-run"})
	if err == nil {
		t.Fatal("expected config/env error with empty environment")
	}
	// Must be an env/config failure, not a flag parse failure.
	if strings.Contains(err.Error(), "flag provided but not defined") {
		t.Fatalf("flag parse failed: %v", err)
	}
}

func TestRunBook_rejectsUnknownFlag(t *testing.T) {
	err := runBook(context.Background(), []string{"--nope"})
	if err == nil {
		t.Fatal("expected error for unknown flag")
	}
}
```

- [ ] Run it, watch it fail:
  `go test ./cmd/reboks/ -run TestRunBook 2>&1 | head`
  Expected: `undefined: runBook`.
- [ ] Write `cmd/reboks/book.go`:

```go
package main

import (
	"context"
	"flag"
	"fmt"

	"github.com/ShearesWeb/reboks-booking/internal/auth"
	"github.com/ShearesWeb/reboks-booking/internal/booking"
	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/notify"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

const reboksBaseURL = "https://reboks.nus.edu.sg/nus_public_web/public/index.php"

// runBook is the `book` subcommand: parse flags, load config/env, log in via
// chromedp, then run the live-fire booking. --dry-run threads through to
// booking.Run, which performs read-only searches and never clears the cart,
// checks out, or writes the DB.
func runBook(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("book", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "read-only searches; no cart clear, no checkout, no DB write")
	settingsPath := fs.String("settings", "config/settings.yaml", "path to settings.yaml")
	catalogPath := fs.String("catalog", "config/reboks-catalog.json", "path to reboks-catalog.json")
	if err := fs.Parse(args); err != nil {
		return err
	}

	s, err := config.LoadSettings(*settingsPath)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	env, err := config.LoadEnv()
	if err != nil {
		return fmt.Errorf("load env: %w", err)
	}
	cat, err := config.LoadCatalog(*catalogPath)
	if err != nil {
		return fmt.Errorf("load catalog: %w", err)
	}
	ix := config.NewCatalogIndex(cat)

	store, err := db.New(ctx, env.DatabaseURL)
	if err != nil {
		return fmt.Errorf("db connect: %w", err)
	}
	defer store.Close()

	cookies, err := auth.Login(ctx, reboksBaseURL, env.ReboksUser, env.ReboksPass)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	c := reboks.NewClient(cookies)

	tg := notify.NewTelegram(env.TelegramBotToken, env.TelegramChatID, env.TelegramLinkedChatID)
	fetchImage := func() ([]byte, error) {
		// The captcha image is per-challenge: read the latest search/captcha page
		// HTML the booking package recorded and resolve+download the image from it.
		return reboks.FetchCaptchaImage(c, booking.LastSearchHTML())
	}
	solver := notify.NewCaptchaSolver(tg, fetchImage)

	return booking.Run(ctx, store, c, s, ix, solver, *dryRun)
}
```

  Note: the captcha image is fetched per-challenge from the live page HTML — `booking.LastSearchHTML()` returns the most recent search/captcha page recorded by `searchWithCaptcha`, and `reboks.FetchCaptchaImage` parses the per-challenge image URL out of it. There is no hardcoded image path.

- [ ] Wire the subcommand in `cmd/reboks/main.go`. The Phase 3 canonical `main()` already owns the single `ctx`, the `Asia/Singapore` startup assert, the usage string (which already lists `book`), and the `case "book":` line below — this task only DEFINES `runBook` (above); it does NOT redefine `main()`. For reference, the case is:

```go
	case "book":
		err = runBook(ctx, os.Args[2:])
```

  Do not add a `ctx :=` inside `main` — `main` already owns `ctx` (Phase 3). If `main.go` somehow lacks the `book` case, ADD only that case to the existing switch; never overwrite the other phases' cases or redefine `main()`.

- [ ] Run it, watch it pass:
  `go test ./cmd/reboks/ -run TestRunBook`
  Expected: `ok`.
- [ ] Build the whole module to confirm wiring compiles:
  `go build ./...`
  Expected: no output (success).
- [ ] Commit: `git add cmd/reboks/book.go cmd/reboks/main.go cmd/reboks/book_test.go && git commit -m "cmd/reboks: wire book [--dry-run] (auth.Login then booking.Run)"`

---

### Task 10 — full package gate + dry-run integration assertion

**Files**
- `internal/booking/run_test.go` (edit — add an end-to-end dry-run assertion over `Run`'s fire loop seam)

**Interfaces**
- Consumes: `fireGroup`, `finalize` (already produced).
- Produces: nothing new.

This task closes the loop: a single test that proves the burst path + finalize together never mutate in dry-run, by composing the fakes.

**Steps**

- [ ] Append to `internal/booking/run_test.go`:

```go
func TestDryRunFireThenFinalize_zeroMutations(t *testing.T) {
	f := &checkoutSearcher{fakeSearcher: fakeSearcher{searchHTML: oneRowSearchHTML}, ok: true}
	groups := []bookingGroup{
		{FacilityID: 1, SubVenue: "Stadium Field 1", ReboksActivity: "Stadium Field No 1 (Halls/RCs)", Priority: 0, Hours: map[int]bool{19: true}},
	}
	// Simulate the per-date fire over a 2-date window in dry-run.
	for di := 0; di < 2; di++ {
		for _, g := range groups {
			added, err := fireGroup(context.Background(), f, noopSolver{}, "/search", "fallback", g.Hours, true)
			if err != nil {
				t.Fatalf("fireGroup err: %v", err)
			}
			if added {
				t.Fatal("dry-run fireGroup reported added")
			}
		}
	}
	rows, err := finalize(context.Background(), f, true, "remark", map[string]int{"Stadium Field 1": 1})
	if err != nil {
		t.Fatalf("finalize err: %v", err)
	}
	if rows != nil {
		t.Fatalf("dry-run produced %d rows", len(rows))
	}
	if atomic.LoadInt32(&f.addCalls)+atomic.LoadInt32(&f.cartCalls)+atomic.LoadInt32(&f.clearCalls)+atomic.LoadInt32(&f.checkoutN) != 0 {
		t.Fatalf("dry-run mutated server state: add=%d cart=%d clear=%d checkout=%d",
			f.addCalls, f.cartCalls, f.clearCalls, f.checkoutN)
	}
}
```

- [ ] Run it, watch it pass (no new production code needed):
  `go test ./internal/booking/ -run TestDryRunFireThenFinalize`
  Expected: `ok`.
- [ ] Final gate — whole module test + vet + build:
  `go test ./... && go vet ./... && go build ./...`
  Expected: all packages `ok`, no vet output, build succeeds.
- [ ] Commit: `git add internal/booking/run_test.go && git commit -m "booking: end-to-end dry-run guarantee (zero server mutations)"`

---

## Phase 6 — infra, CI, cutover

This phase wires the Go binary into the existing AWS Fargate / EventBridge / ECR plumbing and the
GitHub Actions pipeline, then performs the cross-repo cutover. It assumes Phases 1–5 already produced
`go.mod` (module `github.com/ShearesWeb/reboks-booking`, go 1.26), the `cmd/reboks` binary with
subcommands `catalog | reconcile [--apply] | seed-schedules | book [--dry-run]`, the
`internal/config.Env.DatabaseURL` field (read from `DATABASE_URL`), `internal/auth.Login` (chromedp),
`internal/db.New(ctx, dsn)` (pgxpool), and `internal/seed.Run(ctx, store, yamlPath)`.

The existing infra (verified): `infra/locals.tf` drives SSM via `local.ssm_secrets` /
`local.ssm_params` tosets; `infra/ssm.tf` materializes them; `infra/ecs.tf` injects them into the
task-def `secrets` block and sets `environment` `[NODE_ENV, TZ, AWS_REGION]`; `infra/iam.tf` grants
the execution role a **wildcard** `ssm:GetParameter[s]` on
`/${env}/app/${project_name}/*` (so adding a key to `ssm_secrets` is automatically IAM-covered);
`infra/sg.tf` has one allow-all egress; `infra/scheduler.tf` keeps the two EventBridge schedules
(09:00 / 12:00 SGT). The current `Dockerfile` is `node:22-slim` + Playwright; CI
(`.github/workflows/1-feature-branch-ci.yml`) is Node/tsc/npm; the deploy workflow
(`.github/workflows/3-prd-deploy.yml`) runs the container with `["book","--now"]`. `bookings.yaml`
lives at `src/config/bookings.yaml` and is git-tracked.

Each infra task uses the rhythm: write a check that FAILS against the current state → make the exact
edit → re-run the check until it PASSES → commit. The "tests" here are `terraform fmt -check` /
`terraform validate`, `docker build`, `go build`/binary smoke, `actionlint`, and (for the migration
SQL) `psql` against a throwaway Postgres. No placeholders.

> Preflight (run once, do not commit anything yet): confirm the toolchain exists.
>
> ```bash
> cd /Users/bytedance/shearesweb/reboks-booking
> terraform -chdir=infra version | head -1   # expect: Terraform v1.9.x
> docker version --format '{{.Server.Version}}' # expect: a version string (daemon up)
> go version                                   # expect: go version go1.26.x
> ```
>
> If `actionlint` is absent, install it: `go install github.com/rhysd/actionlint/cmd/actionlint@latest`
> (binary lands in `$(go env GOPATH)/bin`). If `hadolint` is absent, the Dockerfile task falls back to
> a plain `docker build`.

---

### Task 1: Add `DATABASE_URL` SSM SecureString (auto IAM-read + auto task-secret)

Adding `"DATABASE_URL"` to `local.ssm_secrets` is sufficient for all three things the spec asks for:
(a) `infra/ssm.tf`'s `for_each = local.ssm_secrets` creates the `SecureString` parameter;
(b) `infra/iam.tf`'s wildcard `ssm_read` policy already covers it;
(c) `infra/ecs.tf`'s `for key in local.ssm_secrets` loop injects it into the task `secrets` block.
No edits to `ssm.tf` / `iam.tf` / `ecs.tf` are needed for this part.

**Files**
- Modify: `/Users/bytedance/shearesweb/reboks-booking/infra/locals.tf`

**Interfaces**
- Consumes: `internal/config.Env.DatabaseURL` (reads env var `DATABASE_URL`)
- Produces: `local.ssm_secrets` set containing `"DATABASE_URL"` → SSM SecureString `/${env}/app/${project_name}/DATABASE_URL`

**Steps**

- [ ] Write the FAILING check — assert the plan would create the new SSM param. From the repo, run a
      plan-grep that currently finds nothing:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      terraform -chdir=infra init -backend=false -input=false >/dev/null
      terraform -chdir=infra validate >/dev/null && \
        grep -c 'DATABASE_URL' infra/locals.tf
      ```
      Expected NOW: `validate` passes but `grep -c` prints `0` (the string is absent). This is the red state.

- [ ] Edit `infra/locals.tf` — add `"DATABASE_URL"` to the `ssm_secrets` toset, immediately after
      `"SUPABASE_SERVICE_KEY",` (keep `SUPABASE_SERVICE_KEY` for now; it is removed only at cutover Task 8):
      ```hcl
  ssm_secrets = toset([
    "NUS_USERNAME",
    "NUS_PASSWORD",
    "SUPABASE_SERVICE_KEY",
    "DATABASE_URL",
    "TELEGRAM_BOT_TOKEN",
  ])
      ```

- [ ] Run the check — it now PASSES:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      terraform -chdir=infra fmt -check infra/locals.tf
      terraform -chdir=infra validate
      grep -c 'DATABASE_URL' infra/locals.tf
      ```
      Expected: `fmt -check` exits 0 (no diff), `validate` prints `Success! The configuration is valid.`,
      `grep -c` prints `1`.

- [ ] Commit:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      git add infra/locals.tf
      git commit -m "infra: add DATABASE_URL SSM SecureString (auto IAM-read + task secret)"
      ```

---

### Task 2: Add an explicit egress SG rule to the Supabase pooler (5432/6543)

The existing `aws_security_group.task` already allows all egress, but the spec requires an **explicit,
documented** rule to the pooler ports so the dependency is legible and survives any future tightening
of the allow-all rule. Add it as a separate `aws_security_group_rule` keyed to the existing SG.

**Files**
- Modify: `/Users/bytedance/shearesweb/reboks-booking/infra/sg.tf`

**Interfaces**
- Consumes: `aws_security_group.task` (existing), `internal/db.New(ctx, dsn)` (needs pooler reachability)
- Produces: `aws_security_group_rule.supabase_pooler_egress` (TCP 5432 and 6543 egress)

**Steps**

- [ ] Write the FAILING check — the rule does not exist yet:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      grep -c 'supabase_pooler_egress' infra/sg.tf
      ```
      Expected NOW: `0` (red).

- [ ] Edit `infra/sg.tf` — append below the existing `resource "aws_security_group" "task"` block
      (after its closing brace, before EOF). Two ports → use a `for_each` over a set:
      ```hcl

# Explicit egress to the Supabase transaction (5432) and session (6543) poolers.

# Redundant with the allow-all rule above today, but documents the DB dependency

# and keeps the bot reachable if egress is ever tightened.

resource "aws_security_group_rule" "supabase_pooler_egress" {
  for_each = toset(["5432", "6543"])

  type              = "egress"
  security_group_id = aws_security_group.task.id
  protocol          = "tcp"
  from_port         = tonumber(each.value)
  to_port           = tonumber(each.value)
  cidr_blocks       = ["0.0.0.0/0"]
  description       = "Supabase pooler ${each.value}"
}
      ```

- [ ] Run the check — now PASSES:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      terraform -chdir=infra fmt -check infra/sg.tf
      terraform -chdir=infra validate
      grep -c 'supabase_pooler_egress' infra/sg.tf
      ```
      Expected: `fmt -check` exits 0, `validate` prints `Success! The configuration is valid.`,
      `grep -c` prints `1`.

- [ ] Commit:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      git add infra/sg.tf
      git commit -m "infra: explicit egress SG rule to Supabase pooler (5432/6543)"
      ```

---

### Task 3: Pin `TZ=Asia/Singapore` literally in the task def; drop `NODE_ENV`

The task-def `environment` currently uses `TZ = var.schedule_timezone` (which is already
`Asia/Singapore`) and a stale `NODE_ENV`. The spec's INVARIANT is `TZ=Asia/Singapore` injected into
the Fargate task — keep it sourced from the schedule timezone var (single source of truth), and remove
the Node-era `NODE_ENV` since the Go binary ignores it. `DATABASE_URL` reaches the container via the
`secrets` loop from Task 1; no change to the `secrets` block is needed.

**Files**
- Modify: `/Users/bytedance/shearesweb/reboks-booking/infra/ecs.tf`

**Interfaces**
- Consumes: `var.schedule_timezone` (default `Asia/Singapore`), `local.ssm_secrets` (now includes `DATABASE_URL`)
- Produces: task-def container `environment` = `[TZ, AWS_REGION]`; `DATABASE_URL` present in `secrets`

**Steps**

- [ ] Write the FAILING check — `NODE_ENV` is still present:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      grep -c 'NODE_ENV' infra/ecs.tf
      ```
      Expected NOW: `1` (red — we want it gone).

- [ ] Edit `infra/ecs.tf` — replace the `environment` array (lines 26–30) so it drops `NODE_ENV`:
      ```hcl
      environment = [
        { name = "TZ", value = var.schedule_timezone },
        { name = "AWS_REGION", value = var.aws_region },
      ]
      ```

- [ ] Run the checks — now PASSES (no `NODE_ENV`; `TZ` and the `DATABASE_URL` secret present):
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      terraform -chdir=infra fmt -check infra/ecs.tf
      terraform -chdir=infra validate
      grep -c 'NODE_ENV' infra/ecs.tf            # expect 0
      grep -c 'name = "TZ"' infra/ecs.tf         # expect 1
      ```
      Then confirm `DATABASE_URL` will be wired as a secret by rendering the secrets loop with a
      throwaway plan output filter:
      ```bash
      terraform -chdir=infra console <<<'local.ssm_secrets' 2>/dev/null | grep -c 'DATABASE_URL'
      ```
      Expected: `fmt -check` exits 0, `validate` Success, the two greps print `0` and `1`, and the
      console grep prints `1` (proving the secrets loop emits a `DATABASE_URL` entry).

- [ ] Commit:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      git add infra/ecs.tf
      git commit -m "infra: pin TZ=Asia/Singapore in task def, drop NODE_ENV (Go binary)"
      ```

---

### Task 4: Replace the Dockerfile with a Go + headless-Chrome (chromedp) image

The image must compile the Go binary AND ship a Chromium runtime for `internal/auth.Login`
(chromedp). Use a multi-stage build: `golang:1.26-bookworm` builds a static-ish binary; the runtime
stage is `debian:bookworm-slim` with `chromium` + fonts + CA certs + tzdata. chromedp auto-discovers
`/usr/bin/chromium`; we also set `CHROME_BIN` for belt-and-braces. Keep the hard wall-clock cap via
`timeout`. Bake the seeded `config/` (catalog JSON, settings.yaml) into the image by copying the repo
`config/` directory (produced by earlier phases) so the binary finds it at runtime.

**Files**
- Replace: `/Users/bytedance/shearesweb/reboks-booking/Dockerfile`
- Modify: `/Users/bytedance/shearesweb/reboks-booking/.dockerignore`

**Interfaces**
- Consumes: `go.mod` (module `github.com/ShearesWeb/reboks-booking`, go 1.26), `cmd/reboks/main.go`,
  `internal/auth.Login` (needs Chromium), repo `config/` dir
- Produces: image with `ENTRYPOINT ["timeout","-k","30","600","/usr/local/bin/reboks"]`, `CMD ["book"]`,
  `CHROME_BIN=/usr/bin/chromium`, `TZ=Asia/Singapore`

**Steps**

- [ ] Write the FAILING check — the current Dockerfile is Node-based:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      head -1 Dockerfile        # expect NOW: FROM node:22-slim  (red)
      grep -c 'golang' Dockerfile  # expect NOW: 0
      ```

- [ ] Overwrite `Dockerfile` with:
      ```dockerfile

# syntax=docker/dockerfile:1

# ---- build stage ----

FROM golang:1.26-bookworm AS build
WORKDIR /src

# Cache module downloads.

COPY go.mod go.sum ./
RUN go mod download

# Build the static binary.

COPY . .
ENV CGO_ENABLED=0 GOOS=linux GOARCH=amd64
RUN go build -trimpath -ldflags="-s -w" -o /out/reboks ./cmd/reboks

# ---- runtime stage ----

FROM debian:bookworm-slim AS runtime

# Headless Chrome for chromedp (internal/auth), plus CA certs, fonts, tzdata.

RUN apt-get update && apt-get install --no-install-recommends -y \
      chromium \
      ca-certificates \
      fonts-liberation \
      tzdata \
    && rm -rf /var/lib/apt/lists/*

ENV TZ=Asia/Singapore
ENV CHROME_BIN=/usr/bin/chromium

# chromedp default exec path discovery also checks these:

ENV CHROMEDP_NO_SANDBOX=true

WORKDIR /app
COPY --from=build /out/reboks /usr/local/bin/reboks

# Baked-in config (catalog JSON + settings.yaml) produced by earlier phases.

COPY config/ ./config/

# Non-root.

RUN useradd --create-home --uid 10001 app && chown -R app:app /app
USER app

# Hard wall-clock cap: SIGTERM at 600s, SIGKILL 30s later if it ignores it.

ENTRYPOINT ["timeout", "-k", "30", "600", "/usr/local/bin/reboks"]
CMD ["book"]
      ```

- [ ] Update `.dockerignore` so the Go build context excludes the dead TS world and the build cache,
      but DOES include `config/`. Overwrite `/Users/bytedance/shearesweb/reboks-booking/.dockerignore`:
      ```gitignore
node_modules
src/node_modules
dist
.git
.github
infra
docs
*.md
.env*
auth-failure-*.png
.playwright-cli
session-actions.log
record-session.mjs

# TS sources (deleted at cutover; ignore now so they never enter the Go image)

*.ts
src/**/*.ts
package*.json
tsconfig.json
      ```

- [ ] Run the check. If `go.mod`/`config/`/`cmd/reboks` are present (Phases 1–5 done), do a real
      build; otherwise do a syntax-only parse. Real build path:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      docker build -t reboks-booking-bot:ci .
      ```
      Expected: build succeeds (`naming to docker.io/library/reboks-booking-bot:ci done`). Then smoke
      the binary and prove Chromium is in the image:
      ```bash
      docker run --rm --entrypoint /usr/local/bin/reboks reboks-booking-bot:ci --help 2>&1 | head -5
      docker run --rm --entrypoint /usr/bin/chromium reboks-booking-bot:ci --version
      docker run --rm --entrypoint sh reboks-booking-bot:ci -c 'echo $TZ; date'
      ```
      Expected: `--help` prints the subcommand usage (`catalog | reconcile | seed-schedules | book`);
      `chromium --version` prints `Chromium NNN.x...`; the last line prints `Asia/Singapore` and a
      `+08` wall clock.

- [ ] Commit:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      git add Dockerfile .dockerignore
      git commit -m "infra: Go + headless-Chrome multi-stage Dockerfile (chromedp)"
      ```

---

### Task 5: Rewrite the feature-branch CI for Go (build + vet + `go test` w/ dockerized Postgres)

The PR CI must build the Go binary, `go vet`, and run `go test ./...` — including the `internal/db`
tests that need a real Postgres (spec §9: "DB: pgx against a dockerized Postgres"). GitHub Actions
service containers provide that; expose it as `DATABASE_URL` on `localhost:5432`. Keep the
docker-build verify step (now the Go image). Earlier-phase tests pin TZ via `TZ=Asia/Singapore` on
the `go test` invocation.

**Files**
- Replace: `/Users/bytedance/shearesweb/reboks-booking/.github/workflows/1-feature-branch-ci.yml`

**Interfaces**
- Consumes: `go.mod` (go 1.26), package tests across `internal/...` and `cmd/reboks`,
  `internal/db.New(ctx, dsn)` (reads `DATABASE_URL`)
- Produces: PR gate `Feature Branch CI` (go build, go vet, go test with Postgres service, docker build)

**Steps**

- [ ] Write the FAILING check — the workflow is still Node-based and is invalid as a Go gate:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      grep -c 'setup-node' .github/workflows/1-feature-branch-ci.yml   # expect NOW: 1 (red)
      grep -c 'setup-go'   .github/workflows/1-feature-branch-ci.yml   # expect NOW: 0
      ```

- [ ] Overwrite `/Users/bytedance/shearesweb/reboks-booking/.github/workflows/1-feature-branch-ci.yml`:
      ```yaml
name: Feature Branch CI

on:
  pull_request:
    branches: [main]

jobs:
  ci:
    runs-on: ubuntu-latest
    timeout-minutes: 15

    services:
      postgres:
        image: postgres:16
        env:
          POSTGRES_USER: postgres
          POSTGRES_PASSWORD: postgres
          POSTGRES_DB: reboks_test
        ports:
          - 5432:5432
        options: >-
          --health-cmd "pg_isready -U postgres"
          --health-interval 5s
          --health-timeout 5s
          --health-retries 10

    env:
      TZ: Asia/Singapore
      DATABASE_URL: postgres://postgres:postgres@localhost:5432/reboks_test?sslmode=disable

    steps:
      - uses: actions/checkout@v4

      - uses: actions/setup-go@v5
        with:
          go-version: "1.26"
          cache: true

      - name: Build
        run: go build ./...

      - name: Vet
        run: go vet ./...

      - name: Test
        run: go test ./... -count=1

      - name: Docker build (verify only)
        run: docker build -t reboks-booking-bot:ci .
      ```

- [ ] Run the checks. Validate the YAML with `actionlint` (no network needed) and re-grep:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      actionlint .github/workflows/1-feature-branch-ci.yml
      grep -c 'setup-go'   .github/workflows/1-feature-branch-ci.yml   # expect 1
      grep -c 'setup-node' .github/workflows/1-feature-branch-ci.yml   # expect 0
      grep -c 'postgres:16' .github/workflows/1-feature-branch-ci.yml  # expect 1
      ```
      Expected: `actionlint` prints nothing and exits 0; greps print `1`, `0`, `1`. (If `actionlint`
      is not installed, fall back to `python3 -c 'import yaml,sys; yaml.safe_load(open(sys.argv[1]))' .github/workflows/1-feature-branch-ci.yml`
      → exits 0.)

- [ ] If `go.mod` is present locally, prove the test job works end-to-end against a local Postgres
      before relying on CI:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      docker run -d --name pgci -e POSTGRES_USER=postgres -e POSTGRES_PASSWORD=postgres \
        -e POSTGRES_DB=reboks_test -p 5432:5432 postgres:16
      sleep 5
      DATABASE_URL='postgres://postgres:postgres@localhost:5432/reboks_test?sslmode=disable' \
        TZ=Asia/Singapore go test ./... -count=1
      docker rm -f pgci
      ```
      Expected: `ok` lines for each package (db tests connect successfully), overall exit 0.

- [ ] Commit:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      git add .github/workflows/1-feature-branch-ci.yml
      git commit -m "ci: Go build + vet + test (dockerized Postgres) for PR gate"
      ```

---

### Task 6: Point the prod deploy at the Go container command (`book`)

The deploy workflow's `Run task` step overrides the container command with `["book","--now"]` — a
TS-era flag. The Go CLI's `book` subcommand takes `--dry-run` (default: live fire), and the image's
`CMD` is already `["book"]`, so the EventBridge-driven prod fire just needs the bare `book` command.
Update the manual `Run task` override to `["book"]` and refresh the summary line.

**Files**
- Modify: `/Users/bytedance/shearesweb/reboks-booking/.github/workflows/3-prd-deploy.yml`

**Interfaces**
- Consumes: `cmd/reboks/main.go` `book` subcommand (no `--now`; default = live), Go image `CMD ["book"]`
- Produces: deploy `Run task` override `command=["book"]`

**Steps**

- [ ] Write the FAILING check — the stale `--now` flag is still there:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      grep -c '"book","--now"' .github/workflows/3-prd-deploy.yml   # expect NOW: 1 (red)
      ```

- [ ] Edit `.github/workflows/3-prd-deploy.yml` — change the `--overrides` line in the `Run task`
      step from:
      ```yaml
            --overrides '{"containerOverrides":[{"name":"bot","command":["book","--now"]}]}' \
      ```
      to:
      ```yaml
            --overrides '{"containerOverrides":[{"name":"bot","command":["book"]}]}' \
      ```

- [ ] Edit the `Summary` step's last line in the same file from:
      ```yaml
          echo "**Run:** triggered with \`--now\`" >> $GITHUB_STEP_SUMMARY
      ```
      to:
      ```yaml
          echo "**Run:** triggered with \`book\` (Go binary)" >> $GITHUB_STEP_SUMMARY
      ```

- [ ] Run the checks:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      actionlint .github/workflows/3-prd-deploy.yml
      grep -c '"book","--now"' .github/workflows/3-prd-deploy.yml   # expect 0
      grep -c '"command":\["book"\]' .github/workflows/3-prd-deploy.yml  # expect 1
      ```
      Expected: `actionlint` exits 0 with no output; first grep `0`, second grep `1`.

- [ ] Commit:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      git add .github/workflows/3-prd-deploy.yml
      git commit -m "ci: deploy runs Go 'book' command (drop TS --now flag)"
      ```

---

### Task 7: Update `prd.tfvars` (Go image sizing comment) + write the cross-repo deploy RUNBOOK

Capture the ordered, coupled cutover as an executable checklist (spec §8). The intranet Liquibase
migration MUST land first; `seed-schedules` preconditions (`internal/db.HasColumn`) fail fast
otherwise. Also refresh the `prd.tfvars` comment that still says "sized for Playwright/Chromium" —
the Go image bundles Chromium too, so 0.5 vCPU / 1 GB stays, but the rationale changes.

**Files**
- Modify: `/Users/bytedance/shearesweb/reboks-booking/infra/config/prd.tfvars`
- Create: `/Users/bytedance/shearesweb/reboks-booking/docs/RUNBOOK.md`

**Interfaces**
- Consumes: intranet migration `db/changelogs/table/facilities/05.booking-schedules-priority.sql`
  (Phase about seed/migration), `cmd/reboks` subcommands `catalog`, `reconcile --apply`,
  `seed-schedules`, `internal/seed.Run` (reads `bookings.yaml`)
- Produces: `docs/RUNBOOK.md` (ordered cutover checklist); updated `prd.tfvars` comment

**Steps**

- [ ] Write the FAILING check — no RUNBOOK exists and the stale comment is present:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      test -f docs/RUNBOOK.md && echo EXISTS || echo MISSING   # expect NOW: MISSING (red)
      grep -c 'Playwright/Chromium' infra/config/prd.tfvars     # expect NOW: 1 (red)
      ```

- [ ] Edit `infra/config/prd.tfvars` — update the sizing comment (line 8) from
      `# Fargate sizing (0.5 vCPU, 1 GB — sized for Playwright/Chromium)` to:
      ```hcl

# Fargate sizing (0.5 vCPU, 1 GB — Go binary + bundled headless Chromium for chromedp)

      ```
      Leave `container_image_override` as-is here; it is flipped to `""` by the runbook at deploy time
      once the first Go image is in ECR.

- [ ] Create `docs/RUNBOOK.md`:
      ```markdown

# REBOKS Go cutover & deploy runbook

Ordered and **coupled**: the intranet migration must land before this repo's `seed-schedules`
runs, or its preflight (`internal/db.HasColumn`) fails fast. Do the steps in order; do not run
the intranet `--rollback` while the bot is live.

## 0. Pre-checks

- [ ] `go test ./... -count=1` is green locally (with a dockerized Postgres on `DATABASE_URL`).
- [ ] `docker build -t reboks-booking-bot:ci .` succeeds and
      `docker run --rm --entrypoint /usr/bin/chromium reboks-booking-bot:ci --version` prints a version.
- [ ] SSM `/<env>/app/reboks-booking-bot/DATABASE_URL` holds the **owner-role** pooler DSN
      (host = Supabase pooler, port 6543 transaction or 5432 session, `sslmode=require`).
      Set it: `aws ssm put-parameter --name /prd/app/reboks-booking-bot/DATABASE_URL --type SecureString --overwrite --value '<dsn>'`

## 1. intranet — schema migration (separate repo, FIRST)

- [ ] Merge & deploy `db/changelogs/table/facilities/05.booking-schedules-priority.sql`
      (adds `priority SMALLINT NOT NULL DEFAULT 100` + `reboks_activity TEXT`).
- [ ] Verify columns exist:
      `psql "$DATABASE_URL" -c "\d booking_schedules" | grep -E 'priority|reboks_activity'`
      → both columns listed.

## 2. reboks-booking — infra apply

- [ ] From a `v*.*.*` tag, run the **Deploy to Production** workflow. The `infra` job applies the new
      `DATABASE_URL` SSM param, the pooler egress rule, and the Go task-def env.
- [ ] After the first Go image is in ECR, set `container_image_override = ""` in `infra/config/prd.tfvars`,
      commit, re-tag, re-deploy (so the task def points at `:latest` from ECR, not the bootstrap image).

## 3. reboks-booking — catalog scrape

- [ ] Run `catalog` once to (re)generate `config/reboks-catalog.json`:
      `aws ecs run-task ... --overrides '{"containerOverrides":[{"name":"bot","command":["catalog"]}]}'`
      → task exit 0; the log prints the venue/sub-venue/activity summary.
- [ ] Commit the regenerated `config/reboks-catalog.json` so the next image bakes it in.

## 4. reboks-booking — reconcile facilities

- [ ] Dry-run first (default prints the plan, no writes):
      `... command:["reconcile"]` → log shows the add/update/deactivate plan.
- [ ] Apply: `... command:["reconcile","--apply"]` → log shows `Added/Updated/Deactivated/Failed`
      counts and **Failed == 0**. (Per-op failures surface only via the report — confirm the count.)
- [ ] Verify: `psql "$DATABASE_URL" -c "SELECT count(*) FROM facilities WHERE type='reboks' AND active"`
      → 32 rows (the deduped venue/sub-venue pairs).

## 5. reboks-booking — seed schedules (ONE-TIME)

- [ ] `... command:["seed-schedules"]` → exit 0; log shows N upserts, no collision error.
      (Preflight asserts the `priority`/`reboks_activity` columns exist and `facilities` has reboks rows.)
- [ ] Verify priorities: `psql "$DATABASE_URL" -c "SELECT priority, count(*) FROM booking_schedules WHERE reboks_activity IS NOT NULL GROUP BY priority ORDER BY priority"`
      → rows for priority 0,1,2,3.

## 6. reboks-booking — parity smoke (manual, before retiring yaml)

- [ ] One live `book --dry-run` (read-only searches; may surface a captcha → Telegram). Confirm it
      finds bookable slots for the seeded waves and does NOT clear the cart / write the DB.

## 7. Retire bookings.yaml

- [ ] Delete `src/config/bookings.yaml` from the working tree (kept in git history). See cutover task.

## Rollback

- The bot read path tolerates a re-run: `reconcile` is idempotent (ON CONFLICT), `seed-schedules`
  upserts are convergent. To revert the schema, stop the bot first, then run the intranet
  migration's `--rollback`.
      ```

- [ ] Run the checks:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      test -f docs/RUNBOOK.md && echo EXISTS          # expect EXISTS
      grep -c 'Playwright/Chromium' infra/config/prd.tfvars  # expect 0
      grep -c 'seed-schedules' docs/RUNBOOK.md         # expect >=1
      terraform -chdir=infra fmt -check infra/config/prd.tfvars 2>/dev/null || echo "tfvars not fmt-managed (ok)"
      ```
      Expected: `EXISTS`; first grep `0`; second grep `>=1`. (`prd.tfvars` lives under `config/` and
      is a var file; `fmt` may not manage it — the fallback message is acceptable.)

- [ ] Note: `docs/` is in `.gitignore` (line 34). Force-add the runbook so it is tracked:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      git add -f docs/RUNBOOK.md infra/config/prd.tfvars
      git commit -m "docs: cross-repo cutover runbook; prd.tfvars Go sizing note"
      ```

---

### Task 8: Final cutover — delete TS sources, package.json, tsconfig; retire bookings.yaml

Only after Go parity is verified (RUNBOOK step 6 green). Remove the entire TS surface: root scripts,
`src/` (including its vendored `node_modules`), `package.json` / `package-lock.json` / `tsconfig.json`,
and `bookings.yaml`. Also drop the now-unused `SUPABASE_*` SSM keys from `locals.tf` (the Go bot uses
`DATABASE_URL`, not the Supabase REST URL/service key). Replace the root `.gitignore` with the Go-
appropriate `.gitignore.tmp` already staged in the repo.

**Files**
- Delete: `/Users/bytedance/shearesweb/reboks-booking/cli.ts`, `bot.ts`, `check-slots.ts`, `seed.ts`
- Delete: `/Users/bytedance/shearesweb/reboks-booking/src/` (whole tree, TS + vendored node_modules)
- Delete: `/Users/bytedance/shearesweb/reboks-booking/package.json`, `package-lock.json`, `tsconfig.json`
- Delete: `/Users/bytedance/shearesweb/reboks-booking/src/config/bookings.yaml` (the retired yaml)
- Modify: `/Users/bytedance/shearesweb/reboks-booking/infra/locals.tf` (drop `SUPABASE_URL`, `SUPABASE_SERVICE_KEY`)
- Replace: `/Users/bytedance/shearesweb/reboks-booking/.gitignore` (with `.gitignore.tmp` contents)

**Interfaces**
- Consumes: `internal/seed.Run(ctx, store, yamlPath)` has already consumed `bookings.yaml` (RUNBOOK step 5)
- Produces: TS-free working tree; `local.ssm_secrets` = `[NUS_USERNAME, NUS_PASSWORD, DATABASE_URL, TELEGRAM_BOT_TOKEN]`,
  `local.ssm_params` = `[TELEGRAM_CHAT_ID, TELEGRAM_LINKED_CHAT_ID]`

**Steps**

- [ ] **Gate (do not proceed unless true):** RUNBOOK steps 1–6 are checked off — the schema migrated,
      `reconcile --apply` ran with Failed==0, `seed-schedules` succeeded, and a `book --dry-run` found
      slots. Verify the Go binary still builds without the TS tree by doing a trial build that ignores
      TS (the build only compiles `./...` Go packages):
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      go build ./... && echo "GO BUILD OK"
      ```
      Expected: `GO BUILD OK`.

- [ ] Write the FAILING check — the TS surface and yaml still exist:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      ls cli.ts bot.ts check-slots.ts seed.ts package.json tsconfig.json src/config/bookings.yaml 2>&1 | grep -c 'No such file'
      ```
      Expected NOW: `0` (all present → red).

- [ ] Delete the TS sources and yaml with git so the removal is staged:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      git rm -f cli.ts bot.ts check-slots.ts seed.ts
      git rm -rf src
      git rm -f package.json package-lock.json tsconfig.json
      ```
      (`src/config/bookings.yaml` is removed by `git rm -rf src`. If `src/node_modules` is untracked,
      also wipe it from disk: `rm -rf src` after the `git rm`.)

- [ ] Edit `infra/locals.tf` — remove the dead Supabase keys. `ssm_secrets` becomes:
      ```hcl
  ssm_secrets = toset([
    "NUS_USERNAME",
    "NUS_PASSWORD",
    "DATABASE_URL",
    "TELEGRAM_BOT_TOKEN",
  ])
      ```
      and `ssm_params` becomes:
      ```hcl
  ssm_params = toset([
    "TELEGRAM_CHAT_ID",
    "TELEGRAM_LINKED_CHAT_ID",
  ])
      ```

- [ ] Replace the root `.gitignore` with the Go-flavored `.gitignore.tmp` and remove the temp file:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      cp .gitignore.tmp .gitignore
      rm .gitignore.tmp
      ```

- [ ] Run the checks — now PASSES:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      ls cli.ts bot.ts check-slots.ts seed.ts package.json tsconfig.json src/config/bookings.yaml 2>&1 | grep -c 'No such file'  # expect 7
      go build ./... && echo "GO BUILD OK"          # expect GO BUILD OK
      terraform -chdir=infra validate               # expect Success
      grep -c 'SUPABASE' infra/locals.tf            # expect 0
      docker build -t reboks-booking-bot:ci .        # expect build success (no TS files needed)
      ```
      Expected: first grep `7` (all seven gone), `GO BUILD OK`, `validate` Success, `SUPABASE` grep
      `0`, docker build succeeds.

- [ ] Commit the cutover:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      git add -A
      git commit -m "cutover: delete TS sources, package.json, tsconfig, bookings.yaml; drop Supabase SSM keys"
      ```

- [ ] Final manual sweep — confirm nothing references the removed pieces:
      ```bash
      cd /Users/bytedance/shearesweb/reboks-booking
      grep -rEl 'tsx|playwright|@supabase|bookings\.yaml' --include='*.tf' --include='*.yml' --include='Dockerfile' infra .github Dockerfile || echo "NO DANGLING TS REFS"
      ```
      Expected: `NO DANGLING TS REFS`.

---
