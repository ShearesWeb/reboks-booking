# Fire Concurrency Cap — Design

**Date:** 2026-07-29
**Status:** Design — pending review → plan → implement. Stacks on the search/captcha timing branch (PR #26).

## Problem

REBOKS rate-limits our **concurrent search volume**, and the fire's 40-way blast triggers it. Proven across live runs:

- **The blast snowballs.** 2026-07-26 fire: the first search after the captcha was `get=316ms`, then every subsequent search was slower — `566 → 1101 → 1674 → 2476 → 3330 → 4291 → 5980ms`, monotonically climbing. Result: **6 / 120 booked**.
- **High variance.** A milder day (2026-07-25) was ~1.6s median → 33 / 120. The 6-vs-33 swing is because we're at the server's mercy.
- **It's our own volume, not general load.** When few of *our* requests are in flight (prewarm ticks, burst start/tail), REBOKS answers in ~170–316ms *even at the 9am rush*. The slowdown appears only when our burst peaks.

Net effect: the contested multi-court venues — **tennis (26) + badminton (28) = 45% of the 120** — get searched only after the burst has snowballed to multi-second latency, by which time their slots are gone (`posting 0 in-window`).

## Goal

Pace the fire so searches stay in the fast (~200–300ms) lane, so all ~40 shots are searched within ~2–3s (instead of snowballing past 15s). This gives contested multi-court slots a real chance and stabilizes the 6–33 booking variance.

## Non-goals (explicit scope boundaries)

- **Single-court ultra-contested slots (e.g. Stadium Field 1) are out of scope.** They are lost at the ~2–3.5s **captcha** (a one-of-one field is gone in <1s, before our earliest possible search), not the throttle. The cap will NOT rescue them — that is a separate captcha-speed effort.
- **No schedule trimming** (owner has separate plans).
- **No combined-activity search de-duping** (a separate future lever; kept out so this experiment has one clean variable).

## Design

One choke point, one knob.

- **A package-level counting semaphore** in `internal/booking/fire.go`: a buffered channel `searchSem` of size N.
- **`searchWithCaptcha` acquires a slot before `GetHTML` and releases it (`defer`) on return.** Every search flows through this function — the solo prime, the concurrent burst goroutines, *and* the retry-queue workers — so the cap is **global** across all in-flight searches, which is exactly what a per-session/IP throttle responds to.
- **N from env `REBOKS_MAX_CONCURRENT_SEARCHES`, default 6** (inside the proven-fast zone). The channel is sized from the env value at package init; changing N is an env-var change + redeploy, not a code change.
- **Add the in-flight count to the existing `search-timing` log line** (`get=Xms solve=Yms inflight=Z`), so a run shows latency next to concurrency directly — this is how we read the sweet spot and tune N.
- **Everything else unchanged:** the 64-connection pool (harmless under a low cap), the single-threaded prime, one-immediate-retry, the pre-checkout prune.

### Interaction notes

- The prime (single-threaded) takes the first slot trivially.
- A search that hits a captcha holds its slot for the whole solve (~2–3.5s). This is the prime in practice (Step 1 confirmed the burst stays captcha-clear), so it does not reduce burst concurrency. Acceptable.
- The semaphore bounds *concurrency*, not rate; it is self-pacing — if the server slows a search, its slot stays held, so fewer new searches start. That is the property we want.

## Measurement / tuning

- Read the `search-timing: get=Xms … inflight=Z` lines. **Success = `get` stays ~200–400ms across the whole burst** (no snowball), and booked/120 rises with less variance.
- Tune N live over a few runs by env: if searches stay fast at 6, raise (8, 12, …) to find the ceiling; if they still climb at 6, lower (4, 3). The timing lines make the ceiling visible.

## Testing

- **Concurrency-cap unit test:** launch M > N `searchWithCaptcha` calls against a fake `searcher` whose `GetHTML` blocks on a signal; assert no more than N run concurrently (observe a peak-concurrency counter), then release and confirm all complete.
- **Env-parsing unit test:** default is 6; a valid override is honored; empty/invalid/≤0 falls back to 6.
- `go build`, `go vet`, `go test ./...` green.

## Risks

- **Cap too low** → we under-drive the server (fewer in flight than it tolerates) and the fire is slower than optimal. Mitigation: tunable; tune up while `get` stays fast.
- **Cap too high** → still snowballs. Mitigation: tunable; tune down; the `search-timing` lines show it immediately.
- **The pool (64) now exceeds the cap** — harmless (idle connections are cheap); left as-is.

## Rollout

Stacks on the timing branch (#26). Deploy with N=6; tune live over a few runs by adjusting `REBOKS_MAX_CONCURRENT_SEARCHES` and reading the `search-timing` lines. No further code change to tune.
