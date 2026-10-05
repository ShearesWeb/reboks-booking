# Preferred slots first, backups only when needed — Design

**Date:** 2026-10-05
**Status:** Design. Next steps: review, then plan, then implement.
**Requested by:** Zanea (hall booking coordinator), 2026-10-01 to 2026-10-05.

## Why

REBOKS is flagging the hall for booking too much. The bot books every listed court and hour on every day:

- **Too many courts.** Monday tennis tries all 13 courts × 2 hours, when each team needs 1 court.
- **Too many hours.** Rows ask for hours no team trains at.
- **Backup days.** The July rule ("book every sport every day") books sports on days they don't train, as insurance in case the real training day is lost.

Zanea's request: once a team's **preferred** slot is booked, stop booking its other slots. Book a backup only when the preferred slot was missed.

> "is there a way where by if the bot already successfully books the 'preferred' slot then they dont continue to book other timing slots for that venue anymore? … theres quite a few extra bookings (not complaining but reboks is)"

She defined the terms on 2026-10-05:
- "Preferred" means the slots in the sheets (and the bot).
- Most sports need **1–2 courts**.
- On Saturday, **Stadium Field 1 9am–12pm is preferred and Fields 2/3 are the backup**.
- Volleyball at UTSH should run **8, 11, 15 and 18 Dec** at 9–11pm, with 7–9pm as the alternative. 1 and 4 Dec are skipped because of finals.

## Decisions (agreed 2026-10-05)

| Question | Decision |
|---|---|
| How are backups handled within a run? | **Fire everything at 09:00, trim the cart before checkout** (approach B). Backups are grabbed at full speed, but only what a team needs is checked out. |
| Backup days (non-training days)? | **Only if training was missed.** A backup day fires for a team only if that team's training slot that week was missed. |
| Where does "preferred / how many / backup" live? | **A new `config/sessions.yaml`**, seeded from Sheet6 plus later updates. |
| How does the bot know what is already booked? | **Its own record in S3.** REBOKS has no page listing the account's group bookings (probed 2026-10-05). The bot's database is wiped nightly. |

## Non-goals

