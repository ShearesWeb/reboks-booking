# REBOKS Go cutover & deploy runbook

Ordered and **coupled**: land the intranet facilities changelogs before the bot runs. Do the steps in
order; do not run the intranet `--rollback` while the bot is live. (Schedules are no longer seeded to
the DB — the bot reads them from `config/schedules/{weekday}.csv`; see §"Schedule configuration".)

The bot touches exactly two intranet tables. It reads `facilities` (the catalog, owned by intranet's
CSV pipeline) and writes `facility_single_schedules` (dated availability, one row per hour it
secures). It never touches `facility_schedules`, which is JCRC's recurring publication, nor
`facility_claims`, which is the CCAs'.

## 0. Pre-checks

- [ ] `go test ./... -count=1` is green locally (with a dockerized Postgres on `DATABASE_URL`).
- [ ] `docker build -t reboks-booking-bot:ci .` succeeds and
      `docker run --rm --entrypoint /usr/bin/chromium reboks-booking-bot:ci --version` prints a version.
- [ ] SSM `/<env>/app/reboks-booking-bot/DATABASE_URL` holds the **owner-role** pooler DSN
      (host = Supabase pooler, port 6543 transaction or 5432 session, `sslmode=require`).
      Set it: `aws ssm put-parameter --name /prd/app/reboks-booking-bot/DATABASE_URL --type SecureString --overwrite --value '<dsn>'`

## 1. intranet — schema migration (separate repo, FIRST)

- [ ] Merge & deploy the `db/changelogs/facilities/` domain, which must include
      `13.table.facility-single-schedules.sql`.
- [ ] Verify the table and its columns:
      `psql "$DATABASE_URL" -c "\d facility_single_schedules"`
      → `facility_id`, `date`, `hour` listed, unique on `(facility_id, date, hour)`.
- [ ] Verify the bot's role can write it (SELECT-only for `authenticated`, so the DSN below must be
      the owner): `psql "$DATABASE_URL" -c "INSERT INTO facility_single_schedules (facility_id, date, hour)
      SELECT id, CURRENT_DATE, 0 FROM facilities WHERE type='reboks' LIMIT 1 RETURNING id"`
      → one row; delete it again afterwards.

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

## 4. intranet — facilities catalog (separate repo)

This repo no longer reconciles the catalog. The 32 reboks courts are hand-maintained in intranet's
`data/facilities/reboks.csv` and applied by intranet's own plan/apply pipeline. The scrape in §3 only
produces the numeric ids the booking flow posts.

- [ ] Confirm intranet has applied the facilities dataset for this env.
- [ ] Verify: `psql "$DATABASE_URL" -c "SELECT count(*) FROM facilities WHERE type='reboks'"`
      → 32 rows (the deduped venue/sub-venue pairs).
- [ ] Verify every scheduled court resolves to a facility id — pre-warm logs
      `no facility id (missing from data/facilities/reboks.csv)` and silently skips the group
      otherwise, so a typo in a schedule CSV costs a whole venue's bookings:
      `make book-dry` → no such line in the log.

## Schedule configuration

Schedules are read from `config/schedules/{weekday}.csv` (baked into the image), NOT from any DB
table.
Edit the CSVs and rebuild the image to change what the bot books.
The `book` run reads facility IDs from the reconciled `facilities` table at pre-warm.

Do not confuse these CSVs with intranet's `facility_schedules`. The CSVs are what the bot *tries* to
book each weekday; `facility_schedules` is JCRC's recurring publication for non-reboks venues. The
bot writes neither, it publishes only what it actually secured, as `facility_single_schedules` rows.

The `priority` CSV column is the firing wave: at fire time all shots of the lowest priority tier
launch in parallel goroutines, the run waits for every shot of the tier to return, then the next
tier fires.
A failed shot drops to the channel-fed retry queue (3 retries, 1s/2s/4s backoff, 2 dedicated
workers) so retries never stall a wave.

Two EventBridge schedules run the same container with different env overrides:

| schedule  | wake  | FIRE_TIME | CATCHUP_DAYS | fires                                    |
|-----------|-------|-----------|--------------|------------------------------------------|
| morning   | 08:55 | 09:00:00  | 0            | the newly-opened date (today + 62) only  |
| afternoon | 11:55 | 12:00:00  | 7            | t-0 back to t-7, newest first (catch-up) |

The catch-up run collates against `facility_single_schedules` first and skips slot-hours already
secured.

## 5. reboks-booking — parity smoke (manual)

- [ ] One live `book --dry-run` (read-only searches; may surface a captcha → Telegram). Confirm it
      finds bookable slots for the scheduled waves and does NOT clear the cart / write the DB.

## 6. OCR captcha solver (OPTIONAL — off by default)

When `OCR_ENABLED=true`, the bot solves the captcha via OCR.space (`OCREngine=3`) first and, after 5
failed attempts, hands off to humans by **posting the captcha to the channel AND DMing the
`OCR_FALLBACK_CHAT_IDS` recipients** — a reply is accepted from the channel/linked chat or any
fallback DM. With `OCR_ENABLED` unset the behavior is unchanged (the Telegram-group human solver).
Validate before enabling in a scheduled run:

- [ ] **OCR accuracy (no live booking):** run a few real REBOKS captcha images through the bot's own
      OCR client. `make ocr-test IMG=path/to/captcha.png` (reads `OCR_API_KEY` from `.env` or
      `--api-key`). Confirm it prints the correct code for several samples — securimage is distorted,
      so treat OCR as best-effort with the human DM fallback as the safety net.
- [ ] **Live end-to-end (read-only):** `OCR_ENABLED=true make book-dry`. The dry-run logs in, runs
      real searches (surfacing a real captcha → OCR), but never clears the cart / checks out / writes
      the DB. Confirm OCR clears the live challenge (and watch whether re-fetching the image rotates
      the answer). If OCR fails 5×, confirm the fallback DMs `OCR_FALLBACK_CHAT_IDS` and a human reply
      is accepted.
- [ ] **Enable in prod:** set the GitHub Actions **secret** `OCR_API_KEY` and **variables**
      `OCR_ENABLED=true` + `OCR_FALLBACK_CHAT_IDS` (comma-separated numeric chat IDs; each recipient
      must `/start` the bot once). The `secrets` job in `3-prd-deploy.yml` syncs them to SSM on the
      next tagged deploy (guarded: unset → SSM keeps the Terraform `placeholder` and the feature stays
      off). Re-tag + `make deploy TAG=vX.Y.Z`.

## Rollback

- The bot write path tolerates a re-run: `InsertSingleSchedule` is `ON CONFLICT DO NOTHING` on
  `(facility_id, date, hour)`, so re-firing a wave never duplicates a row. Schedules are file-based
  (`config/schedules/*.csv`) — revert by rebuilding the image from the previous CSVs. To revert the
  schema, stop the bot first, then run the intranet changelog's `--rollback`.
- There is no FK between `facility_claims` and `facility_single_schedules` — a claim references
  `facilities` directly and is self-describing. So dropping the table deletes no claims, it only
  stops `facility_slots()` publishing those slots, and existing claims go invisible in the calendar
  while staying in the table. Resolve outstanding claims before rolling the table back.
