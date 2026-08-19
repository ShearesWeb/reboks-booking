# Local SVTRv2 Captcha OCR (torch sidecar) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Solve REBOKS captchas with a local, co-located SVTRv2 torch sidecar as the primary engine, cascading to OCR.space then human Telegram, with zero regression to today's reliability.

**Architecture:** A Python sidecar container (`ocr`) runs SVTRv2 in the same Fargate task as the Go `bot` and serves inference over localhost HTTP. A new Go `svtrv2Recognizer` implements the existing `notify.OCRRecognizer` interface, so it drops into the solver. The solver is generalized from one-recognizer-then-human into an ordered tier cascade `[svtrv2×5, ocrspace×5] → human`. Everything sits behind an `OCR_ENGINE` flag for instant env-only rollback.

**Tech Stack:** Go 1.26 (stdlib `net/http`, `singleflight`), Python 3.12 + torch 2.13 + OpenOCR (reused from `scripts/captcha-eval/`), Terraform (AWS ECS Fargate), Docker.

## Global Constraints

- Go module: `github.com/ShearesWeb/reboks-booking`, **go 1.26**.
- The new recognizer MUST implement `notify.OCRRecognizer`: `Recognize(ctx context.Context, img []byte) (string, error)` (exact, from `internal/notify/solver_ocr.go:17-19`).
- Captcha codes contain no whitespace; strip all whitespace from any recognizer output (mirror `stripWhitespace`, `internal/notify/ocr.go:102`).
- Sidecar inference MUST reuse the benchmarked path (`scripts/captcha-eval/eval_svtrv2.py::load_model` + `captcha_util.py::tight_crop`) — no re-implemented crop/decode.
- Fargate combo MUST be valid: `task_cpu = 2048`, `task_memory = 4096` (2 vCPU / 4 GB).
- Fallback order and budgets: `svtrv2 (5) → ocrspace (5) → human`. Default `OCR_ENGINE=svtrv2`. `OCR_API_KEY` optional (its absence drops the ocrspace tier).
- Design doc: `docs/superpowers/specs/2026-08-19-svtrv2-local-ocr-design.md`. Builds on PR #38 (`scripts/captcha-eval/`).

## File Structure

- Create `internal/notify/svtrv2.go` — `svtrv2Recognizer` localhost-HTTP client (implements `OCRRecognizer`).
- Create `internal/notify/svtrv2_test.go` — recognizer unit tests (httptest stub).
- Modify `internal/notify/solver_ocr.go` — generalize `ocrSolver` to an ordered tier cascade.
- Create `internal/notify/solver_ocr_test.go` — cascade behavior tests (fake recognizers).
- Modify `internal/config/env.go` — add `OCREngine`, `OCRSidecarAddr`; make `OCRAPIKey` optional.
- Modify `internal/config/env_test.go` — env parsing tests.
- Modify `cmd/reboks/book.go` — build the tier cascade from `OCR_ENGINE`.
- Create `ocr-sidecar/server.py` — the Python inference server.
- Create `ocr-sidecar/requirements.txt`, `ocr-sidecar/setup.sh`, `ocr-sidecar/Dockerfile`.
- Create `ocr-sidecar/test_contract.py`, `ocr-sidecar/test_parity.py`.
- Modify `infra/ecr.tf` — sidecar ECR repo.
- Modify `infra/ecs.tf` — add `ocr` container, `dependsOn`, fix the bot `cpu=8`/`memory=32`.
- Modify `infra/config/prd.tfvars` — `task_cpu=2048`, `task_memory=4096`.
- Modify `.github/workflows/3-prd-deploy.yml` — build/push + set both container images.
- Create `internal/notify/svtrv2_integration_test.go` — docker end-to-end (skip-if-unavailable).

---

## Task 1: `svtrv2Recognizer` — localhost HTTP client

**Files:**
- Create: `internal/notify/svtrv2.go`
- Test: `internal/notify/svtrv2_test.go`

**Interfaces:**
- Consumes: `context`, `net/http`.
- Produces: `func NewSVTRv2Recognizer(addr string, httpClient *http.Client) *svtrv2Recognizer` and method `Recognize(ctx context.Context, img []byte) (string, error)` (satisfies `OCRRecognizer`). `addr` is `host:port` (e.g. `127.0.0.1:8760`); a nil client defaults to `&http.Client{Timeout: svtrv2HTTPTimeout}` where `svtrv2HTTPTimeout = 2 * time.Second`.

- [ ] **Step 1: Write the failing tests**

```go
// internal/notify/svtrv2_test.go
package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestRecognizer(t *testing.T, h http.HandlerFunc) *svtrv2Recognizer {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	return NewSVTRv2Recognizer(addr, srv.Client())
}

func TestSVTRv2Recognize_HappyPath(t *testing.T) {
	r := newTestRecognizer(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/recognize" || req.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"4ArFq","score":0.99}`))
	})
	got, err := r.Recognize(context.Background(), []byte("imgbytes"))
	if err != nil {
		t.Fatalf("Recognize: %v", err)
	}
	if got != "4ArFq" {
		t.Fatalf("got %q, want 4ArFq", got)
	}
}

func TestSVTRv2Recognize_StripsWhitespace(t *testing.T) {
	r := newTestRecognizer(t, func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte(`{"text":" 4A rFq\n","score":0.9}`))
	})
	got, err := r.Recognize(context.Background(), []byte("x"))
	if err != nil || got != "4ArFq" {
		t.Fatalf("got %q err %v, want 4ArFq", got, err)
	}
}

func TestSVTRv2Recognize_HTTP500IsError(t *testing.T) {
	r := newTestRecognizer(t, func(w http.ResponseWriter, req *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	if _, err := r.Recognize(context.Background(), []byte("x")); err == nil {
		t.Fatal("expected error on 500")
	}
}

func TestSVTRv2Recognize_MalformedJSONIsError(t *testing.T) {
	r := newTestRecognizer(t, func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte(`not json`))
	})
	if _, err := r.Recognize(context.Background(), []byte("x")); err == nil {
		t.Fatal("expected error on bad json")
	}
}

