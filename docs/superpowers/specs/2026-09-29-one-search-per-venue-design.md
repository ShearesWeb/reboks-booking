# One search per venue (tennis first) — design

Date: 2026-09-29
Status: approved in conversation, pending written-spec review

## Goal

Make the 09:00 fire reach REBOKS sooner, so fewer contested slots are lost to
other halls, **without booking fewer slots than today**. Scope for this change:
tennis only.

## Why this works (established, not assumed)

- REBOKS handles each login's requests roughly one at a time: ~170 ms each
  alone; six in flight give ~7 req/s instead of ~33. More in-flight requests
  lengthen the queue, and add-to-cart requests wait in the same queue. On
  2026-09-26 the stadium after-hours slots were lost in the ~3 s their add
  spent queued (another booker took them; REBOKS then substituted 7am/8am).
- A group-booking search with `group_subvenue_filter=` (empty) returns every
  court of that venue+activity in one response (tennis, 2026-11-20: 73–80 rows
  across 11 courts, ~557 ms).
- One add-to-cart can carry rows from several courts: `result="2|9"` with the
  server's blank-court `#params` token (`732|266|6|<date>|<date>||5|||`) put
  exactly Tennis Court 10 and Tennis Court 11 10:00 in the cart (tested
  2026-09-28 off-peak, cart emptied afterwards).
- Tennis is 13 searches per fire today; it becomes 1. The fire drops from
  53–63 searches to 41–51.

## Honest expectation

Tennis itself gains little: on Nov 16–24 only 10 of 182 wanted weekday tennis
court-hours were lost in the 09:00 race (55 went to advance blocks by NUS Tennis
/ Medical Club, 42 were never released). The payoff is 12 fewer requests in the
queue, so basketball and handball (34 and 20 race-lost hours in that window)
should reach REBOKS sooner. The measurement therefore looks at every venue's
add timing, not only tennis.

## Design

### Switch

- New env var `REBOKS_VENUE_SEARCH`: comma-separated venue names (exact
  catalog venue strings) to search as a whole. Whitespace trimmed; empty
  entries ignored.
- Code default: empty ⇒ behaviour identical to today.
- `infra/ecs.tf` sets it to `Kent Ridge - Outdoor Tennis Courts`.
- Rollback: clear the variable and deploy.

### Grouping step — `mergeVenueShots`

Runs on each date's shot list immediately before it is fired (first pass,
second pass, retries).

- Groups shots with the same venue **and** activity, only when the venue is
  listed and the group has ≥ 2 shots. Everything else passes through untouched.
- The merged "venue shot" takes the position of its first member in the list
  (priority order preserved) and keeps the member shots inside it.
- Member `Wanted` maps are shared references, so crossing an hour off through
  the venue shot updates the member's own shot. Nothing downstream needs to
  know merging happened.

### Firing a venue shot

1. One search with the members' activity and venue ids and an empty
   subvenue id, through the existing captcha-aware search path.
2. Keep a row only if its sub-venue is a member **and** its start hour is on
   the hour and still wanted by that member (`inWindowRows`, made
   court-aware). Rows for other courts (tennis 1–3, courts already booked)
   are ignored.
3. One add-to-cart listing every kept row number, using the server's
   `#params` token (fallback: `BuildParams` with an empty subvenue id).
4. On success, delete each added hour from the matching member's `Wanted`
   and log `  <Sub> <date>: added N hour(s), M still wanted` per member, in
   today's format.
5. Log one diagnostic line per venue search: venue, date, courts covered,
   rows parsed, rows posted, and seconds after fire time.

### Unchanged, still per court

Collation of pre-booked hours, `idBySlot`, the pre-checkout prune (which now
logs what it removes), checkout, the DB write, the summary and its tiers, and
the post-checkout re-queue (#52). The second pass re-groups whatever tennis
members are still missing, so it also costs one search.

## Failure handling

| case | behaviour |
|---|---|
| Search response is not a booking page (timeout, `""`, sign-in page) | **One immediate retry**, venue shots only. A valid page with no free slots is not retried. |
| Add-to-cart non-OK | Nothing crossed off; no immediate retry (the add may have partly landed). Checkout's prune/reconcile handles what reached the cart; the second pass re-fires the venue shot. |
| Row-number shift (competitor books an earlier row) | Wrong slots are pruned and logged, #52 re-queues the hours, the second pass re-fires grouped. Accepted risk, measured below. |
| Courts wanting different hours | Filter is per court. |
| Captcha | Same path as per-court searches. |
| Dry-run | Search and log only; never adds. |
| Venue not listed / switch empty | No grouping; exact per-court behaviour. |

## Testing (written first, fake searcher)

- `mergeVenueShots`: merges only listed venues, same activity, ≥ 2 shots;
  keeps priority position; leaves other venues and single-court groups
  untouched; empty switch is the identity.
- Court-aware in-window filter: keeps only member courts at hours each court
  wants; drops off-hour rows and non-member courts.
- Venue fire: exactly one search with an empty subvenue filter and exactly one
  add listing all kept rows; hours crossed off the right members.
- Broken page ⇒ exactly one retry; valid empty page ⇒ none. Add non-OK ⇒
  nothing crossed off. Dry-run ⇒ no add.
- Second pass re-groups leftover tennis members into one venue shot.
- Switch parsing: empty, whitespace, multiple venues.

## Measurement and rollback

Over 1–2 weeks of real fires, against the per-court baseline of Sep 15–28:

- tennis court-hours booked on comparable weekdays;
- tennis prune removals (the race signal);
- time after 09:00 at which each venue's add-to-cart goes out, for **all**
  venues — the expected gain shows up in basketball and handball.

Roll back (clear `REBOKS_VENUE_SEARCH`) if tennis books fewer hours than on
comparable per-court days, or tennis prune removals appear on more than 1 in
5 fires.

## Out of scope

- Other venues (candidates once tennis has results: basketball 4→1, squash
  8→2, badminton, table tennis, pool lanes).
- A second login lane (the agreed hall account works in parallel and doubles
  throughput, but ~6% of concurrent requests return `""`; revisit only if
  races are still lost after this).
- Row-race mitigation beyond prune + re-queue + second pass.
