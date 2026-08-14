# reboks-booking

This program books the training slots of Sheares Hall on [NUS REBOKS](https://reboks.nus.edu.sg).
REBOKS opens a new date 62 days in advance, at an exact time. Many groups try to book the same
courts at that time. This program starts approximately 5 minutes before that time. It logs on
through NUS SAML. It prepares the REBOKS session. Then it sends all of the booking requests at
the exact second when REBOKS opens the new date.

The program writes each hour that it books into the `facility_single_schedules` table of the
intranet. Then it sends a summary to Telegram.

The program runs two times each day on AWS ECS Fargate. AWS EventBridge Scheduler starts it.
No operator is necessary.

## Words in this document

| Word | Meaning in this document |
|---|---|
| shot | One request for one court, on one date, at one hour. |
| wave | All of the shots that have the same priority. The program sends a wave in parallel. |
| fire time | The time when the program sends the shots. The `FIRE_TIME` variable sets it. |
| pre-warm | The phase before the fire time. The program prepares the session in this phase. |
| catch-up | A run that also tries older booking dates. The count comes from the `CATCHUP_DAYS` variable. The program counts back from the target date, not from today. |
| target date | The new date that REBOKS opens on this day. It is today plus `booking_window_days` (62) days. |

## Functions

- **Log on.** The program uses headless Chrome (`chromedp`) for the NUS ADFS/SAML flow. Then it
  gives the `reboks.nus.edu.sg` cookies to a `net/http` client. The client does all of the
  subsequent requests.
- **Pre-warm.** The program selects the booking group. It opens the exclusive session. It reads
  the facility identifiers. It sends a keepalive request each 30 seconds. It also solves the
  captcha in this phase, because only one request is in flight at this time.
- **Send the shots.** At the fire time, the program sends the wave with the lowest priority
  number. Each shot in the wave runs in its own goroutine. The program waits for all of the
  shots in the wave. Then it sends the next wave. A shot that fails goes to a retry queue. The
  queue has 2 workers. It makes a maximum of 3 more attempts, after a delay of 1, 2 and 4
  seconds. Therefore a delay does not stop a wave.
- **Complete the booking.** The program does the checkout of the cart. It writes each hour into
  `facility_single_schedules`. Then it sends a summary to Telegram. The summary shows the result
  for each priority. The program sends this summary after a success, after zero bookings, and
  after a failure.

## Sequence of a run

```mermaid
flowchart TD
    A[EventBridge cron<br/>08:55 or 11:55 SGT] --> B[ECS Fargate task<br/>reboks book]
    B --> C[Log on with SAML<br/>headless Chrome]
    C --> D[Pre-warm: select the group,<br/>open the session, read the facility IDs]
    D --> E[Keepalive each 30 s.<br/>Solve the captcha.]
    E --> F{Is this a catch-up run?}
    F -->|CATCHUP_DAYS is more than 0| G[Compare with facility_single_schedules.<br/>Remove the hours that are booked.]
    F -->|CATCHUP_DAYS is 0| H
    G --> H[Wait for the fire time]
    H --> I[Send wave 0<br/>parallel shots]
    I --> J[Send wave 1 to wave N]
    I -.a shot fails.-> R[Retry queue<br/>2 workers, 3 attempts, 1/2/4 s]
    J -.a shot fails.-> R
    R -.the shot is successful.-> K
    J --> K[Remove the other cart items.<br/>Do the checkout.]
    K --> L[(Write facility_single_schedules)]
    L --> M[Send the Telegram summary]
```

The `--dry-run` option stops before the steps that make a change. The program does the real
searches. Therefore a real captcha can occur. But the program does not clear the cart. It does
not do the checkout. It does not write to the database. It also does not send a Telegram
summary.

## Schedules in production

Two EventBridge schedules start the same image. Each schedule sets different variables. The file
`infra/config/prd.tfvars` holds these values.

| Schedule  | Cron (SGT)     | `FIRE_TIME` | `CATCHUP_DAYS` | Booking dates |
|-----------|----------------|-------------|----------------|---------------|
| morning   | `55 8 * * ?`   | `09:00:00`  | `0`            | Only the target date (today plus 62 days). |
| afternoon | `55 11 * * ?`  | `12:00:00`  | `7`            | The target date back to the target date minus 7 days (today plus 55 days). The newest date is first. |

The `FIRE_TIME` and `CATCHUP_DAYS` variables replace the values in `config/settings.yaml`.
Therefore one image is sufficient for the two schedules.

REBOKS opened the older dates of the catch-up run on the previous days. Therefore the catch-up
run gets the slots that the earlier runs did not get. The catch-up run first reads
`facility_single_schedules`. It removes the hours that are already in the table. For the target
date, a shot that fails gets one immediate retry, with no delay. This is correct, because another
group takes a contested slot in less than one second.

## The database tables

The hall gives its facilities to the CCAs through the intranet. But the hall can give a REBOKS
court only after it holds the booking. Therefore the sequence is:

1. This program books the court in REBOKS.
2. This program writes the hour into `facility_single_schedules`.
3. The intranet shows the hour to the CCAs.
4. A CCA claims the hour in the intranet.

One line of `facility_single_schedules` is one hour of one court, on one date:

| Column | Contents |
|---|---|
| `facility_id` | The court. The value comes from the `facilities` table. |
| `date` | The date. |
| `hour` | The start hour, as an integer between 0 and 23. |

The table also has an `id` column and a `created_at` column. The database sets these two values.
The program writes only the three columns in the table above. The columns
`(facility_id, date, hour)` have a UNIQUE constraint. Therefore the program can use an
`ON CONFLICT DO NOTHING` condition.

Step 4 is not possible without step 2. The `internal.validate_facility_claim()` function of the
intranet permits a claim only for an hour that a schedule shows. The function reads
`facility_schedules` and `facility_single_schedules`. If it finds no line, the claim gets this
error:

```
No published schedule offers facility % at hour % on %
```

This program uses four tables of the intranet in different ways:

| Table | Contents | This program |
|---|---|---|
| `facility_single_schedules` | The availability for one date. | It writes the lines. It also reads the lines in a catch-up run. |
| `facilities` | The courts and the other facilities of the hall. | It reads the lines only. It gets the identifier of each court. |
| `facility_schedules` | The availability that occurs each week. JCRC writes it. | It does not use this table. |
| `facility_claims` | The booking of a CCA, with a status. JCRC approves it. | It does not use this table. |

Row-level security is active on `facility_single_schedules`. The web application has permission to
read the lines only, because this program is the sole program that writes them. Therefore the
program must connect as the owner of the table. The `DATABASE_URL` value in the SSM Parameter
Store must hold the DSN of the owner.

The intranet repository (`ShearesWeb/intranet`) controls the schema of these tables. The
changelogs in its `db/changelogs/facilities/` directory are the correct data. This section gives
only the interface between the two programs.

## Contents of the repository

| Path | Contents |
|---|---|
| `cmd/reboks/` | The command-line entry point and the three subcommands: `book`, `catalog`, `ocr-test`. |
| `internal/auth/` | The NUS ADFS/SAML logon with `chromedp`. It returns the cookies. |
| `internal/reboks/` | The HTTP client for REBOKS. It does the CSRF tokens, the search, the cart, the checkout and the catalog requests. |
| `internal/booking/` | The control of a run: the schedules, the pre-warm, the waves, the retry queue and the summary. |
| `internal/catalog/` | It reads the facility endpoints. It writes `config/reboks-catalog.json`. |
| `internal/config/` | It reads `.env`, `settings.yaml` and the catalog. It makes the database DSN. It applies the variable overrides. |
| `internal/db/` | The `pgxpool` store. It reads `facilities`. It writes `facility_single_schedules`. |
| `internal/notify/` | The Telegram captcha help, the OCR.space solver and the summaries. |
| `internal/model/` | The common data structures. |
| `config/` | `settings.yaml`, `reboks-catalog.json` and `schedules/{weekday}.csv`. |
| `infra/` | The Terraform code: ECR, the ECS cluster and task, the EventBridge schedules, IAM, SSM and the security group. |
| `scripts/` | `gen_schedules.py`. It writes only the `priority` column of the schedule files. |
| `docs/` | [`RUNBOOK.md`](docs/RUNBOOK.md) for the deploy steps. [`catalog.md`](docs/catalog.md) for the venue names. The design documents and the plans. |

## How to start

You must have these items:

- Go 1.26 or a later version.
- Chrome or Chromium for `chromedp`. Set `CHROME_BIN` if the program is not in the default macOS
  location.
- Docker. The tests in `internal/db` start their own temporary `postgres:16` container.
- A NUS account that can make bookings in REBOKS.
- The password of the Supabase database.

Then do these steps:

```bash
cp .env.example .env      # Put your values in the new file.
make test                 # Run the unit tests and the database tests.
make catalog              # Read the REBOKS catalog. Write config/reboks-catalog.json.
make book-dry             # Do a run that makes no change.
```

The `make help` command shows all of the targets. These targets are the most useful ones:

| Target | Function |
|---|---|
| `make build` | Make the `./reboks` program. |
| `make check` | Run `go vet` and the tests. |
| `make book-dry` | Do a run that makes no change. Add `OCR_ENABLED=true` to test the OCR path. |
| `make book` | **Make real bookings.** You must type `fire` to continue. |
| `make ocr-test IMG=captcha.png` | Send one captcha image to OCR.space. |
| `make docker-book-dry` | Do a run that makes no change, in the production image. It uses `.env`. |
| `make deploy TAG=vX.Y.Z` | Start the production deploy for a tag that exists. |
| `make logs` or `make logs-last` | Show the log of the ECS task. |

The Supabase pooler is not available from a usual client. Use this command to test the wave
diagnostics without the database:

```bash
go run ./cmd/reboks book --dry-run --no-db
```

With the `--no-db` option, the program reads the permitted facilities from the local catalog.

## Configuration

### The `config/settings.yaml` file

| Key | Function |
|---|---|
| `booking_window_days` | The count of days in advance that REBOKS permits. The value is 62. |
| `fire_time` | The default fire time. The `FIRE_TIME` variable replaces it. |
| `catchup_days` | The count of older dates in a run, back from the target date. The `CATCHUP_DAYS` variable replaces it. |
| `keepalive_interval_seconds` | The interval between the keepalive requests in the pre-warm phase. |
| `group_sid`, `group_one`, `group_two` | The REBOKS group and the booking context. |

### The `config/schedules/{weekday}.csv` files

These files show what the program must book. The image contains the files. No database table
holds this data. Each line has one venue, one sub-venue, one activity, and a list of start
hours. A space is between the hours.

```csv
priority,venue,sub_venue,activity,hours
0,Kent Ridge - Stadium,Stadium Field 1,Stadium Field No 1 (Halls/RCs),19:00 20:00
2,Kent Ridge - Outdoor Handball/Netball Courts,Outdoor Handball Court 1,Handball (Halls/RCs) - After Hours (Start 9.30pm),21:00 22:00
```

- The `priority` value gives the wave. The program sends wave 0 first, and it sends all of the
  shots of wave 0 in parallel. The program waits for the full wave. Then it sends wave 1.
- The venue, the sub-venue and the activity must be the same as the REBOKS values. Copy these
  values from [`docs/catalog.md`](docs/catalog.md).
- An incorrect line stops the program immediately, before the fire time. The error message gives
  the name of the file.
- If a weekday file is not available, the program books nothing on that day.
- To change the bookings, change the files. Then make a new image.

### The variables

In a local run, the program reads the variables from `.env` with `godotenv`. In production, the
values come from the SSM Parameter Store.

| Variable | Necessary | Remarks |
|---|---|---|
| `NUS_USERNAME`, `NUS_PASSWORD` | Yes | The NUS SAML account. |
| `DB_PASSWORD` | Yes | The password of the Supabase database. Do not use the `service_role` key. |
| `PROJECT_REF` | Yes | The Supabase project reference. It gives the pooler user `postgres.<ref>`. |
| `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER` | No | These variables replace the parts of the DSN. |
| `TELEGRAM_BOT_TOKEN`, `TELEGRAM_CHAT_ID`, `TELEGRAM_LINKED_CHAT_ID` | No | The captcha help and the summaries. |
| `OCR_ENABLED`, `OCR_API_KEY`, `OCR_FALLBACK_CHAT_IDS` | No | The automatic captcha solver. The key is necessary if `OCR_ENABLED` is `true`. |
| `FIRE_TIME`, `CATCHUP_DAYS` | No | EventBridge sets these variables for each schedule. |
| `CHROME_BIN` | Local runs only | The location of Chrome or Chromium for `chromedp`. |

The `config.LoadEnv` function makes the DSN for each subcommand. Therefore the `catalog`
subcommand also needs `DB_PASSWORD` and `PROJECT_REF`. But it does not use the database. The
`ocr-test` subcommand reads only `OCR_API_KEY`.

## The captcha

REBOKS puts a captcha image on the search page. The image is difficult to read. The program has
two methods:

- **A person gives the answer (the default method).** The program sends the image to the
  Telegram chat. Then it waits for an answer. The program accepts an answer from the channel or
  from its discussion group.
- **The OCR method (optional).** Set `OCR_ENABLED` to `true`. The program sends the image to
  OCR.space and uses engine 3. It makes a maximum of 5 attempts. After 5 failures, it asks the
  persons: it sends the image to the channel and to each identifier in
  `OCR_FALLBACK_CHAT_IDS`. It accepts an answer from any of these chats. Each person must send
  `/start` to the bot one time.

The program solves the captcha in the pre-warm phase, before the parallel shots. The shots use
the answer from the pre-warm phase. Test the accuracy of the OCR method with `make ocr-test`
before you use it in production. For more data, read the OCR section of
[`docs/RUNBOOK.md`](docs/RUNBOOK.md).

## Deployment

The `.github/workflows/` directory holds three workflows:

1. **`1-feature-branch-ci.yml`.** It runs for each pull request to `main`. It does the build, it
   runs `go vet`, it runs all of the tests, and it makes the Docker image. The database tests
   start their own Postgres container.
2. **`2-mr-tag.yml`.** It runs after a push to `main`. It makes a new `vX.Y.Z` tag.
3. **`3-prd-deploy.yml`.** You must start this workflow manually, from a tag. The jobs are in
   this sequence: `validate`, then `infra` (the Terraform apply), then `secrets` (a copy of the
   GitHub secrets and variables to SSM), then `app` (the new image in ECR and the new ECS task
   definition).

To do a deploy, use `make deploy TAG=vX.Y.Z`. Then use `make watch` and `make logs`.

The production image is Debian slim with Chromium. The entry point of the container is
`timeout -k 30 1500`. Therefore the system stops a run that is too long with SIGTERM, and the
program can still send its Telegram summary.

The file [`docs/RUNBOOK.md`](docs/RUNBOOK.md) gives the sequence of the deploy steps, the
relation to the schema of the intranet repository, the catalog procedure, the tests before a
deploy, and the rollback procedure. Read this file before a deploy.

## Cautions

- The `make book` command makes **real bookings** in the production REBOKS system and in the
  production database. You must type `fire` to continue. Use `make book-dry` for your tests.
- The program uses only two tables of the intranet. It **reads** `facilities`. It **writes**
  `facility_single_schedules`. It must not use the two other tables. For more data, read the
  section "The database tables".
- The database write has an `ON CONFLICT DO NOTHING` condition on `(facility_id, date, hour)`.
  Therefore a second run of the same wave does not make a duplicate line.
- The repository contains `config/reboks-catalog.json`, and the image contains this file. If
  REBOKS changes the venues or the activities, make the file again with `make catalog`. Then
  commit the new file.

## More data

- [`docs/RUNBOOK.md`](docs/RUNBOOK.md) — the deploy steps, the operations, the rollback, and the
  OCR method in production.
- [`docs/catalog.md`](docs/catalog.md) — all of the venue, sub-venue and activity names.
- [`docs/superpowers/specs/`](docs/superpowers/specs/) — one design document for each function.
- [`docs/superpowers/plans/`](docs/superpowers/plans/) — the plans for these functions.
