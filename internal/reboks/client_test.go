package reboks

import (
	"net/http"
	"testing"
)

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
