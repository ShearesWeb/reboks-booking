# Facilities reconcile — intranet-mirrored planear subsystem

**Date:** 2026-07-01
**Status:** Design — approved shape, pending written-spec review
**Scope:** Project A of a two-project effort. Project B (bot pre-warm/hot-path split + CSV
weekday schedules) depends on the facilities table contract this project owns, and is specced
separately.

## 1. Purpose

Own the `facilities` table (`type='reboks'`) as a **CSV source-of-truth → plan → apply** pipeline
whose structure mirrors `../intranet/src` exactly (table names aside). This replaces the current
one-shot `internal/reconcile` (which calls `diff.ComputePlanDiff` + `apply.ExecuteOperations` in a
single step with no plan artifact).

The reconcile subsystem is **split from the booking bot**: it is offline ops/CI tooling, run when the
catalog changes. The `book` hot path never imports it — the bot only *reads* the resulting facilities
table (that read lives in Project B).

Non-goal: changing what a facility *is* (still `(venue, sub_venue)` identity, `type=reboks`,
`active`). Only the reconcile *mechanism and code structure* change.

## 2. Pipeline (offline, three steps)

```
scrape (catalog cmd)  → writes config/facilities/reboks.csv   (CSV source of truth)
plan-facilities       → plan.Generate  → writes generated plan JSON
apply-facilities      → apply.Run      → upsert / deactivate facilities table
```

The catalog scrape is the CSV *producer*; the planear subsystem treats the CSV as source of truth,
exactly as intranet treats `data/`. No hand-authoring of facilities — catalog remains the origin.

## 3. Structure — mirror of intranet's quintet

Intranet's per-domain shape (from `../intranet/src`), reproduced for the `facilities` domain:

| intranet (`cca` domain)                | this project (`facilities` domain)              |
|----------------------------------------|-------------------------------------------------|
| `cmd/plan-cca/main.go`                 | `cmd/plan-facilities/main.go`                   |
| `cmd/apply-cca/main.go`                | `cmd/apply-facilities/main.go`                  |
| `internal/types/ccas.go`               | `internal/reconcile/types/facilities.go`        |
| `internal/formatters/ccas.go`          | `internal/reconcile/formatters/facilities.go`   |
| `internal/validators/validate_cca.go`  | `internal/reconcile/validators/validate_facility.go` |
| `internal/db/ccas.go`                  | `internal/reconcile/db/facilities.go`           |
| `internal/constants/filenames.go`      | `internal/reconcile/constants/filenames.go`     |
| `internal/config/load_config.go`       | `internal/reconcile/config/load_config.go`      |
| `internal/db/client.go`                | `internal/reconcile/db/client.go`               |

**Package rooting decision:** intranet puts these directly under `internal/`. This repo already uses
`internal/` for the bot's own `config`, `db`, `model`, etc. To avoid colliding with the bot packages
and to keep the reconcile subsystem visibly *split*, the quintet is rooted under
`internal/reconcile/{types,formatters,validators,db,constants,config}`. Code inside each mirrors the
intranet file 1:1 (same func names, same signatures, same param wiring) — only the import paths and
domain name differ. The existing `internal/reconcile/reconcile.go` (one-shot engine) is **deleted**.

The thin `cmd/*/main.go` mains are copied from intranet's `plan-cca`/`apply-cca` verbatim in shape,
swapping the CCA domain functions for the facilities ones.

## 4. Data shapes

### 4.1 CSV — `config/facilities/reboks.csv`

Identity only (no DB id, no derived columns):

```csv
venue,sub_venue
Kent Ridge - Stadium,Stadium Field 1
University Sports Centre - Sports Hall,Whole USC Sport Halls
```

### 4.2 `internal/reconcile/types/facilities.go`

```go
package types

// FacilityRecord is one facilities row in the CSV or database. Identity is
// (venue, sub_venue); type is always reboks and active is managed by apply
// (insert→true, delete→false), so neither is a CSV column.
type FacilityRecord struct {
    Venue    string `csv:"venue"`
    SubVenue string `csv:"sub_venue"`
}

type FacilityMap map[string]FacilityRecord
```

