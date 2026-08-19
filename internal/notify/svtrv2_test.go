package notify

import (
	"context"
	"errors"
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

// TestSVTRv2Recognize_OwnTimeoutIsPlainError proves that when svtrv2's own
// http.Client.Timeout fires while the CALLER's context is still alive, the
// error Recognize returns is a plain error the cascade will advance on — not
// one that satisfies errors.Is(err, context.DeadlineExceeded/Canceled). If it
// did, ocrSolve would mistake our own slow-sidecar timeout for caller-death
// (the fire-time keepalive dying) and spin-retry the same tier forever
// instead of advancing to the next one.
func TestSVTRv2Recognize_OwnTimeoutIsPlainError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		// Ignore write errors: the client may already be gone by the time we
		// finish sleeping, and this handler must never call t.Fatal/t.Errorf
		// from a goroutine that can outlive the test.
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{"text":"x","score":1}`))
	}))
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	r := NewSVTRv2Recognizer(addr, &http.Client{Timeout: 50 * time.Millisecond})

	_, err := r.Recognize(context.Background(), []byte("x"))
	if err == nil {
		t.Fatal("expected error when the client's own Timeout fires")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error wrongly satisfies errors.Is(err, context.DeadlineExceeded): %v", err)
	}
	if errors.Is(err, context.Canceled) {
		t.Fatalf("error wrongly satisfies errors.Is(err, context.Canceled): %v", err)
	}
}

// TestSVTRv2Recognize_CallerCancelPropagates proves that genuine caller
// cancellation (the fire-time keepalive context actually expiring) still
// propagates as a context error, so ocrSolve/Solve correctly treat it as
// caller-death and do not advance the tier or latch a result.
func TestSVTRv2Recognize_CallerCancelPropagates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{"text":"x","score":1}`))
	}))
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	// A client timeout long enough that the caller's ctx expires first.
	r := NewSVTRv2Recognizer(addr, &http.Client{Timeout: 2 * time.Second})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := r.Recognize(ctx, []byte("x"))
	if err == nil {
		t.Fatal("expected error when the caller's context expires")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected errors.Is(err, context.DeadlineExceeded), got %v", err)
	}
}
