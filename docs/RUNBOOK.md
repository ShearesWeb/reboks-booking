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

- [ ] Merge & deploy the `db/changelogs/facilities/` domain (intranet `v5.0.0` or later), which must
      include `13.table.facility-single-schedules.sql`.
- [ ] Verify the table and its columns:
      `psql "$DATABASE_URL" -c "\d facility_single_schedules"`
      → `facility_id`, `date`, `hour` listed, unique on `(facility_id, date, hour)`.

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

## Schedule configuration

Schedules are read from `config/schedules/{weekday}.csv` (baked into the image), NOT from any DB
table.
Edit the CSVs and rebuild the image to change what the bot books.
The `book` run reads facility IDs from the reconciled `facilities` table at pre-warm.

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
      off). Merge anything to `main` (the auto-deploy syncs them), or re-deploy the current tag with
      `make deploy TAG=vX.Y.Z`.

## Deploy

Deploys are automatic. A merge to `main` runs `2-mr-tag.yml`, which bumps the patch version, pushes
`vX.Y.Z`, then **calls** `3-prd-deploy.yml` as a reusable workflow — the tag travels as an input, not
as a git ref (a tag pushed with `GITHUB_TOKEN` triggers nothing). One run shows `tag` plus
`deploy / validate|infra|secrets|app`. Watch it with `make runs` / `make watch`.

- **Booking-window guard.** `validate` runs `scripts/deploy_window_guard.sh` and fails the deploy
  inside **08:45–09:15** and **11:45–12:15 SGT** — the real `book` task fires at 08:55/11:55 and a
  mid-run task-def revision or `terraform apply` can lose bookings. Re-run after the window with
  `make deploy TAG=vX.Y.Z`, or override with `make deploy TAG=vX.Y.Z FORCE=true`. The window logic is
  covered by `make guard-test`.
- **Manual / rollback deploy.** `make deploy TAG=v2.6.0` dispatches the same four jobs with a `tag`
  input (no longer `--ref`). `infra` and `app` check out that tag. `validate` checks out the ref the dispatch ran on — the default
  branch, when you use `make deploy` — so the guard script exists even for an old tag. **Do not add
  `--ref <tag>`** to the dispatch: `validate` would then check out the old tag, where the guard script
  does not exist, and the run fails with `no such file or directory`.
- **Serialized.** The `prd-deploy` concurrency group never cancels a deploy that has already
  started — a cancelled run can leave the task definition behind the pushed image. A deploy that is
  still *pending* can be superseded by a newer one, because GitHub keeps one pending entry per group.
  That is safe: it applied nothing, and production converges on the newest tag.
- **Every merge applies Terraform** and bumps a patch version, including docs-only merges. Expected,
  not a fault.
- **Every merge also builds, vets, and tests first.** The `verify` job in `2-mr-tag.yml` runs before
  the tag exists, because `main` cannot require a status check on this plan and the PR check runs
  against the merge ref, not against the commit that lands.

## Rollback

- **Image rollback** is in `## Deploy` above: `make deploy TAG=<older tag>`. The items below cover
  the DB and the schedules.
- The bot write path tolerates a re-run: `InsertSingleSchedule` is `ON CONFLICT DO NOTHING` on
  `(facility_id, date, hour)`, so re-firing a wave never duplicates a row. Schedules are file-based (`config/schedules/*.csv`) — revert by rebuilding the image
  from the previous CSVs. To revert the schema, stop the bot first, then run the intranet migration's
  `--rollback`.
