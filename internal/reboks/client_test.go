package reboks

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNewClientCookieHeader(t *testing.T) {
	c := NewClient(map[string]string{"ci_session": "abc123", "csrf_cookie_name": "token456"})
	h := c.cookieHeader()
	if !strings.Contains(h, "ci_session=abc123") {
		t.Fatalf("missing ci_session: %q", h)
	}
	if !strings.Contains(h, "csrf_cookie_name=token456") {
		t.Fatalf("missing csrf_cookie_name: %q", h)
	}
}

func TestURLConcatKeepsIndexPHP(t *testing.T) {
	c := NewClient(nil)
	got := c.url("/facilities/group_booking")
	want := "https://reboks.nus.edu.sg/nus_public_web/public/index.php/facilities/group_booking"
	if got != want {
		t.Fatalf("url = %q, want %q", got, want)
	}
}

func TestURLConcatHonorsEnvOverrideAtRuntime(t *testing.T) {
	t.Setenv("REBOKS_BASE_URL", "http://example.test/x")
	c := NewClient(nil)
	got := c.url("/home")
	want := "http://example.test/x/home"
	if got != want {
		t.Fatalf("url = %q, want %q (env override not read per call)", got, want)
	}
}

func TestExtractCSRF(t *testing.T) {
	c := NewClient(nil)
	c.extractCSRF(`<input type="hidden" name="csrf_test_name" value="abc123def456">`)
	if c.CSRF() != "abc123def456" {
		t.Fatalf("csrf = %q, want abc123def456", c.CSRF())
	}
}

func TestExtractCSRFNoMatchKeepsOld(t *testing.T) {
	c := NewClient(nil)
	c.extractCSRF(`<input name="csrf_test_name" value="first">`)
	c.extractCSRF(`<div>no token here</div>`)
	if c.CSRF() != "first" {
		t.Fatalf("csrf overwritten on no-match: %q", c.CSRF())
	}
}

func TestNewTransport_aggressivePoolDefault(t *testing.T) {
	tr := newTransport()
	if tr.MaxConnsPerHost != 64 {
		t.Fatalf("MaxConnsPerHost = %d, want 64", tr.MaxConnsPerHost)
	}
	if tr.MaxIdleConnsPerHost != 64 {
		t.Fatalf("MaxIdleConnsPerHost = %d, want 64 (default 2 serializes waves)", tr.MaxIdleConnsPerHost)
	}
}

func TestNewTransport_envOverride(t *testing.T) {
	t.Setenv("REBOKS_MAX_CONNS_PER_HOST", "16")
	if n := newTransport().MaxConnsPerHost; n != 16 {
		t.Fatalf("MaxConnsPerHost = %d, want 16 (env override)", n)
	}
}

func TestNewClient_usesPooledTransport(t *testing.T) {
	tr, ok := NewClient(nil).httpc.Transport.(*http.Transport)
	if !ok {
		t.Fatal("NewClient did not set a *http.Transport")
	}
	if tr.MaxConnsPerHost != 64 {
		t.Fatalf("client transport MaxConnsPerHost = %d, want 64", tr.MaxConnsPerHost)
	}
}

func TestWarmConnections_firesNConcurrentGets(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	c := newTestClient(t, srv) // helper in cart_test.go: points the client at srv
	c.WarmConnections("/home", 5)
	if got := atomic.LoadInt32(&hits); got != 5 {
		t.Fatalf("warm GETs = %d, want 5", got)
	}
}

// TestMaxConnsPerHost_fallbackDefaults asserts every invalid form of
// REBOKS_MAX_CONNS_PER_HOST (empty, non-numeric, zero, negative) falls back to
// the 64 default rather than propagating a nonsensical or zero pool ceiling.
func TestMaxConnsPerHost_fallbackDefaults(t *testing.T) {
	cases := []struct {
		name string
		val  string
	}{
		{"empty", ""},
		{"non-numeric", "abc"},
		{"zero", "0"},
		{"negative", "-5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("REBOKS_MAX_CONNS_PER_HOST", tc.val)
			if n := MaxConnsPerHost(); n != 64 {
				t.Fatalf("MaxConnsPerHost() = %d, want 64 (fallback for %q)", n, tc.val)
			}
		})
	}
}
