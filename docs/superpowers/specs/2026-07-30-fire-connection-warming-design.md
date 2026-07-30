# Fire-Time Connection Warming (cold-TLS fix) — Design

**Date:** 2026-07-30
**Status:** Design — pending review → plan → implement. Branches off `main` (independent of the summary PR #29).

## Problem

Since #26 dropped connection warming, the **first ~6 searches at fire pay a cold TLS handshake** (~800–1200ms) while later searches reuse warm pooled connections (~280ms). Today's post-cap run:

```
first 8 searches: 332, 194, 385, 347, 1117, 1267, 838, 757 ms   ← elevated (cold TLS)
last 8 searches:  289, 304, 311, 314, 271, 266, 270, 274 ms     ← flat (warm)
```

Those first searches are exactly the ones racing for contested slots, so ~0.5–1s of avoidable delay lands on the highest-value requests.

## Why the old warming was removed (and why this is different)

#26 removed a **pre-fire** 24-way warm burst: it ran ~3s before fire, didn't finish its budget, and its detached goroutines ran *into* the fire-time captcha image fetch, starving it (captcha ballooned to ~7s). The flaw was **timing + size**, not the primitive.

The captcha solve has a **~1.6s window where OCR.space is working — a different host** — during which zero `reboks.nus.edu.sg` requests are in flight. Warming *there* competes with nothing. This design overlaps warming with the prime's captcha solve instead of the pre-fire window.

## Design (Approach A)

At the top of the hot path (`=== FIRING ===`), fire-and-forget a background warm concurrent with the prime's captcha solve.

1. **Re-add `func (c *Client) WarmConnections(path string, n int)`** to `internal/reboks/client.go` — `n` concurrent `GET path`, blocks until all complete (same primitive #26 removed). `GET /home` is not captcha-gated and does not touch `lastSearchHTML`; on the same host, so pooled TLS connections are reusable by the group_booking searches.

2. **`fireWarmCount() int`** in `internal/booking/fire.go` — reads `REBOKS_FIRE_WARM_COUNT`; **default = `maxConcurrentSearches()`** (the search cap, so the first full concurrent wave rides warm sockets); a valid `0` **disables** warming; empty/invalid → default. Env-tunable for clean A/B measurement.

3. **Wire at hot-path start** in `internal/booking/run.go`, right after `log.Print("=== FIRING ===")`:
   ```go
   if n := fireWarmCount(); n > 0 {
       log.Printf("prewarm: warming %d connection(s) during the fire captcha", n)
       go c.WarmConnections("/home", n)
   }
   ```
   `go` so it never blocks the prime; the warm's N requests overlap the prime's ~2s captcha solve (mostly the OCR dead time). It self-terminates after N requests — no goroutine lingers into the burst (the old flaw).

### Why it won't re-starve the captcha
- **N = the cap (6), not 24** — a modest concurrent count.
- **Overlaps the OCR dead time** (~1.6s, different host), not just the image fetch. The only competition is a ~400ms window (the prime's search-page GET + captcha-image fetch) — small at N=6.
- **Self-terminating** — the goroutine exits after N GETs; nothing runs into the burst.
- **Measurable** — the existing `search-timing get=Xms` and captcha `fetch=Xms ocr=Yms` logs show immediately whether warming lowered first-search latency without raising the captcha fetch. If it starves, set `REBOKS_FIRE_WARM_COUNT=0` (no redeploy) and fall back to Approach B (warm strictly during OCR via a hook).

## Expected effect

First-wave `search-timing get=` drops from ~800–1200ms toward the ~280ms warm floor; captcha `fetch=` stays low (~90ms). Net: the first contested searches land ~0.5–1s sooner. This does **not** fix the ~2s captcha itself (a separate sub-project) nor rescue sub-1s single-court slots — it targets the multi-court contested venues whose slots survive to 2–4s.

## Testing

- **`WarmConnections`** fires N concurrent GETs (re-add the httptest-based test #26 removed: N requests hit the server).
- **`fireWarmCount`** env parsing: no env → default `maxConcurrentSearches()`; `"3"` → 3; `"0"` → 0 (disabled); empty/`"x"`/negative → default.
- Run-wiring (`go c.WarmConnections` at fire): covered by the live run + the timing logs (Run is not unit-tested end-to-end, consistent with the project's existing hot-path wiring).
- `go build`, `go vet`, `go test ./...` green.

## Risks

- **Residual image-fetch overlap (~400ms, N=6)** → mitigated by small N; observable in the captcha `fetch=` log; tunable to 0. Fallback: Approach B.
- **Warm `GET /home` rotates `ci_session`** — mutex-safe (the jar is guarded), and `/home` is already the keepalive endpoint, so it demonstrably doesn't break the session.
- **Warm requests bypass the search semaphore** (they're not searches) — intentional; they must warm *alongside* the capped searches. N is small so total concurrency stays modest.

## Out of scope

The ~2s captcha solve itself (parallel/faster OCR) — the next speed sub-project.
