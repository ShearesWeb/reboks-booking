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

func newOCRTestTelegram(t *testing.T, replyCode string) (*Telegram, *int32) {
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
	tg, photoCalls := newOCRTestTelegram(t, "UNUSED")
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
	tg, photoCalls := newOCRTestTelegram(t, "HUM9")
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
	tg, photoCalls := newOCRTestTelegram(t, "HUM9")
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
	tg, _ := newOCRTestTelegram(t, "UNUSED")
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

// TestOCRSolverInvalidateBurstCounts documents the dedup guarantee: N concurrent
// Invalidate calls for the same cached code advance the attempt counter exactly
// once (the `s.solved == code` guard). Run with -race.
func TestOCRSolverInvalidateBurstCounts(t *testing.T) {
	s := NewOCRSolver(&fakeRecognizer{code: "BAD"}, func() ([]byte, error) { return []byte("IMG"), nil }, nil, nil, 5).(*ocrSolver)
	s.solved = "BAD"

	const N = 100
	var wg sync.WaitGroup
	wg.Add(N)
	for i := 0; i < N; i++ {
		go func() { defer wg.Done(); s.Invalidate("BAD") }()
	}
	wg.Wait()

	s.mu.Lock()
	got := s.attempts
	s.mu.Unlock()
	if got != 1 {
		t.Fatalf("attempts = %d after %d concurrent Invalidate calls, want 1", got, N)
	}
}
