# OCR-First Captcha Solver Implementation Plan

> **For agentic workers:** REQUIRED: Use superpowers:subagent-driven-development (if subagents available) or superpowers:executing-plans to implement this plan. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add an opt-in `book` feature that solves the REBOKS securimage captcha automatically via the OCR.space API (OCREngine=3), and escalates to humans via Telegram DMs after 5 failures.

**Architecture:** A new `ocrSolver` implements the existing `notify.CaptchaSolver` interface, so `fire.go`'s search loop is unchanged. `cmd/reboks/book.go` selects `ocrSolver` (OCR-first + DM fallback) vs the existing `captchaSolver` (Telegram group) based on `OCR_ENABLED`. The OCR "5 retries" map onto reboks rejections (each drives `Invalidate`); the solver owns the give-up decision while the fire loop's submit cap is only a safety bound.

**Tech Stack:** Go, `golang.org/x/sync/singleflight`, `net/http` multipart, OCR.space REST, Telegram Bot API. Spec: `docs/superpowers/specs/2026-06-27-ocr-captcha-solver-design.md`.

---

## File Structure

| File | Responsibility | Action |
|---|---|---|
| `internal/notify/ocr.go` | OCR.space HTTP client (`OCRClient.Recognize`) | Create |
| `internal/notify/ocr_test.go` | OCR client parse/error tests (httptest) | Create |
| `internal/notify/solver_ocr.go` | `ocrSolver` state machine (OCR-first → human DM) | Create |
| `internal/notify/solver_ocr_test.go` | solver state-machine tests | Create |
| `internal/notify/telegram.go` | add `SendPhotoTo`, `AwaitReplyFrom`, `extractReplyFrom` | Modify |
| `internal/notify/telegram_ocr_test.go` | `SendPhotoTo` + allowlisted reply tests | Create |
| `internal/config/env.go` | parse `OCR_ENABLED` / `OCR_API_KEY` / `OCR_FALLBACK_CHAT_IDS` | Modify |
| `internal/config/env_test.go` | OCR env-field tests | Modify |
| `internal/booking/fire.go` | submit cap as a settable var + `SetCaptchaSubmitCap` | Modify |
| `cmd/reboks/book.go` | solver selection + cap wiring | Modify |
| `infra/locals.tf` | register the 3 new SSM keys | Modify |
| `.env.example` | document the OCR vars | Modify |

**Module path:** `github.com/ShearesWeb/reboks-booking`. Run all commands from the repo root. Work happens on branch `feat/ocr-captcha-solver` (already created; the spec is committed there).

---

## Chunk 1: OCR client + Telegram primitives

### Task 1: `OCRClient` — call OCR.space and parse the code

**Files:**
- Create: `internal/notify/ocr.go`
- Test: `internal/notify/ocr_test.go`

- [ ] **Step 1: Write the failing tests**

```go
package notify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOCRClientRecognizeSuccess(t *testing.T) {
	const body = `{"ParsedResults":[{"ParsedText":"3JnJX","FileParseExitCode":1,"ErrorMessage":""}],"OCRExitCode":1,"IsErroredOnProcessing":false}`
	var gotEngine, gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEngine = r.URL.Query().Get("OCREngine")
		gotKey = r.URL.Query().Get("apikey")
		// confirm the image arrives as a multipart "file" field
		if _, _, err := r.FormFile("file"); err != nil {
			t.Errorf("missing multipart file field: %v", err)
		}
		io.WriteString(w, body)
	}))
	defer srv.Close()

	c := NewOCRClient("KEY123", srv.Client())
	c.base = srv.URL
	code, err := c.Recognize(context.Background(), []byte("PNGBYTES"))
	if err != nil {
		t.Fatalf("Recognize: %v", err)
	}
	if code != "3JnJX" {
		t.Fatalf("code = %q, want 3JnJX", code)
	}
	if gotEngine != "3" {
		t.Fatalf("OCREngine = %q, want 3 (hardcoded requirement)", gotEngine)
	}
	if gotKey != "KEY123" {
		t.Fatalf("apikey = %q, want KEY123", gotKey)
	}
}

func TestOCRClientRecognizeStripsWhitespace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"ParsedResults":[{"ParsedText":"3 Jn JX\r\n"}],"OCRExitCode":1,"IsErroredOnProcessing":false}`)
	}))
	defer srv.Close()
	c := NewOCRClient("K", srv.Client())
	c.base = srv.URL
	code, err := c.Recognize(context.Background(), []byte("x"))
	if err != nil || code != "3JnJX" {
		t.Fatalf("got %q err=%v, want 3JnJX with all whitespace stripped", code, err)
	}
}