(This is a reconcile-local type, distinct from the bot's `model.Facility`. The bot keeps
`model.Facility`; the reconcile domain uses its own `FacilityRecord` exactly as intranet uses
`CCARecord` rather than a shared model.)

### 4.3 Key + formatters — `internal/reconcile/formatters/facilities.go`

Mirrors `formatters/ccas.go`. Key = `venue \x00 sub_venue` (NUL separator, unambiguous — matches the
current reconcile's `facilityKey`).

```go
func ExtractFacilityKey(r types.FacilityRecord) string { return r.Venue + "\x00" + r.SubVenue }
func FormatFacilityKey(key string) string  { /* "Venue / SubVenue" */ }
func FormatFacilityRecord(r types.FacilityRecord) string { /* "Venue: .., SubVenue: .." */ }
```

### 4.4 Validator — `internal/reconcile/validators/validate_facility.go`

Mirrors `validate_cca.go`: non-empty `venue` and `sub_venue` after `TrimSpace`.

### 4.5 DB — `internal/reconcile/db/facilities.go` + `client.go`

`client.go` copied from intranet verbatim: `database/sql` + `pgx/v5/stdlib`, `var Open = sql.Open`,
`LoadDBClient(dsn)` with `Ping`. **Deliberately separate from the bot's `internal/db` pgxpool store**
— the reconcile subsystem does not share the bot's DB layer (keeps the split clean, mirrors intranet).

`facilities.go` mirrors `db/ccas.go`:

- `FacilitiesTableExists(db)` — `to_regclass('public.facilities')`.
- `GetAllFacilities(db) (types.FacilityMap, error)` — remote map = **active** `type='reboks'` rows,
  keyed by `ExtractFacilityKey`. (Active-only remote means a re-appearing deactivated facility is
  seen as an addition → upsert reactivates it.)
- `UpsertFacility(db, record)` — `INSERT ... (venue, sub_venue, type, active) VALUES ($1,$2,'reboks',true)
  ON CONFLICT (venue, sub_venue) DO UPDATE SET active = true, type = 'reboks', updated_at = now()`.
  Handles both first insert and reactivation.
- `DeactivateFacility(db, venue, subVenue)` — soft delete: `UPDATE facilities SET active=false,
  updated_at=now() WHERE venue=$1 AND sub_venue=$2 AND type='reboks'`. (FK cascades from
  `facility_bookings`/`booking_schedules` make hard delete destructive — soft only, matches current
  reconcile.)

### 4.6 Config + constants

- `internal/reconcile/constants/filenames.go`: `FacilitiesPlanFilename = "db.facilities-plan.%s.json"`.
- `internal/reconcile/config/load_config.go`: mirror intranet's flag-based `LoadConfig` (`--host
  --port --user --password --dbname --env --data-dir` → `PostgresDSN`, `DataDir`, `Env`). Types
  (`Config`, `DBConfig`) mirror intranet's `types/config.go`.

## 5. cmd mains (thin, verbatim shape)

### `cmd/plan-facilities/main.go`

```go
params := plan.GenerateParams[types.FacilityRecord]{
    CSVPath:           path.Join(cfg.DataDir, "facilities"),  // reads config/facilities/*.csv
    OutputFilePath:    path.Join(cfg.DataDir, "generated", fmt.Sprintf(constants.FacilitiesPlanFilename, cfg.Env)),
    ExtractKeyFunc:    formatters.ExtractFacilityKey,
    LoadRemoteRecords: func() (map[string]types.FacilityRecord, error) { return db.GetAllFacilities(dbClient) },
    FormatRecordFunc:  formatters.FormatFacilityRecord,
    FormatKeyFunc:     formatters.FormatFacilityKey,
    ValidateRecord:    validators.ValidateFacility,
}
plan.Generate(params)
```

### `cmd/apply-facilities/main.go`

```go
params := apply.RunParams[types.FacilityRecord]{
    PlanFilePath: path.Join(cfg.DataDir, "generated", fmt.Sprintf(constants.FacilitiesPlanFilename, cfg.Env)),
    FormatRecord: formatters.FormatFacilityRecord,
    FormatKey:    formatters.FormatFacilityKey,
    OnAdd:    func(r planearTypes.RecordAddition[types.FacilityRecord]) error { return db.UpsertFacility(dbClient, r.New) },
    OnUpdate: func(r planearTypes.RecordUpdate[types.FacilityRecord]) error { return db.UpsertFacility(dbClient, r.New) },
    OnDelete: func(r planearTypes.RecordDeletion[types.FacilityRecord]) error { return db.DeactivateFacility(dbClient, r.Old.Venue, r.Old.SubVenue) },
}
apply.Run(params)
```

(`OnUpdate` is effectively unreachable — `FacilityRecord` has no non-key fields to diff — but is wired
for structural parity with intranet.)

## 6. Catalog scrape change

`internal/catalog`: add `WriteFacilitiesCSV(path string, facs []model.Facility) error` writing the
`venue,sub_venue` CSV (sorted, deterministic). The `catalog` subcommand, which already computes
`catalog.DeriveFacilities(cat)` for the old reconcile, writes it to `config/facilities/reboks.csv`
instead of feeding it in-process. `DeriveFacilities` stays (still the derivation logic); only its sink
changes.

## 7. Shell scripts (mirror intranet)

Add `scripts/plan-data.sh` + `scripts/apply-data.sh` mirroring intranet's, wiring the single
`facilities` dataset (intranet fans out over four; here one). CI runs plan then apply against the
target DB, exactly as intranet's `2-ci-merge-request.yml` does.

## 8. Removed / changed

- **Delete** `internal/reconcile/reconcile.go` + its tests (one-shot engine).
- **Delete** the `reconcile` subcommand from `cmd/reboks/main.go` (replaced by `plan-facilities` /
  `apply-facilities` mains).
- `catalog.DeriveFacilities` retained; its output is now CSV-sinked.

## 9. Testing

Mirror intranet's test layout:
- `validators/validate_facility_test.go` — empty/whitespace venue/sub_venue rejected.
- `formatters/facilities_test.go` — key extraction + round-trip.
- `db/facilities_test.go` (`//go:build dbtest`) — against a real Postgres: insert→get→deactivate→
  reactivate cycle, `ON CONFLICT` reactivation.
- A plan/apply integration test seeding a CSV + fake/real DB and asserting add/deactivate counts,
  paralleling intranet's dataset tests.

## 9.1 Final end-to-end verification (operator-requested)

After both projects land, verify the reconcile works against the real DB, live:
1. `DELETE FROM facilities WHERE type='reboks'` (or full delete — operator will confirm target env).
2. Run the CI pipeline (or the mains locally with flags): `scrape → reboks.csv → plan-facilities →
   apply-facilities`.
3. Confirm the facilities table repopulates to the expected rows (counts match the CSV; `active=true`;
   `(venue,sub_venue)` unique).
4. Sanity-run the bot's pre-warm facility-id lookup (Project B) to confirm every scheduled
   `(venue,sub_venue)` resolves to an id.
I will drive this step interactively at the end (it mutates a live table), not bake it into automated
tests.

## 10. Open deviations from intranet (flagged)

1. **Package rooting** under `internal/reconcile/*` rather than top-level `internal/*` (§3) — avoids
   colliding with the bot's existing `internal/config`, `internal/db`, `internal/model`.
2. **Config source (DECIDED):** mirror intranet's flag-based `LoadConfig` verbatim
   (`--host --port --user --password --dbname --env --data-dir` → `PostgresDSN`). No `DATABASE_URL`
   path — maximal structural fidelity to intranet. Ops/CI pass flags. This means the `plan-facilities`
   / `apply-facilities` invocations in CI supply DB flags rather than reusing the bot's `DATABASE_URL`
   SSM secret.

```
