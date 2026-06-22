// /Users/bytedance/shearesweb/reboks-booking/internal/reboks/client_test.go
package reboks

import (
	"strings"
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
