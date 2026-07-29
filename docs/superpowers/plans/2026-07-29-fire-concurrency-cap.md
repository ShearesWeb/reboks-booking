# Fire Concurrency Cap Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Cap concurrent REBOKS searches with a tunable global semaphore so the fire's burst stays in the fast (~200–300ms) latency lane instead of snowballing (316ms → 6s) under the server's rate limit.

**Architecture:** A package-level buffered-channel semaphore in `internal/booking/fire.go`, acquired inside `searchWithCaptcha` — the single choke point every search (prime, concurrent burst, retry workers) flows through — so the cap is global. Size comes from `REBOKS_MAX_CONCURRENT_SEARCHES` (default 6) at package init. The existing `search-timing` log line gains the live in-flight count so N can be tuned from the logs.

**Tech Stack:** Go 1.26, standard library only (`os`, `strconv`, buffered channel).

## Global Constraints

- Go toolchain at `/usr/local/go/bin`; every `go` command needs `export PATH="$PATH:/usr/local/go/bin"` first.
- Work on branch `perf/concurrency-cap` (already created; stacked on the timing branch / PR #26).
- Tests: `go test ./...` stays green; `go vet ./...` clean.
- Env knob name is exactly `REBOKS_MAX_CONCURRENT_SEARCHES`; default exactly `6`; values that are empty, non-numeric, or `<= 0` fall back to 6.
- Non-goal (do NOT attempt): rescuing single-court ultra-contested slots (Stadium) — that's captcha-limited, a separate effort.
- Commit trailers on every commit:
  ```
  Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
  Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX
  ```

## File Structure

- `internal/booking/fire.go` — MODIFY: add `maxConcurrentSearches()` + the `searchSem` var; acquire/release the semaphore in `searchWithCaptcha`; add `inflight=` to the `search-timing` log line.
- `internal/booking/fire_test.go` — MODIFY: add the env-parsing test, a `blockingSearcher` fake, and the concurrency-cap test.

---

### Task 1: Global concurrency semaphore in `searchWithCaptcha`

**Files:**
- Modify: `internal/booking/fire.go` (add `"os"` import; add `searchSem` + `maxConcurrentSearches`; edit `searchWithCaptcha`)
- Test: `internal/booking/fire_test.go`

**Interfaces:**
- Consumes (already present in `fire.go`): `searchWithCaptcha(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL string) ([]reboksSlot, string, error)`; the `searchesInFlight int32` package var; the `search-timing` log line; the `searcher` interface; test helpers `fakeSearcher` and `noopSolver` (in `fire_test.go`).
- Produces: `var searchSem chan struct{}` (a test may replace it to set a specific size); `func maxConcurrentSearches() int`.

- [ ] **Step 1: Write the failing env-parsing test**

Add to `internal/booking/fire_test.go`:
```go
func TestMaxConcurrentSearches(t *testing.T) {
	if got := maxConcurrentSearches(); got != 6 {
		t.Fatalf("default = %d, want 6", got)
	}
	t.Setenv("REBOKS_MAX_CONCURRENT_SEARCHES", "3")
	if got := maxConcurrentSearches(); got != 3 {
		t.Fatalf("override = %d, want 3", got)
	}
	for _, bad := range []string{"", "x", "0", "-1"} {
		t.Setenv("REBOKS_MAX_CONCURRENT_SEARCHES", bad)
		if got := maxConcurrentSearches(); got != 6 {
			t.Fatalf("bad %q -> %d, want fallback 6", bad, got)
		}
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/booking/ -run TestMaxConcurrentSearches`
Expected: FAIL — `undefined: maxConcurrentSearches`.

- [ ] **Step 3: Add the `os` import**

In `internal/booking/fire.go`, add `"os"` to the import block (keep it sorted — it goes before `"strconv"`).

- [ ] **Step 4: Add `maxConcurrentSearches` + `searchSem`**

In `internal/booking/fire.go`, just above the `searchesInFlight` var (near `searchWithCaptcha`), add:
```go
// searchSem caps concurrent REBOKS searches. The fire's unbounded burst
// snowballs the server's rate limit (search latency climbs 300ms -> 6s), so
// every searchWithCaptcha acquires a slot before hitting the server: prime,
// concurrent burst, and retry workers all share this one global cap. Sized from
// REBOKS_MAX_CONCURRENT_SEARCHES at package init; a test may replace it to
// exercise a specific size.
var searchSem = make(chan struct{}, maxConcurrentSearches())

// maxConcurrentSearches reads REBOKS_MAX_CONCURRENT_SEARCHES (default 6 — the
// proven-fast zone). Empty / non-numeric / <=0 falls back to 6. Tunable via env
// + redeploy; no code change to adjust N.
func maxConcurrentSearches() int {
	if v := os.Getenv("REBOKS_MAX_CONCURRENT_SEARCHES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return 6
}
```

- [ ] **Step 5: Run the env test to verify it passes**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/booking/ -run TestMaxConcurrentSearches -v`
Expected: PASS.

- [ ] **Step 6: Write the failing concurrency-cap test**

Add to `internal/booking/fire_test.go` (the test needs `context`, `sync`, `time` — ensure they are in the import block):
```go
// blockingSearcher blocks in GetHTML until released, and reports each entry on
// `running`, so a test can observe how many searches run concurrently.
type blockingSearcher struct {
	fakeSearcher
	running chan struct{}
	release chan struct{}
}

func (b *blockingSearcher) GetHTML(path string) (string, error) {
	b.running <- struct{}{}
	<-b.release
	return "", nil
}

func TestSearchWithCaptcha_capsConcurrentSearches(t *testing.T) {
	old := searchSem
	searchSem = make(chan struct{}, 2) // cap of 2 for the test
	defer func() { searchSem = old }()

	b := &blockingSearcher{running: make(chan struct{}, 5), release: make(chan struct{})}
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _, _ = searchWithCaptcha(context.Background(), b, noopSolver{}, "/s") }()
	}

	// Exactly 2 acquire the semaphore and enter GetHTML; the other 3 block on
	// the semaphore acquire and must NOT enter.
	<-b.running
	<-b.running
	select {
	case <-b.running:
		t.Fatal("a 3rd search entered GetHTML — concurrency cap of 2 exceeded")
	case <-time.After(100 * time.Millisecond):
		// good: the cap held
	}
	close(b.release) // let all five finish
	wg.Wait()
}
```

- [ ] **Step 7: Run it to verify it fails**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/booking/ -run TestSearchWithCaptcha_capsConcurrentSearches`
Expected: FAIL — with no semaphore acquire yet, all 5 enter GetHTML, so the 3rd arrives on `running` and the test hits `t.Fatal("a 3rd search entered...")`.