func TestSVTRv2Recognize_ConnRefusedIsError(t *testing.T) {
	// Nothing listening on this port.
	r := NewSVTRv2Recognizer("127.0.0.1:1", &http.Client{Timeout: 500 * time.Millisecond})
	if _, err := r.Recognize(context.Background(), []byte("x")); err == nil {
		t.Fatal("expected error on connection refused")
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `PATH=/usr/local/go/bin:$PATH go test ./internal/notify/ -run TestSVTRv2 -v`
Expected: FAIL — `undefined: NewSVTRv2Recognizer`.

- [ ] **Step 3: Write the implementation**

```go
// internal/notify/svtrv2.go
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// svtrv2HTTPTimeout caps a single sidecar round-trip. Inference is ~30ms; a
// slower response means the sidecar is wedged, so fail fast to the next tier
// rather than hold a fire slot (the booking hot path runs on context.Background).
const svtrv2HTTPTimeout = 2 * time.Second

// svtrv2Recognizer reads a captcha by POSTing it to the co-located Python
// SVTRv2 sidecar over localhost. It implements OCRRecognizer.
type svtrv2Recognizer struct {
	url  string
	http *http.Client
}

// NewSVTRv2Recognizer targets the sidecar at addr ("host:port"). A nil client
// gets a bounded-timeout default.
func NewSVTRv2Recognizer(addr string, httpClient *http.Client) *svtrv2Recognizer {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: svtrv2HTTPTimeout}
	}
	return &svtrv2Recognizer{url: "http://" + addr + "/recognize", http: httpClient}
}

type svtrv2Response struct {
	Text  string  `json:"text"`
	Score float64 `json:"score"`
}

func (r *svtrv2Recognizer) Recognize(ctx context.Context, img []byte) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, bytes.NewReader(img))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	res, err := r.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return "", fmt.Errorf("svtrv2: read body: %w", err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("svtrv2: status %d", res.StatusCode)
	}
	var parsed svtrv2Response
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("svtrv2: decode: %w", err)
	}
	return stripWhitespace(parsed.Text), nil // stripWhitespace is defined in ocr.go
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `PATH=/usr/local/go/bin:$PATH go test ./internal/notify/ -run TestSVTRv2 -v`
Expected: PASS (5 tests).

- [ ] **Step 5: Commit**

```bash
git add internal/notify/svtrv2.go internal/notify/svtrv2_test.go
git commit -m "feat(notify): svtrv2Recognizer — localhost sidecar OCR client"
```

---

## Task 2: Generalize `ocrSolver` into an ordered tier cascade

Replaces the single `ocr OCRRecognizer` + `ocrMax` with an ordered list of tiers. A recognizer **error** advances to the next tier (a down sidecar shouldn't burn its whole budget); a **wrong answer** (`Invalidate`) consumes one attempt within the current tier. All tiers exhausted → human. `Confirm` resets to tier 0 for the next challenge.

**Files:**
- Modify: `internal/notify/solver_ocr.go` (whole file — struct + constructor + `Solve`/`ocrSolve`/`Invalidate`/`Confirm`)
- Create: `internal/notify/solver_ocr_test.go`

**Interfaces:**
- Consumes: `OCRRecognizer` (Task 1's `svtrv2Recognizer` and the existing `*OCRClient`).
- Produces:
  - `type OCRTier struct { Name string; R OCRRecognizer; Max int }`
  - `func NewOCRSolver(tiers []OCRTier, fetchImage func() ([]byte, error), tg *Telegram, fallbackIDs []string) CaptchaSolver`
  - `func (s *ocrSolver) TotalOCRAttempts() int` (sum of tier `Max`, for the submit-cap in `book.go`).

- [ ] **Step 1: Write the failing tests**

```go
// internal/notify/solver_ocr_test.go
package notify

import (
	"context"
	"errors"
	"testing"
)

// fakeRec returns a scripted sequence of (code, err) per call, cycling the last.
type fakeRec struct {
	name  string
	calls int
	seq   []struct {
		code string
		err  error
	}
}

func (f *fakeRec) Recognize(ctx context.Context, img []byte) (string, error) {
	i := f.calls
	if i >= len(f.seq) {
		i = len(f.seq) - 1
	}
	f.calls++
	return f.seq[i].code, f.seq[i].err
}

func img() ([]byte, error) { return []byte("img"), nil }

// driveUntilAccept runs the solve/submit/invalidate loop, treating `accept` as
// the code REBOKS accepts. Returns the accepted code and the tiers' call counts.
func driveUntilAccept(t *testing.T, s CaptchaSolver, accept string, maxRounds int) string {
	t.Helper()
	for round := 0; round < maxRounds; round++ {
		code, err := s.Solve(context.Background())
		if err != nil {
			t.Fatalf("Solve: %v", err)
		}
		if code == accept {
			s.Confirm(code)
			return code
		}
		s.Invalidate(code) // REBOKS rejected it
	}
	t.Fatalf("no accepted code after %d rounds", maxRounds)
	return ""
}

func TestCascade_PrimaryHitsFirstTry(t *testing.T) {
	svtr := &fakeRec{name: "svtrv2", seq: seq("4ArFq", nil)}
	ocr := &fakeRec{name: "ocrspace", seq: seq("XXXXX", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}, {"ocrspace", ocr, 5}}, img, nil, nil)
	if got := driveUntilAccept(t, s, "4ArFq", 3); got != "4ArFq" {
		t.Fatalf("got %q", got)
	}
	if ocr.calls != 0 {
		t.Fatalf("ocrspace should be untouched, got %d calls", ocr.calls)
	}
}

func TestCascade_PrimaryWrong5xFallsToSecondary(t *testing.T) {
	svtr := &fakeRec{name: "svtrv2", seq: seq("WRONG", nil)} // always wrong
	ocr := &fakeRec{name: "ocrspace", seq: seq("4ArFq", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}, {"ocrspace", ocr, 5}}, img, nil, nil)
	driveUntilAccept(t, s, "4ArFq", 10)
	if svtr.calls != 5 {
		t.Fatalf("svtrv2 should get exactly 5 tries, got %d", svtr.calls)
	}
	if ocr.calls < 1 {
		t.Fatalf("ocrspace should have been reached")
	}
}

