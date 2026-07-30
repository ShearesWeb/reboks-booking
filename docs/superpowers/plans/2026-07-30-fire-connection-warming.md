# Fire-Time Connection Warming Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Warm N = search-cap `GET /home` connections in the background at fire, overlapping the prime's captcha solve, so the first search wave skips cold-TLS handshakes.

**Architecture:** Re-add the `WarmConnections` primitive to the reboks client, add an env-tunable `fireWarmCount` (default = the search cap, 0 = off), and fire-and-forget `go c.WarmConnections("/home", n)` at `=== FIRING ===` so warming overlaps the prime's ~2s captcha-solve dead time.

**Tech Stack:** Go 1.26, standard library (`net/http`, buffered goroutines, `os`/`strconv`).

## Global Constraints

- Go toolchain at `/usr/local/go/bin`; every `go` command needs `export PATH="$PATH:/usr/local/go/bin"` first.
- Work on branch `feat/fire-connection-warming` (already created off `main`; independent of PR #29).
- Tests: `go test ./...` stays green; `go vet ./...` clean.
- Env knob: `REBOKS_FIRE_WARM_COUNT`; **default = `maxConcurrentSearches()`**; explicit `0` disables warming; empty/invalid/negative → default. Warm endpoint is exactly `"/home"`.
- Warming is fire-and-forget (`go`), must never block the prime, and self-terminates after N requests.
- Commit trailers on every commit:
  ```
  Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
  Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX
  ```

## File Structure

- `internal/reboks/client.go` — MODIFY: re-add `func (c *Client) WarmConnections(path string, n int)`.
- `internal/reboks/warm_test.go` — CREATE: the concurrency test (dedicated file, avoids import churn in `client_test.go`).
- `internal/booking/fire.go` — MODIFY: add `fireWarmCount() int`.
- `internal/booking/fire_test.go` — MODIFY: add `TestFireWarmCount`.
- `internal/booking/run.go` — MODIFY: wire `go c.WarmConnections("/home", n)` after `=== FIRING ===`.

---

### Task 1: Re-add `WarmConnections` to the reboks client

**Files:**
- Modify: `internal/reboks/client.go`
- Test: `internal/reboks/warm_test.go` (create)

**Interfaces:**
- Consumes (existing): `func (c *Client) Get(path string) (bool, error)`; `sync` (already imported in `client.go`); test helper `newTestClient(t, srv)` (exists in the `reboks` test package).
- Produces: `func (c *Client) WarmConnections(path string, n int)` — fires `n` concurrent `GET path`, blocks until all complete.

- [ ] **Step 1: Write the failing test**

Create `internal/reboks/warm_test.go`:
```go
package reboks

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
	c := newTestClient(t, srv)
	c.WarmConnections("/home", 5)
	if got := atomic.LoadInt32(&hits); got != 5 {
		t.Fatalf("warm GETs = %d, want 5", got)
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/reboks/ -run TestWarmConnections`
Expected: FAIL — `c.WarmConnections undefined`.

- [ ] **Step 3: Implement `WarmConnections`**

In `internal/reboks/client.go`, add (e.g. just before `GetHTML`):
```go
// WarmConnections fires n concurrent GETs to path to pre-establish TLS
// connections in the transport pool, so a following burst reuses warm sockets
// instead of handshaking. Best-effort: per-request errors are ignored. Blocks
// until all n complete — callers that must not block should invoke it in a
// goroutine.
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

- [ ] **Step 4: Run the test to verify it passes**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/reboks/ -run TestWarmConnections -v && go vet ./internal/reboks/`
Expected: PASS; vet clean.

- [ ] **Step 5: Commit**

```bash
git add internal/reboks/client.go internal/reboks/warm_test.go
git commit -m "perf(reboks): re-add WarmConnections primitive

n concurrent GETs to pre-establish pooled TLS connections. Removed in the
drop-warm-burst change; re-added for fire-time warming that overlaps the
captcha solve (the timing, not the primitive, was the old problem).

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX"
```

---

### Task 2: `fireWarmCount` + wire warming into the hot path

**Files:**
- Modify: `internal/booking/fire.go` (add `fireWarmCount`)
- Modify: `internal/booking/fire_test.go` (add `TestFireWarmCount`)
- Modify: `internal/booking/run.go` (wire at `=== FIRING ===`)

**Interfaces:**
- Consumes: `maxConcurrentSearches() int` (existing in `fire.go`); `os`, `strconv` (already imported in `fire.go`); `c *reboks.Client` in `Run` with `WarmConnections(path string, n int)` from Task 1.
- Produces: `fireWarmCount() int`.

- [ ] **Step 1: Write the failing test**

Add to `internal/booking/fire_test.go`:
```go
func TestFireWarmCount(t *testing.T) {
	// No env -> the search cap.
	if got := fireWarmCount(); got != maxConcurrentSearches() {
		t.Fatalf("default = %d, want %d (search cap)", got, maxConcurrentSearches())
	}
	t.Setenv("REBOKS_FIRE_WARM_COUNT", "3")
	if got := fireWarmCount(); got != 3 {
		t.Fatalf("override = %d, want 3", got)
	}
	t.Setenv("REBOKS_FIRE_WARM_COUNT", "0")
	if got := fireWarmCount(); got != 0 {
		t.Fatalf("explicit 0 = %d, want 0 (disabled)", got)
	}
	for _, bad := range []string{"x", "-1"} {
		t.Setenv("REBOKS_FIRE_WARM_COUNT", bad)
		if got := fireWarmCount(); got != maxConcurrentSearches() {
			t.Fatalf("bad %q -> %d, want default", bad, got)
		}
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/booking/ -run TestFireWarmCount`
Expected: FAIL — `undefined: fireWarmCount`.

- [ ] **Step 3: Implement `fireWarmCount`**

In `internal/booking/fire.go`, add near `maxConcurrentSearches`:
```go
// fireWarmCount is how many connections to pre-warm at fire (REBOKS_FIRE_WARM_COUNT).
// Default is the search cap, so the first full concurrent wave rides warm sockets;
// an explicit 0 disables warming; empty/invalid/negative -> default. Env-tunable so
// warming can be A/B'd live (set 0 one run, default the next).
func fireWarmCount() int {
	if v := os.Getenv("REBOKS_FIRE_WARM_COUNT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return maxConcurrentSearches()
}
```

- [ ] **Step 4: Run the test to verify it passes**

Run: `export PATH="$PATH:/usr/local/go/bin" && go test ./internal/booking/ -run 'TestFireWarmCount|TestMaxConcurrentSearches' -v`
Expected: PASS (both).

- [ ] **Step 5: Wire warming into the hot path**

In `internal/booking/run.go`, immediately after `log.Print("=== FIRING ===")`, insert:
```go
	if n := fireWarmCount(); n > 0 {
		log.Printf("prewarm: warming %d connection(s) during the fire captcha", n)
		go c.WarmConnections("/home", n)
	}
```
(`c` is the `*reboks.Client` parameter of `Run`; `go` so it never blocks the prime.)

- [ ] **Step 6: Build, vet, full suite**

Run: `export PATH="$PATH:/usr/local/go/bin" && go build ./... && go vet ./... && go test ./...`
Expected: build OK, vet clean, all packages `ok`.

- [ ] **Step 7: Commit**

```bash
git add internal/booking/fire.go internal/booking/fire_test.go internal/booking/run.go
git commit -m "perf(booking): warm connections at fire to skip cold-TLS on first searches

Fire-and-forget go c.WarmConnections(\"/home\", fireWarmCount()) at
=== FIRING ===, overlapping the prime's captcha-solve OCR dead time, so the
first search wave reuses warm pooled connections instead of paying
800-1200ms handshakes. REBOKS_FIRE_WARM_COUNT (default = search cap, 0 =
off) makes it A/B-tunable.

Co-Authored-By: Claude Opus 4.8 (1M context) <noreply@anthropic.com>
Claude-Session: https://claude.ai/code/session_015dbdDoHZ4TmAWVC55TgDUX"
```

---

## Self-Review

- **Spec coverage:** re-add `WarmConnections` → T1; `fireWarmCount` default=cap / 0=off / invalid→default → T2 Step 3 + test; wire `go c.WarmConnections("/home", n)` at `=== FIRING ===` → T2 Step 5; env-tunable for A/B → `REBOKS_FIRE_WARM_COUNT`; log line → T2 Step 5; not-blocking/self-terminating → `go` + `WarmConnections` returns after n; testing (warm concurrency, env parsing, run-wiring via live) → T1/T2 tests + note. Covered.
- **Placeholder scan:** none — all code is concrete.
- **Type consistency:** `WarmConnections(path string, n int)` used identically in T1 (def), T2 (call), and both tests; `fireWarmCount() int` and `maxConcurrentSearches() int` consistent; `c` is `Run`'s client param. `os`/`strconv` already imported in `fire.go`; `sync` already imported in `client.go`; the new `warm_test.go` self-imports `net/http`, `net/http/httptest`, `sync/atomic`, `testing`.