- [ ] **Step 8: Acquire/release the semaphore + log in-flight**

In `internal/booking/fire.go`, at the very top of `searchWithCaptcha`, replace:
```go
	atomic.AddInt32(&searchesInFlight, 1)
	defer atomic.AddInt32(&searchesInFlight, -1)
	tGet := time.Now()
```
with (acquire the global cap first, ctx-aware so a cancelled run doesn't block on a full semaphore; count in-flight only once running):
```go
	select {
	case searchSem <- struct{}{}:
		defer func() { <-searchSem }()
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	atomic.AddInt32(&searchesInFlight, 1)
	defer atomic.AddInt32(&searchesInFlight, -1)
	tGet := time.Now()
```

Then update the `search-timing` log line — replace:
```go
	log.Printf("  search-timing: get=%dms solve=%dms %s", getMs, solveMs, searchURL)
```
with:
```go
	log.Printf("  search-timing: get=%dms solve=%dms inflight=%d %s", getMs, solveMs, atomic.LoadInt32(&searchesInFlight), searchURL)
```

- [ ] **Step 9: Run the cap test to verify it passes**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/booking/ -run 'TestSearchWithCaptcha_capsConcurrentSearches|TestMaxConcurrentSearches' -v`
Expected: PASS (both).

- [ ] **Step 10: Full suite + vet, then commit**

Run: `export PATH="$PATH:/usr/local/go/bin" && go build ./... && go vet ./... && go test ./...`
Expected: build OK, vet clean, all packages `ok`.

```bash
git add internal/booking/fire.go internal/booking/fire_test.go
git commit -m "perf(booking): cap concurrent searches to escape the throttle snowball

Every searchWithCaptcha now acquires a global semaphore (sized from
REBOKS_MAX_CONCURRENT_SEARCHES, default 6) before hitting REBOKS, so the
prime + burst + retries share one concurrency cap. The unbounded blast
snowballed search latency 316ms -> 6s under the server's rate limit
(6/120 booked on 2026-07-26); pacing keeps searches fast. The search-timing
line now logs inflight= so N can be tuned live from the logs.

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX"
```

---

## Self-Review

- **Spec coverage:** semaphore in `searchWithCaptcha` (Task 1, Step 8) ✓; env-tunable `REBOKS_MAX_CONCURRENT_SEARCHES` default 6 (Steps 3–4) ✓; global across prime/burst/retries (single choke point) ✓; `inflight=` in `search-timing` (Step 8) ✓; concurrency-cap + env tests (Steps 1, 6) ✓; everything else unchanged ✓. Non-goal (Stadium/captcha) is out of scope by construction — no task touches the captcha path. Covered.
- **Placeholder scan:** none — all code is concrete.
- **Type consistency:** `searchSem chan struct{}`, `maxConcurrentSearches() int`, and the `searchesInFlight int32` / `search-timing` references match the existing `fire.go` names exactly; the ctx-aware acquire only registers its release on the acquire path (no spurious `<-searchSem` on the ctx-cancel path).
