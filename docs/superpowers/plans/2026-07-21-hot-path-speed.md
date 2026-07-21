# Hot-Path Speed-Up Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Cut the time from fire (09:00:00) to first cart-add from ~12s to ~1–2s, and the full grab from ~40s to a few seconds, so the bot wins contested target-date slots.

**Architecture:** Four independent changes. (1) An aggressive `http.Transport` connection pool so concurrent shots don't serialize on 2 default connections. (2) Pre-open warm connections just before fire. (3) Restructure the fire loop: prime once to clear the captcha then blast every shot concurrently (no inter-priority barriers, no serial prime retry). (4) On the contested target date, retry a miss at most once, immediately (no 1/2/4s backoff). Two follow-up spikes (captcha, interstitial searches) investigate before implementing.

**Tech Stack:** Go 1.26, standard library `net/http`, existing `internal/reboks` + `internal/booking` packages.

## Global Constraints

- Go toolchain is at `/usr/local/go/bin`; every `go` command needs `export PATH="$PATH:/usr/local/go/bin"` first.
- Work on branch `feat/hot-path-speed` (already created; carries the `fire-diag` instrumentation and prune fix).
- Tests: `go test ./...` must stay green; `go vet ./...` clean.
- Win-condition model (from the spec): **cart-add holds the slot; checkout only finalizes.** No early/partial checkout.
- Concurrency may be aggressive (owner's decision): a burst of parallel connections at fire is acceptable; make the count tunable so it can be dialed back.
- Commit trailers on every commit:
  ```
  Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
  Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX
  ```

## File Structure

- `internal/reboks/client.go` — MODIFY: add `newTransport()` + `maxConnsPerHost()` and wire the transport into `NewClient`; add `WarmConnections`.
- `internal/reboks/client_test.go` — CREATE: transport-config and warm-connections tests.
- `internal/booking/run.go` — MODIFY: extract `fireDate`, replace the prime-loop + wave-barrier block with it; add the pre-fire connection-warm step; update the `newRetryQueue` call.
- `internal/booking/shots.go` — MODIFY: delete `wavesByPriority` (no longer used).
- `internal/booking/shots_test.go` — MODIFY: delete the `wavesByPriority` test.
- `internal/booking/retry.go` — MODIFY: add `targetISO` to `retryQueue`, `maxRetriesFor`, `backoffFor`; make `push`/`worker` use them.
- `internal/booking/run_test.go` — MODIFY: add `fireDate` and retry-policy tests.

---

### Task 1: Aggressive connection pool

**Files:**
- Modify: `internal/reboks/client.go` (imports; `NewClient` ~line 54; add helpers)
- Test: `internal/reboks/client_test.go` (create)

**Interfaces:**
- Produces: `newTransport() *http.Transport` (64 conns/host, tunable via `REBOKS_MAX_CONNS_PER_HOST`); `NewClient` now sets `httpc.Transport = newTransport()`.

- [ ] **Step 1: Write the failing test**

Create `internal/reboks/client_test.go`:
```go
package reboks

import (
	"net/http"
	"testing"
)

func TestNewTransport_aggressivePoolDefault(t *testing.T) {
	tr := newTransport()
	if tr.MaxConnsPerHost != 64 {
		t.Fatalf("MaxConnsPerHost = %d, want 64", tr.MaxConnsPerHost)
	}
	if tr.MaxIdleConnsPerHost != 64 {
		t.Fatalf("MaxIdleConnsPerHost = %d, want 64 (default 2 serializes waves)", tr.MaxIdleConnsPerHost)
	}
}

func TestNewTransport_envOverride(t *testing.T) {
	t.Setenv("REBOKS_MAX_CONNS_PER_HOST", "16")
	if n := newTransport().MaxConnsPerHost; n != 16 {
		t.Fatalf("MaxConnsPerHost = %d, want 16 (env override)", n)
	}
}

func TestNewClient_usesPooledTransport(t *testing.T) {
	tr, ok := NewClient(nil).httpc.Transport.(*http.Transport)
	if !ok {
		t.Fatal("NewClient did not set a *http.Transport")
	}
	if tr.MaxConnsPerHost != 64 {
		t.Fatalf("client transport MaxConnsPerHost = %d, want 64", tr.MaxConnsPerHost)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/reboks/ -run 'Transport|PooledTransport' -v`
Expected: FAIL — `undefined: newTransport`.

- [ ] **Step 3: Add `strconv` import**

In `internal/reboks/client.go` imports, add `"strconv"` (keep the block sorted; it goes after `"sort"`).

- [ ] **Step 4: Add the transport helpers**

Add near the top of `internal/reboks/client.go` (e.g. just below the `httpTimeout` const):
```go
// maxConnsPerHost is the per-host connection ceiling for the fire-time blast.
// Go's default MaxIdleConnsPerHost is 2, which serializes concurrent shots onto
// two sockets (each extra request pays a fresh TLS handshake). Read per call
// (like reboksBaseURL) so it is env-tunable and testable; default 64 covers the
// ~40 concurrent shots on a target date.
func maxConnsPerHost() int {
	if v := os.Getenv("REBOKS_MAX_CONNS_PER_HOST"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return 64
}

// newTransport clones the stdlib default transport and raises the per-host
// connection limits so the concurrent fire-time blast reuses a warm pool
// instead of handshaking a new connection per request.
func newTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	n := maxConnsPerHost()
	t.MaxConnsPerHost = n
	t.MaxIdleConnsPerHost = n
	t.MaxIdleConns = n
	t.IdleConnTimeout = 90 * time.Second
	t.ForceAttemptHTTP2 = true // harmless; REBOKS (old PHP) falls back to HTTP/1.1
	return t
}
```

- [ ] **Step 5: Wire the transport into `NewClient`**

In `NewClient`, add the `Transport` field to the `http.Client` literal (keep the existing `Timeout` and `CheckRedirect`):
```go
	c.httpc = &http.Client{
		Timeout:   httpTimeout,
		Transport: newTransport(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return http.ErrUseLastResponse
			}
			if req.Response != nil {
				c.updateCookies(req.Response)
			}
			req.Header.Set("Cookie", c.cookieHeader())
			return nil
		},
	}
```

- [ ] **Step 6: Run tests to verify they pass**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/reboks/ -v && go vet ./internal/reboks/`
Expected: PASS (all three new tests) and no vet errors.

- [ ] **Step 7: Commit**

```bash
git add internal/reboks/client.go internal/reboks/client_test.go
git commit -m "perf(reboks): pooled http.Transport (64 conns/host) for concurrent fire

Default MaxIdleConnsPerHost=2 serialized the concurrent shots onto two
sockets; raise it (env-tunable via REBOKS_MAX_CONNS_PER_HOST) so the
fire-time blast reuses a warm pool.

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX"
```

---

### Task 2: Pre-open warm connections just before fire

**Files:**
- Modify: `internal/reboks/client.go` (add `WarmConnections`)
- Modify: `internal/booking/run.go` (call it ~3s before fire)
- Test: `internal/reboks/client_test.go` (add warm-connections test)

**Interfaces:**
- Consumes: the pooled transport from Task 1.
- Produces: `func (c *Client) WarmConnections(path string, n int)` — fires `n` concurrent GETs to seed the pool.

- [ ] **Step 1: Write the failing test**

Add to `internal/reboks/client_test.go`:
```go
import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestWarmConnections_firesNConcurrentGets(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	c := newTestClient(t, srv) // helper in cart_test.go: points the client at srv
	c.WarmConnections("/home", 5)
	if got := atomic.LoadInt32(&hits); got != 5 {
		t.Fatalf("warm GETs = %d, want 5", got)
	}
}
```
(Merge the `import` block with Task 1's — do not duplicate the declaration.)

- [ ] **Step 2: Run test to verify it fails**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/reboks/ -run WarmConnections -v`
Expected: FAIL — `c.WarmConnections undefined`.

- [ ] **Step 3: Implement `WarmConnections`**

Add to `internal/reboks/client.go`:
```go
// WarmConnections fires n concurrent GETs to path to pre-establish TLS
// connections in the transport pool, so the fire-time blast reuses warm sockets
// instead of handshaking at the critical moment. Best-effort: per-request errors
// are ignored. Blocks until all n complete.
func (c *Client) WarmConnections(path string, n int) {
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = c.Get(path)
		}()
	}
	wg.Wait()
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/reboks/ -run WarmConnections -v`
Expected: PASS.

- [ ] **Step 5: Wire the warm step into the pre-fire path**

In `internal/booking/run.go`, find the fire wait (currently):
```go
	WaitUntil(ctx, FireTimestamp(now, s.FireTime))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
```
Replace it with a split wait that warms the pool ~3s before fire:
```go
	// Warm a burst of connections ~3s before fire so the concurrent blast reuses
	// warm TLS sockets (the pool from newTransport holds them; idle < IdleConnTimeout).
	fireAt := FireTimestamp(now, s.FireTime)
	WaitUntil(ctx, fireAt.Add(-connWarmLead))
	if ctx.Err() == nil {
		c.WarmConnections("/home", connWarmCount)
		log.Printf("prewarm: opened %d warm connection(s) %s before fire", connWarmCount, connWarmLead)
	}
	WaitUntil(ctx, fireAt)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
```

- [ ] **Step 6: Add the warm constants**

Near the top of `internal/booking/run.go` (after the `import` block, with the other package vars/consts):
```go
// Connection pre-warming: open connWarmCount connections connWarmLead before fire
// so the hot-path blast reuses warm TLS sockets instead of handshaking at 09:00:00.
const (
	connWarmLead  = 3 * time.Second
	connWarmCount = 24
)
```

- [ ] **Step 7: Run the full suite**

Run: `export PATH="$PATH:/usr/local/go/bin" && go build ./... && go test ./... && go vet ./...`
Expected: build OK, all tests PASS, vet clean.

- [ ] **Step 8: Commit**

```bash
git add internal/reboks/client.go internal/reboks/client_test.go internal/booking/run.go
git commit -m "perf(booking): pre-open warm connections ~3s before fire

Seed 24 connections into the pool just before 09:00:00 so the fire-time
blast reuses warm TLS sockets instead of handshaking at the critical moment.

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX"
```

---

### Task 3: Prime once, then blast every shot concurrently (no barriers, no serial prime retry)

**Files:**
- Modify: `internal/booking/run.go` (extract `fireDate`; replace the prime-loop + wave-barrier block ~lines 405–435 with a `fireDate` call)
- Modify: `internal/booking/shots.go` (delete `wavesByPriority`)
- Modify: `internal/booking/shots_test.go` (delete its test)
- Test: `internal/booking/run_test.go` (add `fireDate` tests)

**Interfaces:**
- Consumes: `shot`, `*retryQueue`, `retries.push(sh, 0)`.
- Produces: `func fireDate(shots []shot, fire func(sh shot) bool, retries *retryQueue)`.

- [ ] **Step 1: Write the failing tests**

Add to `internal/booking/run_test.go`:
```go
func TestFireDate_firesEveryShotExactlyOnce(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int{}
	fire := func(sh shot) bool {
		mu.Lock()
		calls[sh.Group.SubVenue]++
		mu.Unlock()
		return true // all resolve
	}
	shots := []shot{
		{ISO: "2026-09-21", Group: bookingGroup{SubVenue: "P", Priority: 0}},
		{ISO: "2026-09-21", Group: bookingGroup{SubVenue: "A", Priority: 1}},
		{ISO: "2026-09-21", Group: bookingGroup{SubVenue: "B", Priority: 2}},
	}
	q := newRetryQueue(context.Background(), 8, fire) // 3-arg (current); Task 4 adds targetISO
	fireDate(shots, fire, q)
	q.Drain()
	for _, name := range []string{"P", "A", "B"} {
		if calls[name] != 1 {
			t.Fatalf("shot %s fired %d times, want 1", name, calls[name])
		}
	}
}

func TestFireDate_primeNotSerialRetried(t *testing.T) {
	// A prime that fails must fire ONCE synchronously (old code retried it up to
	// maxShotRetries with backoff). Freeze backoff so the async retry can't fire
	// during the assert.
	oldBase := retryBackoffBase
	retryBackoffBase = time.Hour
	defer func() { retryBackoffBase = oldBase }()

	var mu sync.Mutex
	calls := map[string]int{}
	fire := func(sh shot) bool {
		mu.Lock()
		calls[sh.Group.SubVenue]++
		mu.Unlock()
		return sh.Group.SubVenue != "PrimeFail"
	}
	shots := []shot{
		{ISO: "2026-09-20", Group: bookingGroup{SubVenue: "PrimeFail", Priority: 0}}, // catch-up date so maxRetries=3
		{ISO: "2026-09-20", Group: bookingGroup{SubVenue: "A", Priority: 1}},
	}
	q := newRetryQueue(context.Background(), 8, fire) // 3-arg (current); Task 4 adds targetISO
	fireDate(shots, fire, q)
	mu.Lock()
	defer mu.Unlock()
	if calls["PrimeFail"] != 1 {
		t.Fatalf("prime fired %d times, want 1 (no serial retry)", calls["PrimeFail"])
	}
}
```
(Note: `run_test.go` already imports `context`, `sync/atomic`, `testing`, `time`. Add `sync` to its import block.)

- [ ] **Step 2: Run to verify failure**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/booking/ -run TestFireDate -v`
Expected: FAIL — `undefined: fireDate`. (The tests use the current 3-arg `newRetryQueue`; Task 4 adds the `targetISO` arg and updates these calls.)

- [ ] **Step 3: Implement `fireDate`**

Add to `internal/booking/run.go` (near `Run`):
```go
// fireDate fires one date's shots: prime the first shot with a SINGLE search to
// clear a fresh fire-time captcha (so the concurrent blast doesn't race the
// single-flight solver), then blast every remaining shot concurrently. There is
// NO serial prime retry and NO inter-priority barrier — the shots slice is
// already priority-sorted, so launching in order gives premium venues the wire
// first while everything runs in parallel. Unresolved shots (including a failed
// prime) go to the retry queue.
func fireDate(shots []shot, fire func(sh shot) bool, retries *retryQueue) {
	if len(shots) == 0 {
		return
	}
	if !fire(shots[0]) {
		retries.push(shots[0], 0)
	}
	var wg sync.WaitGroup
	for _, sh := range shots[1:] {
		wg.Add(1)
		go func(sh shot) {
			defer wg.Done()
			if !fire(sh) {
				retries.push(sh, 0)
			}
		}(sh)
	}
	wg.Wait()
}
```

- [ ] **Step 4: Replace the prime-loop + wave block in `Run`**

In `Run`, replace the whole block from the `// Solo-prime the first shot of EVERY date ...` comment through the wave loop (the `for attempt := 0; ; attempt++ { ... }` prime loop AND the `for _, wave := range wavesByPriority(shots[1:]) { ... wg.Wait() }` loop) with:
```go
		fireDate(shots, fireShot, retries)
```
so the date loop body reads:
```go
	for _, date := range window {
		shots := shotsByISO[date.Format("2006-01-02")]
		if len(shots) == 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			break
		}
		fireDate(shots, fireShot, retries)
	}
```

- [ ] **Step 5: Delete `wavesByPriority` and its test**

- In `internal/booking/shots.go`, delete the `wavesByPriority` function (the `// wavesByPriority partitions ...` doc comment through its closing brace).
- In `internal/booking/shots_test.go`, delete the test that calls `wavesByPriority` (the function containing `waves := wavesByPriority(shots)` and `wavesByPriority(nil)` — around lines 136 and 149).

- [ ] **Step 6: Run tests to verify they pass**

Run: `export PATH="$PATH:/usr/local/go/bin" && go build ./... && go test ./internal/booking/ -v && go vet ./internal/booking/`
Expected: build OK; `TestFireDate_*` PASS; no reference to `wavesByPriority` remains (build would fail otherwise).

- [ ] **Step 7: Commit**

```bash
git add internal/booking/run.go internal/booking/shots.go internal/booking/shots_test.go internal/booking/run_test.go
git commit -m "perf(booking): prime once then blast all shots (drop serial prime + wave barriers)

Prime now does a single search to clear the fire captcha and dispatches
immediately; every shot fires concurrently with no inter-priority barrier
(priority stays as launch order). Removes ~8s of serial prime retry and
the inter-tier waits. Deletes now-unused wavesByPriority.

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX"
```

---

### Task 4: One immediate retry for contested target-date misses

**Files:**
- Modify: `internal/booking/retry.go` (add `targetISO`, `maxRetriesFor`, `backoffFor`; use them in `push`/`worker`; extend `newRetryQueue`)
- Modify: `internal/booking/run.go` (pass `targetISO` to `newRetryQueue`)
- Test: `internal/booking/run_test.go` (retry-policy test)

**Interfaces:**
- Produces: `newRetryQueue(ctx, capacity, targetISO, fire)`; `(*retryQueue).maxRetriesFor(sh) int`; `(*retryQueue).backoffFor(retriesDone, sh) time.Duration`.

- [ ] **Step 1: Write the failing test**

Add to `internal/booking/run_test.go`:
```go
func TestRetryQueue_targetDateOneImmediateRetry(t *testing.T) {
	q := &retryQueue{targetISO: "2026-09-21"}
	target := shot{ISO: "2026-09-21"}
	catchup := shot{ISO: "2026-09-20"}

	if got := q.maxRetriesFor(target); got != 1 {
		t.Fatalf("target maxRetries = %d, want 1", got)
	}
	if got := q.maxRetriesFor(catchup); got != maxShotRetries {
		t.Fatalf("catch-up maxRetries = %d, want %d", got, maxShotRetries)
	}
	if got := q.backoffFor(0, target); got != 0 {
		t.Fatalf("target backoff = %v, want 0 (immediate)", got)
	}
	if got := q.backoffFor(0, catchup); got != retryBackoff(1) {
		t.Fatalf("catch-up backoff = %v, want %v", got, retryBackoff(1))
	}
}
```

- [ ] **Step 2: Run to verify failure**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/booking/ -run TestRetryQueue_targetDate -v`
Expected: FAIL — `q.maxRetriesFor undefined` / `retryQueue has no field targetISO`.

- [ ] **Step 3: Add the field, helpers, and use them**

In `internal/booking/retry.go`:

Add `targetISO` to the struct:
```go
type retryQueue struct {
	ch        chan retryItem
	wg        sync.WaitGroup
	fire      func(sh shot) bool
	targetISO string // contested date: one immediate (backoff-free) retry, then stop
}
```

Extend the constructor:
```go
func newRetryQueue(ctx context.Context, capacity int, targetISO string, fire func(sh shot) bool) *retryQueue {
	q := &retryQueue{ch: make(chan retryItem, capacity), fire: fire, targetISO: targetISO}
	for i := 0; i < retryWorkerCount; i++ {
		go q.worker(ctx)
	}
	return q
}
```

Add the policy helpers:
```go
// maxRetriesFor caps retries per date. The target date is the contested race: a
// slot missed at fire is taken, not early — allow just ONE re-fire (covering the
// window-flip moment) instead of the full backoff ladder. Older catch-up dates
// keep maxShotRetries (a retry there catches genuinely freed slots).
func (q *retryQueue) maxRetriesFor(sh shot) int {
	if sh.ISO == q.targetISO {
		return 1
	}
	return maxShotRetries
}

// backoffFor is 0 (immediate) on the target date — a contested slot is gone or
// freed NOW, not in 1s — and the 1/2/4s ladder on catch-up dates.
func (q *retryQueue) backoffFor(retriesDone int, sh shot) time.Duration {
	if sh.ISO == q.targetISO {
		return 0
	}
	return retryBackoff(retriesDone + 1)
}
```

Use them in `push`:
```go
func (q *retryQueue) push(sh shot, retriesDone int) {
	if retriesDone >= q.maxRetriesFor(sh) {
		return
	}
	q.wg.Add(1)
	time.AfterFunc(q.backoffFor(retriesDone, sh), func() {
		q.ch <- retryItem{sh: sh, retriesDone: retriesDone}
	})
}
```

And in `worker`, change the re-arm cap:
```go
		if done < q.maxRetriesFor(it.sh) {
			q.push(it.sh, done)
			q.wg.Done()
			continue
		}
```

- [ ] **Step 4: Update the `newRetryQueue` call in `Run`**

In `internal/booking/run.go`, change:
```go
	retries := newRetryQueue(ctx, totalShots, fireShot)
```
to:
```go
	retries := newRetryQueue(ctx, totalShots, targetISO, fireShot)
```
(`targetISO` is already in scope — it's set from `target.Format("2006-01-02")` earlier in `Run`.)

Also update the two `newRetryQueue(context.Background(), 8, fire)` calls added in Task 3's tests (`TestFireDate_firesEveryShotExactlyOnce`, `TestFireDate_primeNotSerialRetried`) to pass a target ISO, e.g. `newRetryQueue(context.Background(), 8, "2026-09-21", fire)` — otherwise the package won't compile.

- [ ] **Step 5: Run tests to verify they pass**

Run: `export PATH="$PATH:/usr/local/go/bin" && go build ./... && go test ./internal/booking/ -v && go vet ./internal/booking/`
Expected: build OK; `TestRetryQueue_targetDateOneImmediateRetry` and the Task-3 `TestFireDate_*` PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/booking/retry.go internal/booking/run.go internal/booking/run_test.go
git commit -m "perf(booking): one immediate retry for contested target-date misses

A target-date slot missed at fire is taken, not early — retry it once with
no backoff instead of the 1/2/4s ladder, killing the retry-storm tail that
delayed checkout. Catch-up dates keep the full backoff retries.

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX"
```

---

### Task 5 (SPIKE): Why does a fresh captcha appear at fire, and can consensus OCR cut it?

**Not TDD — investigate, write findings, then decide scope.** The fire captcha cost ~4s (2 OCR misreads). Before implementing, answer two questions.

- [ ] **Step 1: Reproduce and capture**

Run a DB-less dry-run and save the captcha-related log:
```bash
export PATH="$PATH:/usr/local/go/bin"
FIRE_TIME=00:00:01 CATCHUP_DAYS=0 go run ./cmd/reboks book --dry-run --no-db 2>&1 | tee /tmp/captcha-spike.log
grep -i captcha /tmp/captcha-spike.log
```

- [ ] **Step 2: Answer — is the fire captcha avoidable?**

Read `internal/booking/fire.go:searchWithCaptcha` and the prewarm keepalive in `internal/booking/run.go`. Determine whether the captcha is session-global (so a prewarm solve carries to the target search — then we can skip it) or re-armed per search / at the window flip (then it's unavoidable and consensus OCR is the fix). Write a 5–10 line finding in a comment block at the top of a scratch note `docs/superpowers/specs/2026-07-21-hot-path-speed-design.md` under "Open questions".

- [ ] **Step 3: Answer — would multi-engine consensus help?**

Inspect `internal/notify/solver_ocr.go` (`ocrSolve`) and `internal/notify` OCR client. Confirm each rejected attempt is a NEW image (sequential) vs. the same image. If consensus (fetch one image, OCR with multiple engines concurrently, submit the agreed read) would cut first-submit misreads, note the concrete change; otherwise record why not.

- [ ] **Step 4: Decide + hand back**

If a change is warranted, write a follow-up plan section (new tasks with TDD steps) and stop for review. If not, record the decision. No code lands in this spike without a fresh TDD task.

---

### Task 6 (SPIKE): Are the `266`/`269` interstitial searches losing venues?

**Not TDD — investigate first.** Repeated `no rows AND no params token` for activity 266 (badminton) / 269 suggests silently-lost venues.

- [ ] **Step 1: Capture the raw HTML for one failing search**

Add a temporary `log.Printf("interstitial HTML: %.2000q", html)` at the `no rows AND no params token` branch in `internal/booking/fire.go`, run `book --dry-run --no-db`, capture the HTML for an `act=266` / `act=269` search, then REVERT the temporary log.

- [ ] **Step 2: Diagnose**

Compare the interstitial HTML to a working search's HTML (e.g. `act=296`). Is it a captcha page, a login/interstitial redirect, an empty-but-valid result, or a markup difference the `rowRe`/`paramsRe` regexes miss? Cross-check the activity/venue/subvenue ids against `config/reboks-catalog.json`.

- [ ] **Step 3: Decide + hand back**

If it's a real bug (lost venues), write a follow-up plan section with TDD tasks (e.g. fix the search params, or parse the alternate markup) and stop for review. If benign (genuinely empty), record it. No fix lands without a fresh TDD task.

---

## Self-Review

- **Spec coverage:** A→Tasks 1–3, B→Tasks 1–2, target-date retries (A3)→Task 4, C→Task 5 spike, D→Task 6 spike, measurement→each task's dry-run + the next live run. Covered.
- **Placeholder scan:** none — every code step has real code; spikes are explicitly investigation-only with a "no code without a fresh TDD task" gate.
- **Type consistency:** `fireDate(shots, fire, *retryQueue)`, `newRetryQueue(ctx, capacity, targetISO, fire)` (Task 4 signature; Task 3 tests start at the 3-arg form and Task 4 Step 4 bumps them), `maxRetriesFor(shot) int`, `backoffFor(int, shot) time.Duration`, `newTransport() *http.Transport`, `WarmConnections(string, int)` — consistent across Tasks 1–4, and each task builds green on its own.
