# Hot-Path Speed-Up — Design

**Date:** 2026-07-21
**Status:** Design — pending review, then implementation plan.
**Goal:** Win contested target-date slots by collapsing the time from fire (09:00:00) to first cart-add from ~12s to ~1–2s, and the full grab from ~40s to a few seconds.

## Problem

We are losing contested slots to other halls' bots. Analysis of the real 2026-07-21
09:00 run (CloudWatch) shows the bot doesn't take its first competitive action until
**12 seconds** after the booking window opens, and takes ~40s total.

### Evidence — the 09:00 run timeline (fire = 09:00:00)

| Window | Duration | What happened |
|---|---|---|
| 09:00:00 → :04 | ~4s | Fire-time **captcha** solve — 2 OCR misreads (`pEujl`, `2db60` rejected), `DU2sZ` accepted |
| 09:00:04 → :12 | ~8s | **Solo-prime retrying a *failing* shot** (Stadium Field 1) 3× with 1/2/4s backoff — **waves blocked the whole time, even though the captcha was already solved at :04** |
| 09:00:12 → :29 | ~17s | Waves fire; slots added ~1s apart, interleaved with `no rows AND no params` interstitial searches (activity 266 / 269) |
| 09:00:29 → :40 | ~11s | Retry-storm — all 13 Tennis courts, Basketball, Squash, Handball `retry 3/3 exhausted` |
| 09:00:46 | — | (handball crash — fixed separately in `b6de469`) |

## Win-condition model (assumption, evidence-backed)

**Cart-add holds the slot; checkout only finalizes.** In the run above the bot adds at
09:00:13–:29 but checks out ~00:40+, and still books those slots — a ~25s survival that
proves the cart-add is the reservation. So the objective is: **get every slot into the
cart as fast as possible, then one checkout at the end.** No early/partial checkout (it
would block the hot path with a multi-step commit, empty the cart, and rotate the CSRF —
pure downside when cart-add already holds).

## Non-goals / constraints

- **Aggressive concurrency is accepted** (owner's call): a burst of parallel connections
  to REBOKS at fire is fine, trading conspicuousness for speed.
- No change to the booking *correctness* model (single-date fire, catch-up unaffected).
- Keep the positional-race prune + crash guard already shipped.

## Design

### A. Fire structure (`internal/booking/run.go`) — firm

1. **Prime gates on the captcha, not on the shot resolving.** Replace the
   retry-until-resolved prime loop with a *single* prime search per date whose only job is
   to clear the fresh fire-time captcha (via `searchWithCaptcha`) before the concurrent
   shots. Dispatch immediately after it returns; if the prime shot didn't book, push it to
   the retry queue like any other shot. Removes the ~8s serial-retry stall.
2. **Blast all shots concurrently — drop the inter-priority barriers.** With the connection
   pool in (B), gating tier N+1 on tier N only adds latency. Launch every shot of the date
   as a goroutine at once. Keep CSV priority as *launch order* (premium venues dispatched
   first) but with **no `wg.Wait()` barrier between tiers**.
3. **No retry-storm on the target date.** A missed target-date slot at fire is taken, not
   early — allow at most **one immediate** retry (covering the window-flip race the code
   already notes), with **no 1/2/4s backoff**. Older catch-up dates keep today's behavior.
   Shrinks the `:29–:40` tail and reaches checkout far sooner.

### B. HTTP client (`internal/reboks/client.go`) — firm

1. **Custom `http.Transport`** instead of `http.DefaultTransport`:
   `MaxConnsPerHost = MaxIdleConnsPerHost = 64`, `IdleConnTimeout = 90s`, keepalives on,
   `ForceAttemptHTTP2 = true` (falls back to HTTP/1.1 for the old PHP host). Today's default
   `MaxIdleConnsPerHost = 2` silently serializes the waves onto 2 connections + fresh TLS
   handshakes.
2. **Pre-open ~24 connections during prewarm** (concurrent warm-up GETs to a cheap REBOKS
   path) so the fire-time blast reuses warm TLS — no handshake stalls at 09:00:00.

### C. Captcha (`internal/notify`) — spike, then implement

- The 3-attempt cycle is OCR *misreads*, each costing a reject → new-image round-trip.
  **Multi-engine OCR consensus:** fetch the challenge image once, run the OCR.space engines
  concurrently, submit the best/agreed read — plus light preprocessing (upscale + threshold)
  — to be correct on the first submit. Target: ~4s → ~1s.
- **Spike first:** confirm *why* a fresh captcha appears at fire despite the prewarm
  keepalive clearing captchas on target-1. If it's re-armed by the window-flip search
  specifically, consensus OCR is the fix; if it's avoidable (session-global clear), we may
  skip it entirely.

### D. Interstitial searches (`266` badminton / `269`) — spike

Repeated `no rows AND no params token` for these activities suggests the search returns an
interstitial/markup we don't parse — we may be **silently losing those venues every run**.
Investigate (capture the raw HTML via the existing `--no-db` dry-run) before deciding on a
fix; likely a missing filter/param or a session/markup difference.

## Measurement

Use the existing `fire-diag` timestamps (and add a one-line "waves dispatched" + "checkout
start" marker). Compare a `book --dry-run --no-db` run before/after for A+B, and the next
live 09:00 run for the end-to-end number. Success criteria:

- Waves dispatched within **~2s** of fire (was ~12s).
- All cart-adds complete within **~3–4s** of dispatch (was ~16s).
- Checkout begins within **~6–8s** of fire (was ~40s).

## Risks & mitigations

- **Rate-limiting / blocking** from the connection burst → start at 64 conns / 24 prewarm,
  make both tunable via settings/env so we can dial back if REBOKS pushes back.
- **More captchas** from aggressive concurrent searching → the prime clears one up front;
  concurrent shots self-gate on the single-flight solver, so at most one solve in flight.
- **Dropping barriers changes ordering** → priority still governs launch order, so premium
  venues still hit the wire first; only the blocking wait is removed.
- **Fewer retries could miss a genuine window-flip race** → keep exactly one immediate,
  backoff-free retry on the target date.

## Open questions

1. Fire-time captcha mechanism (spike C) — re-armed per search, or skippable?
2. Interstitial root cause (spike D) — silent venue loss or benign empties?
3. Exact pool / prewarm-connection counts — 64/24 are starting points to tune against live.

## Rollout

A and B are independent and low-risk; land them first and measure. C and D are spikes that
may change scope; do them after A/B are validated. All behind the existing dry-run so timing
can be checked without booking.
