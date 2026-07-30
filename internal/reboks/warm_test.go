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
