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