func TestCascade_SidecarErrorSkipsToSecondary(t *testing.T) {
	svtr := &fakeRec{name: "svtrv2", seq: seq("", errors.New("conn refused"))} // sidecar down
	ocr := &fakeRec{name: "ocrspace", seq: seq("4ArFq", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}, {"ocrspace", ocr, 5}}, img, nil, nil)
	code, err := s.Solve(context.Background())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if code != "4ArFq" {
		t.Fatalf("got %q, want ocrspace answer", code)
	}
	if svtr.calls != 1 {
		t.Fatalf("a sidecar error should skip the tier after ONE call, got %d", svtr.calls)
	}
}

func TestCascade_OptionalSecondaryOmitted(t *testing.T) {
	// OCR_API_KEY absent -> only svtrv2 tier; exhausting it must not panic and
	// (with no tg) must surface as an error rather than a wrong loop.
	svtr := &fakeRec{name: "svtrv2", seq: seq("WRONG", nil)}
	s := NewOCRSolver([]OCRTier{{"svtrv2", svtr, 5}}, img, nil, nil)
	for i := 0; i < 5; i++ {
		code, err := s.Solve(context.Background())
		if err != nil {
			break // acceptable: exhausted -> human path errors with nil tg
		}
		s.Invalidate(code)
	}
	if svtr.calls > 5 {
		t.Fatalf("svtrv2 exceeded its budget: %d calls", svtr.calls)
	}
}

func TestTotalOCRAttempts(t *testing.T) {
	s := NewOCRSolver([]OCRTier{{"a", &fakeRec{}, 5}, {"b", &fakeRec{}, 5}}, img, nil, nil).(interface{ TotalOCRAttempts() int })
	if s.TotalOCRAttempts() != 10 {
		t.Fatalf("want 10, got %d", s.TotalOCRAttempts())
	}
}

