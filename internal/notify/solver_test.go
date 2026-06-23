package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestCaptchaSolverSingleFlightOnePhoto(t *testing.T) {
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
			w.Write([]byte(`{"result":[{"update_id":7,"message":{"chat":{"id":555},"text":"ZX42"}}]}`))
		default:
			w.Write([]byte(`{"ok":true}`))
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	tg := NewTelegram("T", "555", "")
	tg.base = srv.URL
	tg.httpc = srv.Client()

	var fetchCalls int32
	fetch := func() ([]byte, error) {
		atomic.AddInt32(&fetchCalls, 1)
		return []byte("SAME-IMAGE-BYTES"), nil
	}
	solver := NewCaptchaSolver(tg, fetch)

	const N = 50
	var wg sync.WaitGroup
	results := make([]string, N)
	errs := make([]error, N)
	wg.Add(N)
	for i := 0; i < N; i++ {
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = solver.Solve(context.Background())
		}(i)
	}
	wg.Wait()

	for i := 0; i < N; i++ {
		if errs[i] != nil {
			t.Fatalf("Solve[%d] err: %v", i, errs[i])
		}
		if results[i] != "ZX42" {
			t.Fatalf("Solve[%d] = %q, want ZX42", i, results[i])
		}
	}
	if got := atomic.LoadInt32(&photoCalls); got != 1 {
		t.Fatalf("sendPhoto called %d times, want exactly 1", got)
	}
}

func TestCaptchaSolverCachesAcrossCalls(t *testing.T) {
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
			w.Write([]byte(`{"result":[{"update_id":7,"message":{"chat":{"id":555},"text":"CC11"}}]}`))
		default:
			w.Write([]byte(`{"ok":true}`))
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	tg := NewTelegram("T", "555", "")
	tg.base = srv.URL
	tg.httpc = srv.Client()
	solver := NewCaptchaSolver(tg, func() ([]byte, error) { return []byte("IMG"), nil })

	a, err := solver.Solve(context.Background())
	if err != nil || a != "CC11" {
		t.Fatalf("first solve = %q err=%v", a, err)
	}
	b, err := solver.Solve(context.Background())
	if err != nil || b != "CC11" {
		t.Fatalf("second solve = %q err=%v", b, err)
	}
	if got := atomic.LoadInt32(&photoCalls); got != 1 {
		t.Fatalf("sendPhoto called %d times across 2 solves, want 1 (cached)", got)
	}
	// After invalidate, the next solve re-arms and sends a fresh photo.
	solver.Invalidate("CC11")
	c, err := solver.Solve(context.Background())
	if err != nil || c != "CC11" {
		t.Fatalf("third solve = %q err=%v", c, err)
	}
	if got := atomic.LoadInt32(&photoCalls); got != 2 {
		t.Fatalf("sendPhoto called %d times after invalidate, want 2", got)
	}
}