- Cancelling bookings already made. The bot never cancels.
- Changing the fire hot path: the concurrency cap, the venue search (#56/#57), retries and captcha are unchanged.
- Reading bookings Zanea makes by hand. The S3 record only knows what the bot checked out.
- Replacing the weekday CSVs. They stay the list of what *can* be fired.

## 1. Sessions file — `config/sessions.yaml`

### Schema

```yaml
sessions:
  - team: Tennis M                 # label for logs and the summary
    days: [mon, wed]               # weekly; or `dates:` for one-offs (exactly one of the two)
    hours: [19, 20]                # preferred start hours
    backup_hours: []               # optional: alternative hours if the preferred ones fail
    need: 1                        # courts per hour
    preferred: [Tennis Court 1]    # sub-venue names, exactly as in the CSVs
    backup: [Tennis Court 3, any]  # tried in order; `any` = any other court of the same venue+activity
    backup_days: [tue, thu]        # optional; only fired if a training day that week was missed
```

| Field | Rule |
|---|---|
| `team` | Required, unique. |
| `days` / `dates` | Exactly one is required. `days` uses `mon`…`sun`; `dates` uses ISO `YYYY-MM-DD`. |
| `hours` | Required, non-empty. Start hours 0–23. |
| `backup_hours` | Optional. Must not overlap `hours`. |
| `need` | Required, ≥ 1. |
| `preferred` | Required, non-empty. |
| `backup` | Optional. `any` may appear only last. |
| `backup_days` | Optional. Not allowed together with `dates`. Must not overlap `days`. |

### Claims

A session **claims** every CSV row (on the relevant weekday) whose sub-venue is in `preferred` or `backup`. With `any`, it claims every row that shares a venue and activity with a preferred court. A claim covers only that row's hours that appear in `hours` or `backup_hours`.

1. **A claimed row fires only on dates where one of its sessions applies.** A session applies on:
   - its training days or explicit dates;
   - its backup days, if the backup-day check passes (see §3).

   On any other date the claimed hours are not fired. This removes most extras. For example, UTSH 2 currently fires 9–11pm every weekday at priority 25. Afterwards it fires only on the volleyball dates, plus wherever another session lists it as a backup.
2. **Unclaimed rows fire exactly as today.** The behaviour change is limited to what the file covers. The implementation plan includes a step that lists every unclaimed row for the owner to review.
3. A row may be claimed by several sessions. For example, UTSH 2 is volleyball's preferred venue and basketball M's Wednesday backup. It fires if any of those sessions applies.

### Validation at startup

Startup fails with a clear error, so the operator sees it at the first dry run and not at 09:00, if:
- any field breaks the rules in the table above;
- any `preferred` or `backup` court matches no CSV row on any of the session's days;
- any session hour has no CSV row carrying it for a preferred court.

If a session's `dates` are all in the past, it is ignored with a log line.

### Seeding and data review

`config/sessions.yaml` v1 is drafted from `Training Venue Bookings_External.xlsx` (Sheet6) plus later updates:
- squash 5–11pm on Mon/Wed/Thu, courts 1 & 2 together (2026-08-07);
- table tennis Mon/Wed 7–11pm;
- swimming lanes 4–6;
- fields 4–7pm (2026-09);
- Saturday softball → Stadium F1 (2026-10-05);
- volleyball dates.

The owner review sheet is `sheares-training-sessions.csv`, which was sent to Zanea on 2026-10-05. Open data questions:

| Question | Affects |
|---|---|
| Backup day(s) per team, if any | `backup_days` for every team |
| Handball F Wed 7–9pm still a training? | Handball F `days` |
| Basketball F on Thu? | Basketball F `days` |
| Squash: Mon/Wed/Thu 5–11pm (Aug update) or the sheet's Mon/Thu 5–7pm? | Squash `days`/`hours` |
| Swimming: lanes 1/2 (sheet) or 4–6 (bot)? | Swimming `preferred` |
| Stadium F1 at 9–11pm: one booking shared by Football M/F and Frisbee? | Merged session vs three |
| Touch Rugby M and F: one field each, or shared? | `need` |
| Table tennis: how many tables? | `need` |
| Fields 4–7pm: which team and which days? | New session, or stays unclaimed |
| Badminton (no training): still book it? | Stays unclaimed, or row removed |

Until an answer arrives, the drafted file keeps today's behaviour for that row: the row is left unclaimed, or `backup_days` is omitted. A missing answer never removes a booking the hall currently gets, except where the decisions above already say so.

The volleyball 7–9pm backup needs a UTSH 2 daytime row (`Volleyball (Halls/RCs)`, 19:00 20:00) that doesn't exist yet. Per the no-assumed-availability rule, a read-only off-peak search of UTSH 2 on a December date must confirm those hours are offered before the row is added.

## 2. What a run does

### Building shots (before 09:00)

For each date in the window (the target date, plus the catch-up dates on the 12:00 wave):

1. Work out which sessions **apply** (§1, §3).
2. Build shots as today from the weekday CSV. Then drop the hours of any claimed row whose sessions don't apply on that date.
3. **Fire order**, using the existing per-date priority sort with two new bands:
   1. **Preferred** candidates of applying sessions, at their CSV priority.
   2. **Backup** candidates (backup courts, backup hours, backup days), at CSV priority + 100.
   3. **Unclaimed** rows, at CSV priority + 200.

   So backups still fire at 09:00 speed but never ahead of anyone's preferred slot. A row that is preferred for one session and backup for another takes the better band.

The fire itself (concurrency cap, venue search, retry queue) is unchanged.

### Trim before each checkout

`finalize` already strips unintended items through `PruneCartExcept(keep)`. The new trim plugs into the same `keep` function, after the existing positional guard.

Per date, sessions are processed in fire order. Each cart item is assigned to at most one session. For session S:

1. **Held:** S's claimed slots already booked are counted first. These come from the S3 record or from an earlier checkout in this run. Held slots count toward `need`. They can't be dropped because they are already booked.
2. **Preferred-hours plan:** for each hour in `hours`, pick up to `need − held(h)` unassigned cart items on S's claimed courts. Rank them by:
   1. tier: preferred courts first, then each backup entry in order, with `any` last;
   2. coverage, highest first: how many of S's hours that court holds, in the cart plus held. This keeps a team on one court for the whole session;
   3. CSV row order.
3. **Satisfied:** every hour in `hours` has `need` courts, counting held and picked. If so, keep the picks.
4. Otherwise, if `backup_hours` is set and every backup hour can be covered the same way, keep the backup-hour picks and **drop the partial preferred picks**. Held slots stay. This avoids a three-hour mix like 21:00 plus 19:00–20:00.
5. Otherwise keep the partial preferred picks. A partial session beats nothing, and the second pass may complete it.
6. Every other cart item claimed by S and not kept is dropped, unless a later session also claims it. In that case it stays available to that session.

**Unclaimed** cart items are kept, as today.

Each run logs one line per session and date:

```
trim [Tennis M 2026-12-07]: satisfied · keep Court 1 @19,20 · drop Court 3 @19,20, Court 6 @19
trim [Softball 2026-12-12]: preferred missed → backup · keep Multipurpose Field 2 @9,10,11
trim [Volleyball 2026-12-08]: backup hours · keep Whole Sports Hall 2 @19,20 · drop @21
```

### Second pass

`missedAfterCheckout` keeps working per court, as in #52. Before re-firing, shots are filtered:
- shots of **satisfied** sessions are dropped, both preferred and backup;
- shots of **unsatisfied** sessions stay;
- unclaimed shots stay, as today.

After the second-pass fire, the trim runs again. This time it counts the first checkout's bookings as held.

### Dry run

There is no cart in a dry run. The trim runs on the in-window rows each shot *would* have posted and logs the same `trim [...]` lines. This makes the behaviour checkable off-peak with `book --dry-run --no-db` before going live.

### 12:00 catch-up

Same logic per date. Because the S3 record holds earlier checkouts, the catch-up also stops re-firing slots the bot already booked. This fixes the existing "pre-booked is always 0" bug (`collateShots` gets its `booked` set from the record).

## 3. The S3 booking record

### Layout

- Bucket: `${env}-app-${project_name}-bookings-${account_id}`. It has a public-access block like the model-artifacts bucket. Versioning is off. A lifecycle rule expires objects after 120 days.
- One object per target date: `bookings/2026-12-07.json`:

```json
{
  "date": "2026-12-07",
  "slots": [
    {"venue": "Kent Ridge - Outdoor Tennis Courts", "sub": "Tennis Court 1",
     "activity": "Tennis Court 1 to 13 (Halls/RCs)", "hour": 19,
     "checked_out_at": "2026-10-06T09:00:31+08:00"}
  ]
}
```

The record stores raw booked slots, not sessions. Sessions are derived when the record is read, so editing `sessions.yaml` never invalidates old records.

### Writes

After every **successful live checkout** (first and second pass, every wave), the bot does a read-merge-write of each affected date's object, deduplicated by (venue, sub, activity, hour). Dry runs never write.

There is only one writer at a time: waves are minutes apart and each finishes in well under 15 minutes. A failed write is logged as `WARN record:` and the run continues. The booking itself already succeeded.

### Reads

At run start, during login and warm-up so there's no hot-path cost, the bot GETs the objects for:
- every date in the window;
- the other dates in each window date's Monday–Sunday week, for the backup-day check.

That is at most about 14 small GETs. A missing object means nothing has been booked for that date.

### Backup-day check

For session S and a backup-day date D in week W:

```
missed = training occurrences of S in W before D, whose date has already been fired, that are not satisfied in the record
taken  = backup occurrences of S in W before D that are satisfied in the record
fire S's backup on D  ⇔  missed − taken > 0
```

Training days later in the week aren't known yet, because they're fired on later mornings, so they never trigger a backup. A backup day earlier in the week than any training day therefore never fires. That's accepted: it's the "fewest extras" side of the trade.

A training date inside a blackout range (`blackout_dates`, #55) is not an occurrence. It is never missed, so it never triggers a backup.

**First week after launch:** training dates fired before the record existed have no object, so they read as missed and their backup days fire. That's the fail-open default, and it is today's behaviour. From the second week the record is complete.

### Infra

- `infra/s3.tf`: the bucket, public-access block and lifecycle rule. It is output as `bookings_bucket`.
- `infra/iam.tf`: a task-role policy allowing `s3:GetObject` and `s3:PutObject` on `bookings/*` in that bucket only.
- `infra/ecs.tf`: `BOOKINGS_BUCKET` in the bot container's environment.
- Go: add `github.com/aws/aws-sdk-go-v2` (`config`, `service/s3`), behind a small `RecordStore` interface (`Load(ctx, isoDates) (map[string][]Slot, error)` and `Merge(ctx, iso, slots) error`). Tests use an in-memory fake.

## 4. Errors, testing, rollout

### Failure modes

| Failure | Behaviour | Why |
|---|---|---|
| `sessions.yaml` invalid | Startup error (the run fails, and Telegram reports it as for any failed run) | Visible at the first dry run, never a silent half-config |
| S3 read fails or `BOOKINGS_BUCKET` empty | `WARN`; treated as "nothing booked", so backup days fire and held is 0 | Missing a training session is worse than an extra booking; this equals today's behaviour |
| S3 write fails | `WARN`; the booking stands | Next days may book a backup they didn't need (an extra, not a loss) |
| Trim panics or errors | Fall back to today's prune (keep every intended item) and log `WARN trim:` | Never lose a preferred slot over a trim bug |
| A session's preferred court is closed or blocked all term | Its backups win at 09:00 speed as before; trim keeps them | Same outcome as today, minus extras |

### Tests

Pure units, TDD:
- **Sessions parsing and validation:** every rule in §1, plus claims resolution against the real `config/schedules/*.csv` and `config/sessions.yaml` (like `TestScheduleRowsResolveAgainstCatalog`).
- **Applies:** training day, explicit dates, past dates ignored, and the backup-day check (missed, taken, later-in-week training ignored, early backup day never fires).
- **Trim planner, table-driven:**
  - preferred present → backups dropped;
  - preferred missing → first backup kept;
  - `need: 2`;
  - coverage keeps one court across hours;
  - backup hours swap drops partial preferred hours;
  - held slots count toward need;
  - a shared row serves the first session only;
  - unclaimed items untouched.
- **Fire bands:** preferred < backup < unclaimed; a dual-claimed row takes its best band.
- **Second-pass filter:** satisfied sessions' shots are removed.
- **Record:** merge dedup, the missing object case, and the `RecordStore` fake used by `Run` tests.
- **`Run` integration** with the existing fake searcher: a live run where the preferred court is in the cart checks out exactly `need` courts. A dry run logs the `trim` lines.

Live, read-only, off-peak: `REBOKS_SESSIONS=on book --dry-run --no-db` against a Monday and a Saturday target. Read the `trim` lines.

### Rollout

1. The switch is env `REBOKS_SESSIONS`: `on` enables it, and empty (the default) means today's behaviour exactly. Rollback is to empty it.
2. Ship with `sessions.yaml` v1 holding only the rows Zanea has confirmed. Unconfirmed teams stay unclaimed, which is today's behaviour.
3. Dry-run off-peak (above), then the prod dry-run smoke test (ECS `run-task`, past `FIRE_TIME`), then enable.
4. For the first week, compare per day:
   - bookings checked out per team against `need`;
   - `trim` lines showing "preferred missed → backup";
   - REBOKS flagging (from Zanea).

   **Rollback trigger:** any day where a team that had a free preferred or backup slot at fire ended with nothing.

## Already shipped separately (not part of this work)

- #55: weekend rule and finals blackout (21 Nov – 5 Dec). Saturday is currently stadium at priority 0 plus Fields 2/3 at priority 1. Once this design is live, the Softball session's trim keeps only one of them.
- #57: one search per venue for tennis. It is independent. The trim works the same whether a court came from a venue search or a per-court search.
