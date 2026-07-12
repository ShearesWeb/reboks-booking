package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestCaptchaSolverLiveCallerSurvivesCancelledFlight reproduces the fire-time
// handoff: the pre-warm keepalive owns the in-flight solve when kaCancel()
// kills its ctx, and the hot path's solo prime joins that dying flight. The
// prime's own ctx is still live, so it must re-run the solve and get the code,
// not inherit context.Canceled and fail the shot.
func TestCaptchaSolverLiveCallerSurvivesCancelledFlight(t *testing.T) {
	var updatesCalls int32
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/sendPhoto"):
			w.Write([]byte(`{"ok":true}`))
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			if r.URL.Query().Get("offset") == "" {
				w.Write([]byte(`{"result":[]}`))
				return
			}
			// First polled reply is slow so the keepalive flight is still in
			// progress when its ctx dies; later polls answer immediately.
			if atomic.AddInt32(&updatesCalls, 1) == 1 {
				time.Sleep(300 * time.Millisecond)
			}
			w.Write([]byte(`{"result":[{"update_id":7,"message":{"chat":{"id":555},"text":"OK99"}}]}`))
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

	kaCtx, kaCancel := context.WithCancel(context.Background())
	keepaliveErr := make(chan error, 1)
	go func() {
		_, err := solver.Solve(kaCtx) // owns the flight
		keepaliveErr <- err
	}()
	time.Sleep(100 * time.Millisecond) // let the keepalive start the flight
	go func() {
		time.Sleep(50 * time.Millisecond)
		kaCancel() // fire time: abort the keepalive solve mid-flight
	}()

	code, err := solver.Solve(context.Background()) // the solo prime
	if err != nil {
		t.Fatalf("live caller inherited the cancelled flight's error: %v", err)
	}
	if code != "OK99" {
		t.Fatalf("code = %q, want OK99", code)
	}
	if kerr := <-keepaliveErr; kerr == nil {
		t.Log("keepalive solve completed before cancel (timing-dependent, fine)")
	}
}
