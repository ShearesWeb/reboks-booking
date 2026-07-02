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

## Schedule configuration

Schedules are now read from `config/schedules/{weekday}.csv` (baked into the image), NOT from the `booking_schedules` table. Edit the CSVs and rebuild the image to change what the bot books. The `book` run reads facility IDs from the reconciled `facilities` table at pre-warm.

## 6. reboks-booking — parity smoke (manual, before retiring yaml)

- [ ] One live `book --dry-run` (read-only searches; may surface a captcha → Telegram). Confirm it
      finds bookable slots for the seeded waves and does NOT clear the cart / write the DB.

## 7. Retire bookings.yaml

- [ ] Delete `src/config/bookings.yaml` from the working tree (kept in git history). See cutover task.

## 8. OCR captcha solver (OPTIONAL — off by default)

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

- The bot read path tolerates a re-run: `reconcile` is idempotent (ON CONFLICT), `seed-schedules`
  upserts are convergent. To revert the schema, stop the bot first, then run the intranet
  migration's `--rollback`.
