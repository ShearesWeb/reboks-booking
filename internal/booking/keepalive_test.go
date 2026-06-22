package booking

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

func TestStartKeepalive_pingsThenStops(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	t.Setenv("REBOKS_BASE_URL", srv.URL)
	c := reboks.NewClient(map[string]string{})

	ctx, cancel := context.WithCancel(context.Background())
	// intervalSeconds=0 means "fast" in test mode: implementation treats <1s as
	// the literal interval via a millisecond floor (see note below).
	stop := startKeepalive(ctx, c, 0)
	time.Sleep(120 * time.Millisecond)
	stop()
	cancel()

	got := atomic.LoadInt32(&hits)
	if got < 1 {
		t.Fatalf("keepalive never pinged (hits=%d)", got)
	}
	after := atomic.LoadInt32(&hits)
	time.Sleep(120 * time.Millisecond)
	if atomic.LoadInt32(&hits) != after {
		t.Fatal("keepalive kept pinging after stop()")
	}
}