// seq is a helper to build a one-element scripted response reused every call.
func seq(code string, err error) []struct {
	code string
	err  error
} {
	return []struct {
		code string
		err  error
	}{{code, err}}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `PATH=/usr/local/go/bin:$PATH go test ./internal/notify/ -run 'TestCascade|TestTotal' -v`
Expected: FAIL — `NewOCRSolver` signature mismatch / `OCRTier` undefined.

- [ ] **Step 3: Rewrite `solver_ocr.go`**

Replace the struct/constructor and the `ocrSolve`/`Invalidate`/`Confirm`/`Solve` gate. Keep `humanSolve` unchanged. Key changes: `tiers []OCRTier`, `tierIdx`, `attempts` (within tier); the `Solve` human gate becomes `s.humanMode || s.tierIdx >= len(s.tiers)`; `ocrSolve` loops over tiers on recognizer error; `Invalidate` advances the tier at `tiers[tierIdx].Max`; `Confirm` resets `tierIdx=0, attempts=0, humanMode=false`.

```go
// --- replace lines 21-47 (struct + constructor) with: ---

// OCRTier is one recognizer in the cascade, with its own attempt budget
// (reboks rejections) before the solver advances to the next tier.
type OCRTier struct {
	Name string
	R    OCRRecognizer
	Max  int
}

// ocrSolver solves the captcha by walking an ordered cascade of OCR tiers and
// escalates to human Telegram DMs once every tier is exhausted. Implements CaptchaSolver.
type ocrSolver struct {
	tiers       []OCRTier
	fetchImage  func() ([]byte, error)
	tg          *Telegram
	fallbackIDs []string

	sf singleflight.Group
	mu sync.Mutex

	solved        string
	lastImageHash string
	tierIdx       int // current tier; >= len(tiers) means OCR exhausted -> human
	attempts      int // rejections within the current tier
	humanMode     bool
	humanCode     string
}

// NewOCRSolver builds the cascade solver. Each tier's Max is clamped to >= 1.
func NewOCRSolver(tiers []OCRTier, fetchImage func() ([]byte, error), tg *Telegram, fallbackIDs []string) CaptchaSolver {
	for i := range tiers {
		if tiers[i].Max < 1 {
			tiers[i].Max = 1
		}
	}
	return &ocrSolver{tiers: tiers, fetchImage: fetchImage, tg: tg, fallbackIDs: fallbackIDs}
}

// TotalOCRAttempts is the summed tier budget, used to size the booking submit cap.
func (s *ocrSolver) TotalOCRAttempts() int {
	n := 0
	for _, t := range s.tiers {
		n += t.Max
	}
	return n
}
```

```go
// --- replace Solve's inner gate (was line 66) with: ---
//   human := s.humanMode || s.tierIdx >= len(s.tiers)
// (rest of Solve unchanged)
```

```go
// --- replace ocrSolve (was lines 91-120) with: ---
func (s *ocrSolver) ocrSolve(ctx context.Context) (string, error) {
	img, err := s.fetchImage()
	if err != nil {
		return "", err
	}
	for {
		s.mu.Lock()
		if s.tierIdx >= len(s.tiers) {
			s.humanMode = true
			s.mu.Unlock()
			return s.humanSolve(ctx)
		}
		tier := s.tiers[s.tierIdx]
		attempt := s.attempts
		s.mu.Unlock()

		code, err := tier.R.Recognize(ctx, img)
		// A cancelled/expired ctx is the CALLER dying (keepalive aborted at fire
		// time), not a bad recognizer — propagate without advancing/latching.
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", err
		}
		if err != nil {
			log.Printf("captcha: %s recognizer failed (%v) — advancing to next tier", tier.Name, err)
			s.mu.Lock()
			s.tierIdx++
			s.attempts = 0
			s.mu.Unlock()
			continue // retry the SAME image with the next tier
		}
		s.mu.Lock()
		s.solved = code
		s.mu.Unlock()
		log.Printf("captcha: %s attempt %d/%d read %q", tier.Name, attempt+1, tier.Max, code)
		return code, nil
	}
}
```

```go
// --- replace Invalidate (was lines 187-218) with: ---
func (s *ocrSolver) Invalidate(code string) {
	s.mu.Lock()
	var humanReject, rejected, advanced, exhausted bool
	var tierName string
	if s.solved == code {
		s.solved = ""
		s.lastImageHash = ""
		if s.humanMode {
			humanReject = true
		} else {
			tierName = s.tiers[s.tierIdx].Name
			s.attempts++
			rejected = true
			if s.attempts >= s.tiers[s.tierIdx].Max {
				s.tierIdx++
				s.attempts = 0
				if s.tierIdx >= len(s.tiers) {
					s.humanMode = true
					exhausted = true
				} else {
					advanced = true
				}
			}
		}
	}
	s.mu.Unlock()

	switch {
	case humanReject:
		log.Printf("captcha: human code %q rejected", code)
	case rejected:
		log.Printf("captcha: %s code %q rejected", tierName, code)
		if advanced {
			log.Printf("captcha: %s exhausted — advancing to next OCR tier", tierName)
		}
		if exhausted {
			log.Printf("captcha: all OCR tiers exhausted — handing off to humans (channel + DMs)")
		}
	}
}
```

```go
// --- replace Confirm's reset (was line 234 `s.attempts = 0`) with: ---
	s.tierIdx = 0
	s.attempts = 0
	s.humanMode = false
// (rest of Confirm unchanged; a fresh challenge restarts the cascade at tier 0)
```

- [ ] **Step 4: Run to verify they pass**

Run: `PATH=/usr/local/go/bin:$PATH go test ./internal/notify/ -run 'TestCascade|TestTotal|TestSVTRv2' -v`
Expected: PASS. Then `PATH=/usr/local/go/bin:$PATH go build ./...` — expect success (this breaks `book.go`'s old `NewOCRSolver` call, fixed in Task 3; if building the whole module fails here, that is expected — build just this package: `go build ./internal/notify/`).

- [ ] **Step 5: Commit**

```bash
git add internal/notify/solver_ocr.go internal/notify/solver_ocr_test.go
git commit -m "feat(notify): ordered OCR tier cascade (svtrv2 -> ocrspace -> human)"
```

---

## Task 3: Env vars + `book.go` wiring (`OCR_ENGINE`, `OCR_SIDECAR_ADDR`, optional key)

**Files:**
- Modify: `internal/config/env.go` (add `OCREngine`, `OCRSidecarAddr`; stop requiring `OCRAPIKey`)
- Modify: `internal/config/env_test.go`
- Create: `internal/notify/tiers.go`, `internal/notify/tiers_test.go` (testable engine-flag logic)
- Modify: `cmd/reboks/book.go:98-116` (call `notify.BuildTiers`)

**Interfaces:**
- Consumes: `notify.OCRTier`, `notify.NewOCRSolver`, `notify.NewSVTRv2Recognizer`, `notify.NewOCRClient`.
- Produces: `Env.OCREngine string` (default `"svtrv2"`), `Env.OCRSidecarAddr string` (default `"127.0.0.1:8760"`), and `notify.BuildTiers(engine, sidecarAddr, apiKey string, perTier int) []OCRTier`.

- [ ] **Step 1: Write the failing env test**

```go
// internal/config/env_test.go — add:
func TestLoadEnv_OCRDefaults(t *testing.T) {
	t.Setenv("NUS_USERNAME", "u")
	t.Setenv("NUS_PASSWORD", "p")
	t.Setenv("DB_PASSWORD", "d")
	t.Setenv("PROJECT_REF", "ref")
	t.Setenv("OCR_ENABLED", "true")
	t.Setenv("OCR_API_KEY", "")        // key absent -> must NOT error now
	t.Setenv("OCR_ENGINE", "")         // unset -> default svtrv2
	t.Setenv("OCR_SIDECAR_ADDR", "")   // unset -> default
	e, err := LoadEnv()
	if err != nil {
		t.Fatalf("LoadEnv should not require OCR_API_KEY: %v", err)
	}
	if e.OCREngine != "svtrv2" {
		t.Fatalf("OCREngine default = %q, want svtrv2", e.OCREngine)
	}
	if e.OCRSidecarAddr != "127.0.0.1:8760" {
		t.Fatalf("OCRSidecarAddr default = %q", e.OCRSidecarAddr)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `PATH=/usr/local/go/bin:$PATH go test ./internal/config/ -run TestLoadEnv_OCRDefaults -v`
Expected: FAIL — `e.OCREngine undefined` / LoadEnv errors on empty key.

- [ ] **Step 3: Edit `env.go`**

Add fields to `Env` (after `OCRFallbackChatIDs`):
```go
	OCREngine          string // "svtrv2" (default) | "ocrspace"
	OCRSidecarAddr     string // host:port of the SVTRv2 sidecar
```
In `LoadEnv`, after the OCR lines (env.go:57-59):
```go
	e.OCREngine = orDefault(strings.ToLower(strings.TrimSpace(os.Getenv("OCR_ENGINE"))), "svtrv2")
	e.OCRSidecarAddr = orDefault(os.Getenv("OCR_SIDECAR_ADDR"), "127.0.0.1:8760")
```
Delete the hard requirement (env.go:70-72):
```go
	// REMOVE:
	// if e.OCREnabled && e.OCRAPIKey == "" {
	//     return e, fmt.Errorf("OCR_API_KEY is required when OCR_ENABLED is true")
	// }
```
(`OCR_API_KEY` is now optional — its absence just drops the ocrspace tier, wired in `book.go`.)

- [ ] **Step 4: Add testable `BuildTiers` (engine-flag logic) + test, then rewire `book.go`**

Create `internal/notify/tiers.go` — the tier-selection logic lives here (not in the untestable `main` package) so the engine flag is unit-tested:
```go
package notify

// BuildTiers assembles the cascade from the engine flag and available creds:
// engine=="svtrv2" prepends the local sidecar tier; a non-empty apiKey appends
// the ocrspace tier. Order is svtrv2 -> ocrspace; perTier is each tier's budget.
func BuildTiers(engine, sidecarAddr, apiKey string, perTier int) []OCRTier {
	var tiers []OCRTier
	if engine == "svtrv2" {
		tiers = append(tiers, OCRTier{Name: "svtrv2", R: NewSVTRv2Recognizer(sidecarAddr, nil), Max: perTier})
	}
	if apiKey != "" {
		tiers = append(tiers, OCRTier{Name: "ocrspace", R: NewOCRClient(apiKey, nil), Max: perTier})
	}
	return tiers
}
```

Create `internal/notify/tiers_test.go`:
```go
package notify

import (
	"strings"
	"testing"
)

func tierNames(ts []OCRTier) string {
	names := make([]string, len(ts))
	for i, t := range ts {
		names[i] = t.Name
	}
	return strings.Join(names, ",")
}

func TestBuildTiers(t *testing.T) {
	cases := []struct{ engine, key, want string }{
		{"svtrv2", "k", "svtrv2,ocrspace"}, // default: full cascade
		{"svtrv2", "", "svtrv2"},           // no key -> svtrv2 only
		{"ocrspace", "k", "ocrspace"},      // rollback with key -> ocrspace only
		{"ocrspace", "", ""},               // rollback, no key -> human-only
	}
	for _, c := range cases {
		if got := tierNames(BuildTiers(c.engine, "127.0.0.1:8760", c.key, 5)); got != c.want {
			t.Errorf("engine=%q key?=%v: got %q want %q", c.engine, c.key != "", got, c.want)
		}
	}
}
```

Then rewire `book.go:98-116`:
```go
	var solver notify.CaptchaSolver
	if env.OCREnabled {
		const perTier = 5
		if len(env.OCRFallbackChatIDs) == 0 {
			log.Print("OCR enabled but OCR_FALLBACK_CHAT_IDS empty — no human fallback recipients")
		}
		tiers := notify.BuildTiers(env.OCREngine, env.OCRSidecarAddr, env.OCRAPIKey, perTier)
		if len(tiers) == 0 { // e.g. OCR_ENGINE=ocrspace with no key
			log.Print("OCR enabled but no usable OCR tier (no svtrv2, no key) — human-only")
		}
		oc := notify.NewOCRSolver(tiers, fetchImage, tg, env.OCRFallbackChatIDs)
		booking.SetCaptchaSubmitCap(oc.(interface{ TotalOCRAttempts() int }).TotalOCRAttempts() + 4)
		solver = oc
		log.Printf("captcha: OCR enabled — engine=%s, %d tier(s), %d fallback recipients",
			env.OCREngine, len(tiers), len(env.OCRFallbackChatIDs))
	} else {
		solver = notify.NewCaptchaSolver(tg, fetchImage)
	}
```

- [ ] **Step 5: Run to verify pass + build**

Run: `PATH=/usr/local/go/bin:$PATH go test ./internal/config/ -run TestLoadEnv -v && PATH=/usr/local/go/bin:$PATH go test ./internal/notify/ -run TestBuildTiers -v && PATH=/usr/local/go/bin:$PATH go build ./...`
Expected: PASS + build success (module now compiles end-to-end).

- [ ] **Step 6: Full test sweep + commit**

```bash
PATH=/usr/local/go/bin:$PATH go test ./...   # existing 185 + new pass
git add internal/config/env.go internal/config/env_test.go \
        internal/notify/tiers.go internal/notify/tiers_test.go cmd/reboks/book.go
git commit -m "feat(config): OCR_ENGINE cascade wiring; OCR_API_KEY now optional"
```

---

## Task 4: Python sidecar server + contract test

**Files:**
- Create: `ocr-sidecar/server.py`, `ocr-sidecar/requirements.txt`, `ocr-sidecar/test_contract.py`

**Interfaces:**
- Produces: an HTTP server — `POST /recognize` (raw image bytes → `{"text","score"}`), `GET /healthz` (200 once loaded). Env: `OCR_SIDECAR_PORT` (default 8760), `EVAL_DIR` (default `../scripts/captcha-eval`).
- Consumes: `eval_svtrv2.load_model`, `eval_svtrv2.CKPT`, `captcha_util.tight_crop` from the eval harness (single source of truth).

- [ ] **Step 1: Write `requirements.txt`**

```
# Sidecar deps = the eval harness's, minus the eval-only tooling (gdown).
# Pinned to match scripts/captcha-eval/requirements.txt.
torch==2.13.0
torchvision==0.28.0
numpy==1.26.4
pillow==12.3.0
opencv-python==4.11.0.86
imgaug==0.4.0
lmdb==2.3.0
pyclipper==1.4.0
pyyaml==6.0.3
rapidfuzz==3.14.5
shapely==2.1.2
scikit-image==0.26.0
scipy==1.17.1
tqdm==4.70.0
```

- [ ] **Step 2: Write the failing contract test**

```python
# ocr-sidecar/test_contract.py
# Runs without the model: monkeypatches the recognizer so /recognize returns a
# canned answer, proving the HTTP contract (status codes, JSON shape, error handling).
import json, threading, urllib.request, urllib.error
from http.server import HTTPServer

import server  # the module under test


def _start(handler_cls):
    httpd = HTTPServer(("127.0.0.1", 0), handler_cls)
    threading.Thread(target=httpd.serve_forever, daemon=True).start()
    return httpd, httpd.server_address[1]


def test_healthz_and_recognize(monkeypatch):
    # Stub inference so the test needs no torch/model.
    server.RECOGNIZE = lambda img_bytes: ("4ArFq", 0.99)
    server.READY.set()
    httpd, port = _start(server.Handler)
    try:
        # /healthz -> 200
        with urllib.request.urlopen(f"http://127.0.0.1:{port}/healthz") as r:
            assert r.status == 200
        # /recognize -> {"text","score"}
        req = urllib.request.Request(
            f"http://127.0.0.1:{port}/recognize", data=b"imgbytes", method="POST")
        with urllib.request.urlopen(req) as r:
            body = json.loads(r.read())
        assert body["text"] == "4ArFq"
        assert 0.0 <= body["score"] <= 1.0
    finally:
        httpd.shutdown()


def test_recognize_empty_body_is_4xx(monkeypatch):
    server.RECOGNIZE = lambda img_bytes: ("x", 0.5)
    server.READY.set()
    httpd, port = _start(server.Handler)
    try:
        req = urllib.request.Request(
            f"http://127.0.0.1:{port}/recognize", data=b"", method="POST")
        try:
            urllib.request.urlopen(req)
            assert False, "expected 4xx"
        except urllib.error.HTTPError as e:
            assert 400 <= e.code < 500
    finally:
        httpd.shutdown()


def test_healthz_red_before_ready():
    server.READY.clear()
    httpd, port = _start(server.Handler)
    try:
        try:
            urllib.request.urlopen(f"http://127.0.0.1:{port}/healthz")
            assert False, "expected 503 before ready"
        except urllib.error.HTTPError as e:
            assert e.code == 503
    finally:
        httpd.shutdown()
        server.READY.set()
```

- [ ] **Step 3: Run to verify it fails**

Run: `cd ocr-sidecar && python3 -m pytest test_contract.py -v` (or `python3 test_contract.py` after adding a `pytest`-free `__main__` runner)
Expected: FAIL — `No module named 'server'`.

- [ ] **Step 4: Write `server.py`**

```python
#!/usr/bin/env python3
"""SVTRv2 captcha OCR sidecar. Loads the model once, serves inference over
localhost. Reuses the benchmarked crop + inference from scripts/captcha-eval so
its output matches the 93.3% run. POST /recognize (raw image) -> {"text","score"};
GET /healthz -> 200 once the model is loaded and warmed."""
import io
import json
import os
import sys
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

HERE = Path(__file__).resolve().parent
EVAL_DIR = Path(os.getenv("EVAL_DIR", HERE.parent / "scripts/captcha-eval")).resolve()
PORT = int(os.getenv("OCR_SIDECAR_PORT", "8760"))

READY = threading.Event()
RECOGNIZE = None  # set to a callable(bytes) -> (text, score) at startup (tests stub it)


def _load():
    """Build the real recognizer by reusing the eval harness (single source of truth)."""
    sys.path.insert(0, str(EVAL_DIR))
    from eval_svtrv2 import load_model, CKPT  # noqa: E402
    from captcha_util import tight_crop  # noqa: E402
    from PIL import Image  # noqa: E402

    model = load_model("cpu", Path(CKPT).resolve())  # note: load_model chdir's into OpenOCR
    workdir = Path(tempfile.mkdtemp(prefix="ocr-sidecar-"))

    def recognize(img_bytes):
        img = Image.open(io.BytesIO(img_bytes)).convert("RGB")
        cropped = tight_crop(img)
        # The config decodes with PIL and wants a path, so materialise the crop.
        p = workdir / "in.png"
        cropped.save(p)
        res = model(img_path=str(p))[0]
        return res["text"], float(res["score"])

    # Warm-up so /healthz only goes green once the first forward pass is paid.
    # A blank frame exercises the same graph — no sample file needed.
    recognize(_blank_png())
    return recognize


def _blank_png():
    from PIL import Image
    buf = io.BytesIO()
    Image.new("RGB", (161, 75), "white").save(buf, format="PNG")
    return buf.getvalue()


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_):  # quiet; ECS captures stdout
        pass

    def _json(self, code, obj):
        body = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == "/healthz":
            self._json(200 if READY.is_set() else 503, {"ready": READY.is_set()})
        else:
            self._json(404, {"error": "not found"})

    def do_POST(self):
        if self.path != "/recognize":
            self._json(404, {"error": "not found"})
            return
        n = int(self.headers.get("Content-Length", "0") or "0")
        img = self.rfile.read(n) if n > 0 else b""
        if not img:
            self._json(400, {"error": "empty body"})
            return
        try:
            text, score = RECOGNIZE(img)
        except Exception as e:  # noqa: BLE001 — a bad image must 4xx, not crash the server
            self._json(422, {"error": f"recognize failed: {e}"})
            return
        self._json(200, {"text": text, "score": score})


def main():
    global RECOGNIZE
    RECOGNIZE = _load()
    READY.set()
    print(f"ocr-sidecar: ready on 127.0.0.1:{PORT}", flush=True)
    HTTPServer(("127.0.0.1", PORT), Handler).serve_forever()


if __name__ == "__main__":
    main()
```

- [ ] **Step 5: Run to verify the contract test passes**

Run: `cd ocr-sidecar && python3 -m pytest test_contract.py -v`
Expected: PASS (3 tests) — no torch needed (RECOGNIZE stubbed).

- [ ] **Step 6: Commit**

```bash
git add ocr-sidecar/server.py ocr-sidecar/requirements.txt ocr-sidecar/test_contract.py
git commit -m "feat(ocr-sidecar): SVTRv2 inference server + HTTP contract test"
```

---

## Task 5: Python parity test (accuracy lock)

Proves the sidecar reproduces the benchmark's 93.33% exact-match, so the crop/decode can't silently drift. Needs the model venv (skips otherwise).

**Files:**
- Create: `ocr-sidecar/test_parity.py`
- Create: `ocr-sidecar/setup.sh` (thin wrapper reusing the eval harness's venv/model)

- [ ] **Step 1: Write `setup.sh`**

```bash
#!/usr/bin/env bash
# Prepare the sidecar to run locally by reusing the eval harness's setup
# (OpenOCR clone + checkpoint + venv + samples). Idempotent.
set -euo pipefail
cd "$(dirname "$0")"
( cd ../scripts/captcha-eval && ./setup.sh )   # builds .venv, ckpt, vendor, data
ln -sfn ../scripts/captcha-eval/.venv .venv     # reuse the same venv
echo "ocr-sidecar: ready. Run: ./.venv/bin/python -m pytest test_parity.py -v"
```

- [ ] **Step 2: Write the failing parity test**

```python
# ocr-sidecar/test_parity.py
# Skips unless the eval harness venv/model/samples exist (setup.sh done).
import sys
from pathlib import Path

import pytest

HERE = Path(__file__).resolve().parent
EVAL = (HERE.parent / "scripts/captcha-eval").resolve()
sys.path.insert(0, str(EVAL))

pytestmark = pytest.mark.skipif(
    not (EVAL / "ckpt/svtrv2_b_en/best.pth").exists() or not (EVAL / "data/raw").exists(),
    reason="model/samples not set up (run ocr-sidecar/setup.sh)",
)


def test_sidecar_reproduces_benchmark_9333():
    import server
    server.RECOGNIZE = server._load()  # the REAL recognizer

    from captcha_util import label_of, list_images, score_row, summarize
    rows = []
    for p in list_images(EVAL / "data/raw"):
        gt = label_of(p)
        text, score = server.RECOGNIZE(p.read_bytes())
        row = {"gt": gt, "pred": text, "score": score, "file": p.name}
        row.update(score_row(gt, text))
        rows.append(row)
    summary = summarize(rows)
    assert summary["exact_match"] == 93.33, summary  # the benchmarked figure
    assert summary["total_edit_distance"] == 1, summary  # the single 0/O miss
```

- [ ] **Step 3: Set up + run to verify pass**

Run:
```bash
cd ocr-sidecar && ./setup.sh
./.venv/bin/python -m pytest test_parity.py -v
```
Expected: PASS — `exact_match == 93.33`. (If the harness isn't set up in this environment, the test SKIPS — that is acceptable for CI; it must PASS wherever the model exists.)

- [ ] **Step 4: Commit**

```bash
git add ocr-sidecar/setup.sh ocr-sidecar/test_parity.py
git commit -m "test(ocr-sidecar): parity lock — sidecar reproduces the 93.33% benchmark"
```

---

## Task 6: Sidecar Dockerfile

Bakes OpenOCR + the checkpoint + the venv into an image whose `CMD` is the server. Reuses `scripts/captcha-eval` and `ocr-sidecar` as the single source of truth.

**Files:**
- Create: `ocr-sidecar/Dockerfile`
- Modify: `ocr-sidecar/setup.sh` is dev-only; the image runs its own build steps.

- [ ] **Step 1: Write the Dockerfile**

```dockerfile
# ocr-sidecar/Dockerfile — build context = repo root (needs scripts/captcha-eval).
FROM python:3.12-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    git curl unzip libgl1 libglib2.0-0 && rm -rf /var/lib/apt/lists/*

WORKDIR /app
# Bring in the eval harness (inference source of truth) + the sidecar server.
COPY scripts/captcha-eval /app/scripts/captcha-eval
COPY ocr-sidecar /app/ocr-sidecar

# Reuse the eval harness's pinned setup: venv + OpenOCR clone + checkpoint + samples.
# gdown pulls the checkpoint from Google Drive at build time.
RUN cd /app/scripts/captcha-eval && ./setup.sh

ENV EVAL_DIR=/app/scripts/captcha-eval \
    OCR_SIDECAR_PORT=8760
EXPOSE 8760
# Use the venv the setup built.
CMD ["/app/scripts/captcha-eval/.venv/bin/python", "/app/ocr-sidecar/server.py"]
```

- [ ] **Step 2: Build it (verify it produces a runnable image)**

Run (from repo root):
```bash
docker build -f ocr-sidecar/Dockerfile -t reboks-ocr-sidecar:dev .
docker run --rm -d -p 8760:8760 --name ocrtest reboks-ocr-sidecar:dev
# wait for healthz green, then check:
until curl -sf localhost:8760/healthz; do sleep 2; done
curl -s -X POST --data-binary @scripts/captcha-eval/data/raw/4ArFq.jpg localhost:8760/recognize
docker rm -f ocrtest
```
Expected: `{"ready":true}` then `{"text":"4ArFq","score":...}`.

- [ ] **Step 3: Commit**

```bash
git add ocr-sidecar/Dockerfile
git commit -m "feat(ocr-sidecar): Dockerfile (OpenOCR + checkpoint + server)"
```

---

## Task 7: Infra — ECR repo, second container, Fargate size

**Files:**
- Modify: `infra/ecr.tf` (add sidecar repo)
- Modify: `infra/ecs.tf` (add `ocr` container; `dependsOn`; fix bot `cpu=8`/`memory=32`)
- Modify: `infra/config/prd.tfvars` (`task_cpu=2048`, `task_memory=4096`)

- [ ] **Step 1: Add the sidecar ECR repo**

In `infra/ecr.tf`, duplicate the existing bot repo resource for the sidecar:
```hcl
resource "aws_ecr_repository" "ocr_sidecar" {
  name                 = "${local.env}-app-ecr-${var.project_name}-ocr"
  image_tag_mutability = "MUTABLE"
  force_delete         = true
}
```

- [ ] **Step 2: Fix the bot container limits + add `dependsOn`**

In `infra/ecs.tf`, in the `bot` container object: delete the stray `cpu = 8` / `memory = 32` lines (they become a hard 32 MiB kill once there are two containers), add after `stopTimeout = 30`:
```hcl
      dependsOn = [{
        containerName = "ocr"
        condition     = "HEALTHY"
      }]
```
and add `OCR_ENGINE` to the bot's `environment = [...]` list so it's live-tunable via `terraform apply` (same pattern as `REBOKS_MAX_CONCURRENT_SEARCHES`):
```hcl
        { name = "OCR_ENGINE", value = "svtrv2" },   # flip to "ocrspace" to bypass the sidecar
```

- [ ] **Step 3: Add the `ocr` container**

Append a second object to the `container_definitions = jsonencode([ ... ])` list (after the `bot` object, comma-separated):
```hcl
    ,{
      name              = "ocr"
      image             = "${aws_ecr_repository.ocr_sidecar.repository_url}:latest"
      essential         = false
      memoryReservation = 1024
      environment       = [{ name = "OCR_SIDECAR_PORT", value = "8760" }]
      healthCheck = {
        command     = ["CMD-SHELL", "curl -sf http://127.0.0.1:8760/healthz || exit 1"]
        interval    = 10
        timeout     = 5
        retries     = 3
        startPeriod = 40
      }
      logConfiguration = {
        logDriver = "awslogs"
        options = {
          "awslogs-group"         = aws_cloudwatch_log_group.bot.name
          "awslogs-region"        = var.aws_region
          "awslogs-stream-prefix" = "ocr"
        }
      }
    }
```

- [ ] **Step 4: Bump Fargate size**

In `infra/config/prd.tfvars`:
```hcl
task_cpu    = 2048   # 2 vCPU (was 512)
task_memory = 4096   # 4 GB   (was 1024)
```

- [ ] **Step 5: Validate + commit**

Run (from `infra/`): `terraform fmt && terraform validate`
Expected: `Success! The configuration is valid.` (No `apply` — that happens at deploy.)
```bash
git add infra/ecr.tf infra/ecs.tf infra/config/prd.tfvars
git commit -m "feat(infra): ocr sidecar container, dependsOn, 2vCPU/4GB, fix bot limits"
```

---

## Task 8: Deploy pipeline — build/push + set both container images

**Files:**
- Modify: `.github/workflows/3-prd-deploy.yml` (the `app` job)

- [ ] **Step 1: Add the sidecar build/push**

In the `app` job's "Build and push image" step, add the sidecar image (from repo root context) alongside the bot image:
```yaml
      - name: Build and push OCR sidecar
        env:
          REGISTRY: ${{ steps.ecr.outputs.registry }}
          IMAGE_TAG: ${{ needs.validate.outputs.tag }}
        run: |
          docker build -f ocr-sidecar/Dockerfile \
            -t $REGISTRY/$ECR_REPOSITORY-ocr:$IMAGE_TAG \
            -t $REGISTRY/$ECR_REPOSITORY-ocr:latest .
          docker push $REGISTRY/$ECR_REPOSITORY-ocr --all-tags
```

- [ ] **Step 2: Set BOTH images in the task-def registration**

In "Register new ECS task definition revision", update the `jq` to set both containers (the sidecar keeps `:latest`, which Terraform manages, but the bot must get the new tag):
```bash
          NEW_BOT="$REGISTRY/$ECR_REPOSITORY:$IMAGE_TAG"
          NEW_OCR="$REGISTRY/$ECR_REPOSITORY-ocr:$IMAGE_TAG"
          UPDATED=$(echo "$TASK_DEF" | jq \
            --arg BOT "$NEW_BOT" --arg OCR "$NEW_OCR" '
              .containerDefinitions |= map(
                if .name == "bot" then .image = $BOT
                elif .name == "ocr" then .image = $OCR
                else . end)
             | del(.taskDefinitionArn, .revision, .status,
                   .requiresAttributes, .compatibilities,
                   .registeredAt, .registeredBy)')
```

- [ ] **Step 3: Commit**

`OCR_ENGINE` needs no SSM/secret sync — it's set in `ecs.tf` (Task 7 Step 2) and tuned by `terraform apply`. `OCR_API_KEY` already flows through the existing `secrets` job. So this task is just the pipeline change:
```bash
git add .github/workflows/3-prd-deploy.yml
git commit -m "ci(deploy): build/push ocr sidecar + set both container images"
```

---

## Task 9: End-to-end docker integration test (Go ↔ real sidecar)

Proves the localhost contract for real: start the sidecar container, have the Go recognizer hit it with a sample. Skips when docker is unavailable (mirrors `internal/db/testharness_test.go`).

**Files:**
- Create: `internal/notify/svtrv2_integration_test.go`

- [ ] **Step 1: Write the test**

```go
// internal/notify/svtrv2_integration_test.go
//go:build integration

package notify

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSVTRv2_EndToEnd(t *testing.T) {
	if exec.Command("docker", "info").Run() != nil {
		t.Skip("docker not available")
	}
	// Assumes the image is built: docker build -f ocr-sidecar/Dockerfile -t reboks-ocr-sidecar:dev .
	name := "reboks-ocr-e2e"
	_ = exec.Command("docker", "rm", "-f", name).Run()
	if out, err := exec.Command("docker", "run", "-d", "--name", name,
		"-p", "8760:8760", "reboks-ocr-sidecar:dev").CombinedOutput(); err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })

	// Wait for /healthz green (model load).
	r := NewSVTRv2Recognizer("127.0.0.1:8760", nil)
	deadline := time.Now().Add(90 * time.Second)
	var out string
	for {
		img, err := os.ReadFile("../../scripts/captcha-eval/data/raw/4ArFq.jpg")
		if err != nil {
			t.Skipf("sample not present: %v", err)
		}
		out, err = r.Recognize(context.Background(), img)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sidecar never became ready: %v", err)
		}
		time.Sleep(2 * time.Second)
	}
	if strings.TrimSpace(out) != "4ArFq" {
		t.Fatalf("got %q, want 4ArFq", out)
	}
}
```

- [ ] **Step 2: Build image + run**

Run (from repo root):
```bash
docker build -f ocr-sidecar/Dockerfile -t reboks-ocr-sidecar:dev .
PATH=/usr/local/go/bin:$PATH go test -tags integration ./internal/notify/ -run TestSVTRv2_EndToEnd -v
```
Expected: PASS (or SKIP if docker unavailable).

- [ ] **Step 3: Commit**

```bash
git add internal/notify/svtrv2_integration_test.go
git commit -m "test(notify): docker end-to-end for the svtrv2 sidecar"
```

---

## Final verification

- [ ] `PATH=/usr/local/go/bin:$PATH go build ./... && go vet ./...` — clean.
- [ ] `PATH=/usr/local/go/bin:$PATH go test ./...` — all green (185 existing + new).
- [ ] `cd ocr-sidecar && python3 -m pytest test_contract.py -v` — green (hermetic).
- [ ] `cd infra && terraform fmt -check && terraform validate` — valid.
- [ ] Manual smoke: `docker build -f ocr-sidecar/Dockerfile -t reboks-ocr-sidecar:dev .` then `OCR_ENGINE=svtrv2 OCR_SIDECAR_ADDR=127.0.0.1:8760 FIRE_TIME=<+2m> CATCHUP_DAYS=0 go run ./cmd/reboks book --dry-run --no-db` with the sidecar running — a captcha is solved via the sidecar and the fire completes.
