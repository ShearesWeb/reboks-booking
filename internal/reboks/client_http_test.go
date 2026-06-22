package reboks

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// rewriteTransport sends every request to the test server regardless of host,
// preserving the path+query so we can assert on it.
type rewriteTransport struct{ target *url.URL }

func (rt *rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req.URL.Scheme = rt.target.Scheme
	req.URL.Host = rt.target.Host
	return http.DefaultTransport.RoundTrip(req)
}

func newTestClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	t.Setenv("REBOKS_BASE_URL", srv.URL)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient(map[string]string{"ci_session": "seed"})
	c.httpc = &http.Client{Transport: &rewriteTransport{target: u}}
	return c
}

func TestGetReturnsOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "ci_session=seed" {
			t.Errorf("cookie header = %q", r.Header.Get("Cookie"))
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	ok, err := c.Get("/home")
	if err != nil || !ok {
		t.Fatalf("Get ok=%v err=%v", ok, err)
	}
}

func TestGetHTMLScrapesCSRF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<input name="csrf_test_name" value="tok99">`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	html, err := c.GetHTML("/cart")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "tok99") {
		t.Fatalf("html = %q", html)
	}
	if c.CSRF() != "tok99" {
		t.Fatalf("csrf = %q, want tok99", c.CSRF())
	}
}

func TestGetJSONDecodes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"name":"basketball","id":"7"}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	var out struct {
		Name string `json:"name"`
		ID   string `json:"id"`
	}
	if err := c.GetJSON("/ajax/x", &out); err != nil {
		t.Fatal(err)
	}
	if out.Name != "basketball" || out.ID != "7" {
		t.Fatalf("out = %+v", out)
	}
}

func TestPostHTMLSendsFormAndScrapesCSRF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("method = %s", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
			t.Errorf("content-type = %q", ct)
		}
		r.ParseForm()
		if r.PostForm.Get("captcha_response") != "AB12" {
			t.Errorf("captcha_response = %q", r.PostForm.Get("captcha_response"))
		}
		w.Write([]byte(`<input name="csrf_test_name" value="postTok">`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	form := url.Values{"csrf_test_name": {"old"}, "captcha_response": {"AB12"}}
	html, err := c.PostHTML("/facilities/group_booking", form)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "postTok") || c.CSRF() != "postTok" {
		t.Fatalf("html=%q csrf=%q", html, c.CSRF())
	}
}

func TestPostFollowRedirectFollowsToFinalURL(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/cart", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/cart/success?id=5", http.StatusSeeOther)
	})
	mux.HandleFunc("/cart/success", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := newTestClient(t, srv)
	final, err := c.PostFollowRedirect("/cart", url.Values{"pay": {"SUBMIT NOW"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(final, "/cart/success") {
		t.Fatalf("final = %q", final)
	}
}

func TestGetFullURLReturnsBytes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("PNGDATA"))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	b, err := c.GetFullURL(srv.URL + "/captcha_setup")
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "PNGDATA" {
		t.Fatalf("body = %q", b)
	}
}