func TestOCRClientRecognizeErrors(t *testing.T) {
	cases := map[string]string{
		"processing error": `{"ParsedResults":[],"OCRExitCode":1,"IsErroredOnProcessing":true}`,
		"bad exit code":    `{"ParsedResults":[{"ParsedText":"x"}],"OCRExitCode":3,"IsErroredOnProcessing":false}`,
		"no results":       `{"ParsedResults":[],"OCRExitCode":1,"IsErroredOnProcessing":false}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, body)
			}))
			defer srv.Close()
			c := NewOCRClient("K", srv.Client())
			c.base = srv.URL
			if _, err := c.Recognize(context.Background(), []byte("x")); err == nil {
				t.Fatalf("%s: expected error", name)
			}
		})
	}
}

func TestOCRClientRecognizeHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := NewOCRClient("K", srv.Client())
	c.base = srv.URL
	_, err := c.Recognize(context.Background(), []byte("x"))
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("want 429 error, got %v", err)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/notify/ -run TestOCRClient -v`
Expected: FAIL — `undefined: NewOCRClient`.

- [ ] **Step 3: Implement `ocr.go`**

```go
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
)

// OCRClient calls the OCR.space parse/image endpoint to read a captcha image.
// OCREngine=3 is hardcoded on every request (hard requirement).
type OCRClient struct {
	apiKey string
	base   string
	http   *http.Client
}

// NewOCRClient builds the client; a nil httpClient defaults to http.DefaultClient.
func NewOCRClient(apiKey string, httpClient *http.Client) *OCRClient {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &OCRClient{apiKey: apiKey, base: "https://api.ocr.space", http: httpClient}
}

type ocrResponse struct {
	ParsedResults []struct {
		ParsedText string `json:"ParsedText"`
	} `json:"ParsedResults"`
	OCRExitCode           int  `json:"OCRExitCode"`
	IsErroredOnProcessing bool `json:"IsErroredOnProcessing"`
}

// Recognize uploads img as multipart "file" and returns the parsed captcha text
// with all whitespace stripped (OCR sometimes inserts spaces/newlines).
func (o *OCRClient) Recognize(ctx context.Context, img []byte) (string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "captcha.png")
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(img); err != nil {
		return "", err
	}
	mw.Close()

	endpoint := o.base + "/parse/image?apikey=" + url.QueryEscape(o.apiKey) +
		"&OCREngine=3&language=eng&scale=true&isOverlayRequired=false"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	res, err := o.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("ocr.space: status %d", res.StatusCode)
	}

	var parsed ocrResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("ocr.space: decode: %w", err)
	}
	if parsed.IsErroredOnProcessing {
		return "", fmt.Errorf("ocr.space: processing error")
	}
	if parsed.OCRExitCode != 1 {
		return "", fmt.Errorf("ocr.space: OCRExitCode %d", parsed.OCRExitCode)
	}
	if len(parsed.ParsedResults) == 0 {
		return "", fmt.Errorf("ocr.space: no parsed results")
	}
	return stripWhitespace(parsed.ParsedResults[0].ParsedText), nil
}

// stripWhitespace removes every whitespace rune (captcha codes contain none).
func stripWhitespace(s string) string {
	return strings.Join(strings.Fields(s), "")
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/notify/ -run TestOCRClient -v`
Expected: PASS (all four).

- [ ] **Step 5: Commit**

```bash
git add internal/notify/ocr.go internal/notify/ocr_test.go
git commit -m "feat(notify): OCR.space client for captcha recognition (OCREngine=3)"
```

---

### Task 2: Telegram `SendPhotoTo` + `AwaitReplyFrom` (DM fallback primitives)

**Files:**
- Modify: `internal/notify/telegram.go`
- Test: `internal/notify/telegram_ocr_test.go`

- [ ] **Step 1: Write the failing tests**

```go
package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSendPhotoToTargetsChatID(t *testing.T) {
	var gotChatID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseMultipartForm(1 << 20)
		gotChatID = r.FormValue("chat_id")
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	tg := NewTelegram("T", "555", "")
	tg.base = srv.URL
	tg.httpc = srv.Client()
	if err := tg.SendPhotoTo("9001", []byte("PNG"), "hi"); err != nil {
		t.Fatalf("SendPhotoTo: %v", err)
	}
	if gotChatID != "9001" {
		t.Fatalf("chat_id = %q, want 9001 (the explicit recipient, not the group)", gotChatID)
	}
}

func TestAwaitReplyFromAcceptsFallbackChat(t *testing.T) {
	// The seed getUpdates (no offset) returns empty so offset stays 0; the next
	// call (offset=0) returns the messages — mirrors the solver_test.go pattern.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case hasSuffix(r.URL.Path, "/getMe"):
			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
		case hasSuffix(r.URL.Path, "/getUpdates"):
			if r.URL.Query().Get("offset") == "" {
				w.Write([]byte(`{"result":[]}`))
				return
			}
			// A reply from fallback DM chat 9001 must be accepted; a stray group
			// message from 555 must be ignored by AwaitReplyFrom.
			w.Write([]byte(`{"result":[
				{"update_id":5,"message":{"chat":{"id":555},"text":"WRONG"}},
				{"update_id":6,"message":{"chat":{"id":9001},"text":"HUM9"}}
			]}`))
		default:
			w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()
	tg := NewTelegram("T", "555", "")
	tg.base = srv.URL
	tg.httpc = srv.Client()
	code, err := tg.AwaitReplyFrom(context.Background(), 5*time.Second, []string{"9001", "9002"})
	if err != nil {
		t.Fatalf("AwaitReplyFrom: %v", err)
	}
	if code != "HUM9" {
		t.Fatalf("code = %q, want HUM9 (reply from allowed fallback chat 9001)", code)
	}
}

func hasSuffix(s, suffix string) bool { return len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix }
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/notify/ -run 'TestSendPhotoTo|TestAwaitReplyFrom' -v`
Expected: FAIL — `undefined: SendPhotoTo` / `AwaitReplyFrom`.

- [ ] **Step 3: Refactor `SendPhoto` and add `SendPhotoTo`**

In `internal/notify/telegram.go`, replace the existing `SendPhoto` method (lines ~166-193) with:

```go
// SendPhoto posts the captcha photo to the configured group/channel chat.
func (t *Telegram) SendPhoto(png []byte, caption string) error {
	return t.SendPhotoTo(t.chatID, png, caption)
}

// SendPhotoTo posts the captcha photo to a specific chat ID (the OCR human-
// fallback DM recipients). The recipient must have /started the bot first.
func (t *Telegram) SendPhotoTo(chatID string, png []byte, caption string) error {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("chat_id", chatID)
	mw.WriteField("caption", caption)
	fw, err := mw.CreateFormFile("photo", "captcha.png")
	if err != nil {
		return err
	}
	fw.Write(png)
	mw.Close()
	req, err := http.NewRequest(http.MethodPost, t.api("sendPhoto"), &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := t.httpc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, res.Body)
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("telegram sendPhoto: status %d", res.StatusCode)
	}
	return nil
}
```

- [ ] **Step 4: Generalize reply extraction (`extractReplyFrom`) and add `AwaitReplyFrom`**

Replace the existing `extractReplyText` function (lines ~67-112) with a thin wrapper over a new accept-set core, preserving identical behavior for current callers:

```go
// extractReplyText keeps the channel+linked-chat accept semantics for the
// Telegram-group solver; it delegates to extractReplyFrom.
func extractReplyText(raw []byte, channelID, linkedChatID string, botID int64) string {
	accept := map[string]bool{channelID: true}
	if linkedChatID != "" {
		accept[linkedChatID] = true
	}
	return extractReplyFrom(raw, accept, channelID, botID)
}

// extractReplyFrom scans 4 update kinds newest-first and returns the first
// trimmed text from a chat in accept, rejecting auto-forward / service 777000 /
// channel-echo (vs channelID) / own-bot. channelID is used only for the
// channel-echo reject and may be "".
func extractReplyFrom(raw []byte, accept map[string]bool, channelID string, botID int64) string {
	var u tgUpdates
	if err := json.Unmarshal(raw, &u); err != nil {
		return ""
	}
	for i := len(u.Result) - 1; i >= 0; i-- {
		up := u.Result[i]
		msg := up.Message
		if msg == nil {
			msg = up.EditedMessage
		}
		if msg == nil {
			msg = up.ChannelPost
		}
		if msg == nil {
			msg = up.EditedChannelPost
		}
		if msg == nil || msg.Text == nil {
			continue
		}
		if !accept[strconv.FormatInt(int64(msg.Chat.ID), 10)] {
			continue
		}
		if msg.IsAutomaticForward {
			continue
		}
		if msg.From != nil && int64(msg.From.ID) == telegramServiceID {
			continue
		}
		if channelID != "" && msg.SenderChat != nil && strconv.FormatInt(int64(msg.SenderChat.ID), 10) == channelID {
			continue
		}
		if botID != 0 && msg.From != nil && int64(msg.From.ID) == botID {
			continue
		}
		return strings.TrimSpace(*msg.Text)
	}
	return ""
}
```

Then refactor the long-poll loop so `AwaitReply` and `AwaitReplyFrom` share it. Replace the existing `AwaitReply` method (lines ~246-286) with:

```go
// AwaitReply long-polls for a reply from the configured channel / linked chat.
func (t *Telegram) AwaitReply(ctx context.Context, timeout time.Duration) (string, error) {
	t.resolveContext()
	accept := map[string]bool{t.chatID: true}
	if t.linkedChatID != "" {
		accept[t.linkedChatID] = true
	}
	return t.awaitReplyLoop(ctx, timeout, accept)
}

// AwaitReplyFrom long-polls for a reply from any of the allowed chat IDs (the
// OCR human-fallback DMs). Empty IDs are ignored.
func (t *Telegram) AwaitReplyFrom(ctx context.Context, timeout time.Duration, allowed []string) (string, error) {
	t.resolveContext()
	accept := map[string]bool{}
	for _, id := range allowed {
		if id != "" {
			accept[id] = true
		}
	}
	return t.awaitReplyLoop(ctx, timeout, accept)
}

func (t *Telegram) awaitReplyLoop(ctx context.Context, timeout time.Duration, accept map[string]bool) (string, error) {
	deadline := time.Now().Add(timeout)
	var offset int64
	if b, err := t.getJSON(t.api("getUpdates")); err == nil {
		var seed tgSeed
		if json.Unmarshal(b, &seed) == nil && len(seed.Result) > 0 {
			offset = seed.Result[len(seed.Result)-1].UpdateID + 1
		}
	}
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}
		b, err := t.getJSON(t.api("getUpdates") + "?timeout=20&offset=" + strconv.FormatInt(offset, 10))
		if err != nil {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Second):
			}
			continue
		}
		if text := extractReplyFrom(b, accept, t.chatID, t.botID); text != "" {
			return text, nil
		}
		var ups tgSeed
		if json.Unmarshal(b, &ups) == nil && len(ups.Result) > 0 {
			offset = ups.Result[len(ups.Result)-1].UpdateID + 1
		} else {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
	return "", fmt.Errorf("no captcha code received from Telegram within timeout")
}
```

> Note: the seed call uses an empty `accept` semantics identical to before. `AwaitReply` keeps building `accept` *after* `resolveContext()` so a lazily-resolved `linkedChatID` is included — same as the original.

- [ ] **Step 5: Run the full notify suite to verify nothing regressed**

Run: `go test ./internal/notify/ -v`
Expected: PASS — new `TestSendPhotoTo*` / `TestAwaitReplyFrom*` pass AND the existing `extractReplyText` / `AwaitReply` / `SendPhoto` tests still pass.

- [ ] **Step 6: Commit**

```bash
git add internal/notify/telegram.go internal/notify/telegram_ocr_test.go
git commit -m "feat(notify): SendPhotoTo + AwaitReplyFrom for OCR human DM fallback"
```

---

## Chunk 2: The `ocrSolver` state machine

### Task 3: `ocrSolver` — OCR-first, human-DM fallback

**Files:**
- Create: `internal/notify/solver_ocr.go`
- Test: `internal/notify/solver_ocr_test.go`

- [ ] **Step 1: Write the failing tests**

```go
package notify

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// fakeRecognizer returns a scripted code/error and counts calls.
type fakeRecognizer struct {
	code  string
	err   error
	calls int32
}

func (f *fakeRecognizer) Recognize(ctx context.Context, img []byte) (string, error) {
	atomic.AddInt32(&f.calls, 1)
	return f.code, f.err
}

func newTestTelegram(t *testing.T, replyCode string) (*Telegram, *int32) {
	var photoCalls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/sendPhoto"):
			atomic.AddInt32(&photoCalls, 1)
			w.Write([]byte(`{"ok":true}`))
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			if r.URL.Query().Get("offset") == "" {
				w.Write([]byte(`{"result":[]}`))
				return
			}
			fmt.Fprintf(w, `{"result":[{"update_id":7,"message":{"chat":{"id":9001},"text":%q}}]}`, replyCode)
		default:
			w.Write([]byte(`{"ok":true}`))
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	tg := NewTelegram("T", "555", "")
	tg.base = srv.URL
	tg.httpc = srv.Client()
	return tg, &photoCalls
}

func TestOCRSolverSucceedsWithoutHuman(t *testing.T) {
	tg, photoCalls := newTestTelegram(t, "UNUSED")
	rec := &fakeRecognizer{code: "OCR1"}
	s := NewOCRSolver(rec, func() ([]byte, error) { return []byte("IMG"), nil }, tg, []string{"9001"}, 5)

	code, err := s.Solve(context.Background())
	if err != nil || code != "OCR1" {
		t.Fatalf("Solve = %q err=%v, want OCR1", code, err)
	}
	if got := atomic.LoadInt32(photoCalls); got != 0 {
		t.Fatalf("sendPhoto called %d times on OCR success, want 0 (silent)", got)
	}
}

func TestOCRSolverFallsBackToHumanAfterMax(t *testing.T) {
	tg, photoCalls := newTestTelegram(t, "HUM9")
	rec := &fakeRecognizer{code: "BAD"}
	s := NewOCRSolver(rec, func() ([]byte, error) { return []byte("IMG"), nil }, tg, []string{"9001", "9002"}, 5)

	// 5 OCR attempts, each rejected by reboks (Invalidate).
	for i := 0; i < 5; i++ {
		code, err := s.Solve(context.Background())
		if err != nil || code != "BAD" {
			t.Fatalf("attempt %d: Solve = %q err=%v, want BAD", i, code, err)
		}
		s.Invalidate("BAD")
	}
	// 6th solve must escalate to a human DM.
	code, err := s.Solve(context.Background())
	if err != nil || code != "HUM9" {
		t.Fatalf("after 5 fails: Solve = %q err=%v, want HUM9 (human)", code, err)
	}
	// One photo per fallback recipient (2).
	if got := atomic.LoadInt32(photoCalls); got != 2 {
		t.Fatalf("sendPhoto called %d times, want 2 (one per fallback id)", got)
	}
}

func TestOCRSolverTransportErrorEscalatesImmediately(t *testing.T) {
	tg, photoCalls := newTestTelegram(t, "HUM9")
	rec := &fakeRecognizer{err: fmt.Errorf("ocr.space: status 429")}
	s := NewOCRSolver(rec, func() ([]byte, error) { return []byte("IMG"), nil }, tg, []string{"9001"}, 5)

	code, err := s.Solve(context.Background())
	if err != nil || code != "HUM9" {
		t.Fatalf("Solve = %q err=%v, want HUM9 (immediate human on OCR API error)", code, err)
	}
	if got := atomic.LoadInt32(photoCalls); got != 1 {
		t.Fatalf("sendPhoto called %d times, want 1", got)
	}
}

func TestOCRSolverSingleFlightOneRecognize(t *testing.T) {
	tg, _ := newTestTelegram(t, "UNUSED")
	rec := &fakeRecognizer{code: "OCR1"}
	s := NewOCRSolver(rec, func() ([]byte, error) { return []byte("IMG"), nil }, tg, []string{"9001"}, 5)

	const N = 50
	var wg sync.WaitGroup
	wg.Add(N)
	for i := 0; i < N; i++ {
		go func() { defer wg.Done(); s.Solve(context.Background()) }()
	}
	wg.Wait()
	if got := atomic.LoadInt32(&rec.calls); got != 1 {
		t.Fatalf("Recognize called %d times across a burst, want 1 (single-flight + cache)", got)
	}
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `go test ./internal/notify/ -run TestOCRSolver -v`
Expected: FAIL — `undefined: NewOCRSolver`.

- [ ] **Step 3: Implement `solver_ocr.go`**

```go
package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"

	"golang.org/x/sync/singleflight"
)

// OCRRecognizer is the subset of *OCRClient the solver depends on (fakeable).
type OCRRecognizer interface {
	Recognize(ctx context.Context, img []byte) (string, error)
}

// ocrSolver solves the captcha with OCR first and escalates to human Telegram
// DMs after ocrMax reboks rejections. It implements CaptchaSolver.
type ocrSolver struct {
	ocr         OCRRecognizer
	fetchImage  func() ([]byte, error)
	tg          *Telegram
	fallbackIDs []string
	ocrMax      int

	sf singleflight.Group
	mu sync.Mutex

	solved        string
	lastImageHash string
	attempts      int
	humanMode     bool
	humanCode     string
}

// NewOCRSolver builds the OCR-first solver. ocrMax is the number of OCR attempts
// (reboks rejections) before the human DM fallback; values < 1 are clamped to 1.
func NewOCRSolver(ocr OCRRecognizer, fetchImage func() ([]byte, error), tg *Telegram, fallbackIDs []string, ocrMax int) CaptchaSolver {
	if ocrMax < 1 {
		ocrMax = 1
	}
	return &ocrSolver{ocr: ocr, fetchImage: fetchImage, tg: tg, fallbackIDs: fallbackIDs, ocrMax: ocrMax}
}

func (s *ocrSolver) Solve(ctx context.Context) (string, error) {
	s.mu.Lock()
	if s.solved != "" {
		code := s.solved
		s.mu.Unlock()
		return code, nil
	}
	s.mu.Unlock()

	v, err, _ := s.sf.Do("captcha", func() (any, error) {
		s.mu.Lock()
		if s.solved != "" {
			code := s.solved
			s.mu.Unlock()
			return code, nil
		}
		human := s.humanMode || s.attempts >= s.ocrMax
		s.mu.Unlock()
		if human {
			return s.humanSolve(ctx)
		}
		return s.ocrSolve(ctx)
	})
	if err != nil {
		return "", err
	}
	return v.(string), nil
}

// ocrSolve fetches the live image and recognizes it. A transport/API error
// escalates to humans immediately (don't burn rounds on a dead API).
func (s *ocrSolver) ocrSolve(ctx context.Context) (string, error) {
	img, err := s.fetchImage()
	if err != nil {
		return "", err
	}
	code, err := s.ocr.Recognize(ctx, img)
	if err != nil {
		s.mu.Lock()
		s.humanMode = true
		s.mu.Unlock()
		return s.humanSolve(ctx)
	}
	s.mu.Lock()
	s.solved = code
	s.mu.Unlock()
	return code, nil
}

// humanSolve DMs the captcha image to each fallback recipient (deduped by image
// hash) and waits for the first reply from any of them.
func (s *ocrSolver) humanSolve(ctx context.Context) (string, error) {
	img, err := s.fetchImage()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(img)
	hash := hex.EncodeToString(sum[:])

	s.mu.Lock()
	send := hash != s.lastImageHash
	if send {
		s.lastImageHash = hash
	}
	s.mu.Unlock()

	if send {
		caption := "REBOKS captcha — OCR failed, need a human. Reply with the code."
		for _, id := range s.fallbackIDs {
			// Non-fatal: a recipient who never /started the bot errors; others still receive it.
			_ = s.tg.SendPhotoTo(id, img, caption)
		}
	}
	code, err := s.tg.AwaitReplyFrom(ctx, captchaReplyTimeout, s.fallbackIDs)
	if err != nil {
		return "", err
	}
	if code == "" {
		return "", fmt.Errorf("no captcha code received from Telegram within timeout")
	}
	s.mu.Lock()
	s.solved = code
	s.humanCode = code
	s.mu.Unlock()
	return code, nil
}

// Invalidate counts one reboks rejection of the currently-cached code (the
// `s.solved == code` guard dedups concurrent burst rejections of the same code).
// At ocrMax rejections it flips to human mode.
func (s *ocrSolver) Invalidate(code string) {
	s.mu.Lock()
	if s.solved == code {
		s.solved = ""
		s.lastImageHash = ""
		s.attempts++
		if s.attempts >= s.ocrMax {
			s.humanMode = true
		}
	}
	s.mu.Unlock()
}

// Confirm echoes acceptance only for a human-provided code (OCR successes stay
// silent — no Telegram noise on the happy path).
func (s *ocrSolver) Confirm(code string) {
	s.mu.Lock()
	notify := s.humanCode == code
	if notify {
		s.humanCode = ""
	}
	s.mu.Unlock()
	if notify {
		_ = s.tg.SendMessage(`✅ Captcha accepted — "<code>` + escapeHTML(code) + `</code>" worked.`)
	}
}
```

> `captchaReplyTimeout` is already defined in `solver.go` (same package); reuse it.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/notify/ -run TestOCRSolver -race -v` (the `-race` flag is cheap insurance given the single-flight burst test).
Expected: PASS (all four), no race warnings.

> **Intentional behavior note:** `Invalidate` is deliberately *silent* during the OCR phase (no per-rejection Telegram message) — the "OCR failed, need a human" handoff is announced once via the DM caption in `humanSolve`, not by `Invalidate`. A stale `humanCode` after a rejection is harmless (overwritten on the next human reply). This is a conscious simplification of spec §2's "one-time give-up notice."

- [ ] **Step 5: Run the full notify suite**

Run: `go test ./internal/notify/ -v`
Expected: PASS (OCR + existing Telegram-solver tests).

- [ ] **Step 6: Commit**

```bash
git add internal/notify/solver_ocr.go internal/notify/solver_ocr_test.go
git commit -m "feat(notify): ocrSolver — OCR-first captcha with human DM fallback"
```

---

## Chunk 3: Config, wiring, infra

### Task 4: Config env fields

**Files:**
- Modify: `internal/config/env.go`
- Test: `internal/config/env_test.go`

- [ ] **Step 1: Write the failing test (append to `env_test.go`)**

```go
func TestLoadEnvOCRFields(t *testing.T) {
	base := map[string]string{
		"DB_PASSWORD":  "pw",
		"PROJECT_REF":  "ref",
		"NUS_USERNAME": "a@u.nus.edu",
		"NUS_PASSWORD": "secret",
	}
	for k, v := range base {
		t.Setenv(k, v)
	}
	t.Setenv("OCR_ENABLED", "true")
	t.Setenv("OCR_API_KEY", "K886")
	t.Setenv("OCR_FALLBACK_CHAT_IDS", " 9001 , 9002 ,")

	e, err := LoadEnv()
	if err != nil {
		t.Fatalf("LoadEnv: %v", err)
	}
	if !e.OCREnabled {
		t.Error("OCREnabled = false, want true")
	}
	if e.OCRAPIKey != "K886" {
		t.Errorf("OCRAPIKey = %q, want K886", e.OCRAPIKey)
	}
	if len(e.OCRFallbackChatIDs) != 2 || e.OCRFallbackChatIDs[0] != "9001" || e.OCRFallbackChatIDs[1] != "9002" {
		t.Errorf("OCRFallbackChatIDs = %#v, want [9001 9002] trimmed", e.OCRFallbackChatIDs)
	}
}

func TestLoadEnvOCREnabledRequiresKey(t *testing.T) {
	for k, v := range map[string]string{
		"DB_PASSWORD": "pw", "PROJECT_REF": "ref",
		"NUS_USERNAME": "a@u.nus.edu", "NUS_PASSWORD": "secret",
	} {
		t.Setenv(k, v)
	}
	t.Setenv("OCR_ENABLED", "true")
	t.Setenv("OCR_API_KEY", "")
	os.Unsetenv("OCR_API_KEY")
	if _, err := LoadEnv(); err == nil {
		t.Fatal("expected error when OCR_ENABLED=true but OCR_API_KEY unset")
	}
}
```

- [ ] **Step 2: Run to verify failure**

Run: `go test ./internal/config/ -run TestLoadEnvOCR -v`
Expected: FAIL — `e.OCREnabled undefined`.

- [ ] **Step 3: Implement the env changes**

In `internal/config/env.go`, add `"strings"` to the import block. Extend the `Env` struct:

```go
type Env struct {
	DatabaseURL          string
	ReboksUser           string
	ReboksPass           string
	TelegramBotToken     string
	TelegramChatID       string
	TelegramLinkedChatID string
	OCREnabled           bool
	OCRAPIKey            string
	OCRFallbackChatIDs   []string
}
```

In `LoadEnv`, after the existing `e := Env{...}` literal is populated, set the OCR fields (add to the literal or assign after it):

```go
	e.OCREnabled = parseBool(os.Getenv("OCR_ENABLED"))
	e.OCRAPIKey = os.Getenv("OCR_API_KEY")
	e.OCRFallbackChatIDs = splitCSV(os.Getenv("OCR_FALLBACK_CHAT_IDS"))
```

Add the validation just before the final `return e, nil` (after the NUS creds check):

```go
	if e.OCREnabled && e.OCRAPIKey == "" {
		return e, fmt.Errorf("OCR_API_KEY is required when OCR_ENABLED is true")
	}
```

Add the two helpers at the bottom of the file:

```go
// parseBool treats 1/true/yes/on (case-insensitive) as true; everything else false.
func parseBool(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// splitCSV splits a comma list, trimming whitespace and dropping empty entries.
func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
```

- [ ] **Step 4: Run to verify pass**

Run: `go test ./internal/config/ -run TestLoadEnv -v`
Expected: PASS (new OCR tests + existing env tests).

- [ ] **Step 5: Commit**

```bash
git add internal/config/env.go internal/config/env_test.go
git commit -m "feat(config): OCR_ENABLED / OCR_API_KEY / OCR_FALLBACK_CHAT_IDS env"
```

---

### Task 5: Fire-loop submit cap + solver selection

**Files:**
- Modify: `internal/booking/fire.go:16-19` (the const block) and `:68`,`:91` (cap usage)
- Modify: `cmd/reboks/book.go`

- [ ] **Step 1: Make the captcha submit cap a settable var**

In `internal/booking/fire.go`, replace the const block:

```go
const (
	captchaRetries = 4
	addRetries     = 3
)
```

with:

```go
const addRetries = 3

// captchaSubmitCap bounds the captcha solve→submit loop. Default 4 (the
// Telegram-only path, unchanged). SetCaptchaSubmitCap raises it when OCR is
// enabled so the OCR retries + human fallback fit; the solver owns the real
// give-up decision, this is only a safety bound. Set once before firing — Run
// is single-threaded at the point it would be set, so no concurrent writers.
var captchaSubmitCap = 4

// SetCaptchaSubmitCap overrides the captcha submit-loop bound. n <= 0 is ignored.
func SetCaptchaSubmitCap(n int) {
	if n > 0 {
		captchaSubmitCap = n
	}
}
```

Then in `searchWithCaptcha` replace both `captchaRetries` references with `captchaSubmitCap`:
- the loop guard `attempt <= captchaRetries` → `attempt <= captchaSubmitCap`
- the error `"captcha still present after %d retries", captchaRetries` → `..., captchaSubmitCap`

- [ ] **Step 2: Verify booking tests still pass (default 4 unchanged)**

Run: `go test ./internal/booking/ -v`
Expected: PASS — no behavior change; cap defaults to 4 exactly as before.

- [ ] **Step 3: Wire solver selection in `book.go`**

In `cmd/reboks/book.go` (no new imports needed — `NewOCRClient` takes `nil`). **Leave the `fetchImage` closure exactly as it is** (do NOT re-match its comment lines — they vary). Replace ONLY this single line (currently line 84):

```go
	solver := notify.NewCaptchaSolver(tg, fetchImage)
```

with the if/else block:

```go
	var solver notify.CaptchaSolver
	if env.OCREnabled {
		const ocrMaxAttempts = 5
		if len(env.OCRFallbackChatIDs) == 0 {
			log.Print("OCR enabled but OCR_FALLBACK_CHAT_IDS empty — no human fallback recipients")
		}
		// Headroom for ocrMaxAttempts OCR tries + a few human re-prompts.
		booking.SetCaptchaSubmitCap(ocrMaxAttempts + 4)
		// Pass nil so NewOCRClient supplies its own bounded-timeout client
		// (the booking hot path runs on a deadline-less context.Background()).
		solver = notify.NewOCRSolver(
			notify.NewOCRClient(env.OCRAPIKey, nil),
			fetchImage, tg, env.OCRFallbackChatIDs, ocrMaxAttempts,
		)
		log.Printf("captcha: OCR enabled (%d OCR tries, %d fallback recipients)",
			ocrMaxAttempts, len(env.OCRFallbackChatIDs))
	} else {
		solver = notify.NewCaptchaSolver(tg, fetchImage)
	}
```

- [ ] **Step 4: Build the whole module + run all tests**

Run: `go build ./... && go test ./...`
Expected: PASS, clean build. (`book.go` has no unit test; the build is the check.)

- [ ] **Step 5: Commit**

```bash
git add internal/booking/fire.go cmd/reboks/book.go
git commit -m "feat(booking): select OCR solver when OCR_ENABLED; raise captcha cap"
```

---

### Task 6: Infra + docs

**Files:**
- Modify: `infra/locals.tf:10-21`
- Modify: `.env.example`

- [ ] **Step 1: Register the new SSM keys**

In `infra/locals.tf`, add `OCR_API_KEY` to `ssm_secrets` and the two non-secret keys to `ssm_params`:

```hcl
  ssm_secrets = toset([
    "NUS_USERNAME",
    "NUS_PASSWORD",
    "DB_PASSWORD",
    "TELEGRAM_BOT_TOKEN",
    "OCR_API_KEY",
  ])

  ssm_params = toset([
    "PROJECT_REF",
    "TELEGRAM_CHAT_ID",
    "TELEGRAM_LINKED_CHAT_ID",
    "OCR_ENABLED",
    "OCR_FALLBACK_CHAT_IDS",
  ])
```

> The `ecs.tf` `secrets`/`environment` loops consume these sets automatically — no `ecs.tf` edit. The actual values are filled into the SSM parameters out-of-band (`value = "placeholder"` + `ignore_changes`), same as every other secret.

- [ ] **Step 2: Validate the Terraform parses**

Run: `cd infra && terraform fmt -check && terraform validate; cd ..`
Expected: formatting clean; `validate` succeeds (or fails only on missing AWS creds/backend — in that case at least `terraform fmt -check` must pass and there must be no HCL syntax error). If `validate` needs init, `terraform fmt -check` alone is the required gate.

- [ ] **Step 3: Document the env vars in `.env.example`**

Append a new section:

```bash
# --- OCR captcha auto-solve (optional; OCR-first with Telegram DM fallback) ---
# When OCR_ENABLED is true, the bot solves the captcha via OCR.space first and
# only DMs humans (OCR_FALLBACK_CHAT_IDS) after 5 failed OCR attempts.
# OCR_ENABLED=true
# OCR_API_KEY=your_ocrspace_api_key          # required when OCR_ENABLED=true
# OCR_FALLBACK_CHAT_IDS=11111111,22222222    # numeric chat IDs; each must /start the bot
```

- [ ] **Step 4: Commit**

```bash
git add infra/locals.tf .env.example
git commit -m "feat(infra): wire OCR_API_KEY/OCR_ENABLED/OCR_FALLBACK_CHAT_IDS into SSM"
```

---

### Task 7: Final full verification

- [ ] **Step 1: Build + vet + test everything**

Run: `go build ./... && go vet ./... && go test ./...`
Expected: clean build, no vet findings, all packages PASS.

- [ ] **Step 2: Confirm flag-off path is untouched**

Manually confirm (read, not run): with `OCR_ENABLED` unset, `book.go` constructs `notify.NewCaptchaSolver` and `captchaSubmitCap` stays 4 — identical to pre-change behavior.

- [ ] **Step 3: Push the branch and open a PR (only if the user asks)**

```bash
git push -u origin feat/ocr-captcha-solver
```

---

## Notes for the implementer

- **TDD order matters:** within each task, write the test, watch it fail for the *right* reason, then implement. Don't batch.
- **DRY:** `extractReplyFrom` and `awaitReplyLoop` are deliberately shared by the group and DM paths — don't copy-paste a second poll loop.
- **Don't touch the flag-off path's behavior.** The default `captchaSubmitCap = 4` and the `else` branch in `book.go` must reproduce today's behavior exactly.
- **Known risks (from the spec, not blockers):** OCR accuracy on securimage is likely low (human fallback is the safety net); re-fetching the captcha image may rotate the server-side answer — verify with a live `--dry-run` before trusting it in prod; the free OCR.space key has rate caps (a 429 surfaces as a transport error → immediate human handoff).
- **`@` skill references:** use `@superpowers:test-driven-development` discipline per task and `@superpowers:verification-before-completion` before claiming any task done.
