package reboks

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// REBOKS serves an HTML rate-limit page (not JSON) mid-scrape; GetJSON must back
// off and retry rather than hard-failing the whole catalog walk.
func TestGetJSONRetriesOnNonJSON(t *testing.T) {
	old := ajaxRetryBase
	ajaxRetryBase = 0 // no real backoff in tests
	defer func() { ajaxRetryBase = old }()

	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) <= 2 {
			_, _ = w.Write([]byte("<html><body>rate limited</body></html>"))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	t.Setenv("REBOKS_BASE_URL", srv.URL)

	c := NewClient(nil)
	var out struct {
		OK bool `json:"ok"`
	}
	if err := c.GetJSON("/x", &out); err != nil {
		t.Fatalf("GetJSON should succeed after retries: %v", err)
	}
	if !out.OK || atomic.LoadInt32(&n) != 3 {
		t.Fatalf("want ok after 3 calls, got ok=%v calls=%d", out.OK, atomic.LoadInt32(&n))
	}
}

func TestGetJSONFailsAfterAllRetries(t *testing.T) {
	old := ajaxRetryBase
	ajaxRetryBase = 0
	defer func() { ajaxRetryBase = old }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>rate limited</html>"))
	}))
	defer srv.Close()
	t.Setenv("REBOKS_BASE_URL", srv.URL)

	c := NewClient(nil)
	var out struct{}
	err := c.GetJSON("/x", &out)
	if err == nil || !strings.Contains(err.Error(), "rate-limited") {
		t.Fatalf("want rate-limited error after retries, got %v", err)
	}
}
