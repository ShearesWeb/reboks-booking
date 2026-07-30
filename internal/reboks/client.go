package reboks

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ajaxRetryBase is the backoff unit for GetJSON retries (overridable in tests).
var ajaxRetryBase = time.Second

// reboksBaseURL returns the REBOKS base URL, honoring REBOKS_BASE_URL (read per
// call so tests can point the client at an httptest server via t.Setenv).
func reboksBaseURL() string {
	if v := os.Getenv("REBOKS_BASE_URL"); v != "" {
		return v
	}
	return "https://reboks.nus.edu.sg/nus_public_web/public/index.php"
}

var csrfRe = regexp.MustCompile(`name="csrf_test_name"\s+value="([^"]+)"`)

// Client is the CodeIgniter REBOKS HTTP client: an http.Client with a manual
// cookie jar (host-scoped) and the rotating csrf_test_name token.
type Client struct {
	httpc *http.Client
	mu    sync.Mutex
	jar   map[string]string
	csrf  string
}

// httpTimeout caps a single REBOKS round-trip. The hot path runs on a
// deadline-less context and the client does not thread ctx into requests, so
// without this one hung TCP connection would stall a wave slot (or the serial
// solo-prime) forever; a bounded failure falls to the retry queue instead.
const httpTimeout = 30 * time.Second

// MaxConnsPerHost is the per-host connection ceiling for the fire-time blast.
// Go's default MaxIdleConnsPerHost is 2, which serializes concurrent shots onto
// two sockets (each extra request pays a fresh TLS handshake). Read per call
// (like reboksBaseURL) so it is env-tunable and testable; default 64 covers the
// ~40 concurrent shots on a target date. Exported so callers outside this
// package (the booking package's pre-fire warm-burst sizing) can clamp their
// own connection-bound tunables to this same ceiling.
func MaxConnsPerHost() int {
	if v := os.Getenv("REBOKS_MAX_CONNS_PER_HOST"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return 64
}

// newTransport clones the stdlib default transport and raises the per-host
// connection limits so the concurrent fire-time blast reuses a warm pool
// instead of handshaking a new connection per request.
func newTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	n := MaxConnsPerHost()
	t.MaxConnsPerHost = n
	t.MaxIdleConnsPerHost = n
	t.MaxIdleConns = n
	t.IdleConnTimeout = 90 * time.Second
	t.ForceAttemptHTTP2 = true // harmless; REBOKS (old PHP) falls back to HTTP/1.1
	return t
}

// NewClient seeds the cookie jar from the given name->value map (typically the
// chromedp SAML cookies for reboks.nus.edu.sg).
func NewClient(cookies map[string]string) *Client {
	jar := make(map[string]string, len(cookies))
	for k, v := range cookies {
		jar[k] = v
	}
	c := &Client{jar: jar}
	c.httpc = &http.Client{
		Timeout:   httpTimeout,
		Transport: newTransport(),
		// Auto-followed redirects only surface the FINAL response to the caller,
		// so a Set-Cookie on an intermediate hop (CodeIgniter rotating ci_session
		// on a 302) would be lost. Capture each hop's cookies before following,
		// and re-send the updated jar on the next hop.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return http.ErrUseLastResponse
			}
			if req.Response != nil {
				c.updateCookies(req.Response)
			}
			req.Header.Set("Cookie", c.cookieHeader())
			return nil
		},
	}
	return c
}

// CSRF returns the last-scraped csrf_test_name token.
func (c *Client) CSRF() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.csrf
}

func (c *Client) cookieHeader() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	keys := make([]string, 0, len(c.jar))
	for k := range c.jar {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+c.jar[k])
	}
	return strings.Join(parts, "; ")
}

func (c *Client) url(path string) string {
	return reboksBaseURL() + path
}

func (c *Client) extractCSRF(html string) {
	m := csrfRe.FindStringSubmatch(html)
	if m != nil {
		c.mu.Lock()
		c.csrf = m[1]
		c.mu.Unlock()
	}
}

// doGet issues a GET request, merges Set-Cookie, and returns the response.
func (c *Client) doGet(rawurl string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, rawurl, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cookie", c.cookieHeader())
	res, err := c.httpc.Do(req)
	if err != nil {
		return nil, err
	}
	c.updateCookies(res)
	return res, nil
}

// Get fetches path (following redirects) and reports res.ok (2xx). Matches
// client.ts get + addToCart's res.ok check.
func (c *Client) Get(path string) (bool, error) {
	res, err := c.doGet(c.url(path))
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, res.Body)
	return res.StatusCode >= 200 && res.StatusCode < 300, nil
}

// WarmConnections fires n concurrent GETs to path to pre-establish TLS
// connections in the transport pool, so a following burst reuses warm sockets
// instead of handshaking. Best-effort: per-request errors are ignored. Blocks
// until all n complete — callers that must not block should invoke it in a
// goroutine.
func (c *Client) WarmConnections(path string, n int) {
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = c.Get(path)
		}()
	}
	wg.Wait()
}

// GetHTML fetches path, returns the body, and re-scrapes csrf_test_name.
func (c *Client) GetHTML(path string) (string, error) {
	res, err := c.doGet(c.url(path))
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return "", err
	}
	html := string(body)
	c.extractCSRF(html)
	return html, nil
}

// GetJSON fetches path and decodes the JSON body into out.
// GetJSON fetches a JSON endpoint into out. During a long catalog walk REBOKS
// can serve an HTML rate-limit/interstitial page instead of JSON; rather than
// hard-failing the whole scrape, back off and retry on a non-JSON body.
func (c *Client) GetJSON(path string, out any) error {
	const attempts = 4
	var lastErr error
	for i := 0; i < attempts; i++ {
		if i > 0 && ajaxRetryBase > 0 {
			time.Sleep(ajaxRetryBase * time.Duration(int64(1)<<uint(i))) // 2,4,8 × base
		}
		res, err := c.doGet(c.url(path))
		if err != nil {
			lastErr = err
			continue
		}
		body, rerr := io.ReadAll(res.Body)
		res.Body.Close()
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if uerr := json.Unmarshal(body, out); uerr != nil {
			lastErr = fmt.Errorf("non-JSON response from %s (%d bytes, likely rate-limited): %s",
				path, len(body), jsonSnippet(body))
			continue
		}
		return nil
	}
	return lastErr
}

func jsonSnippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 100 {
		s = s[:100]
	}
	return s
}

// post sends an x-www-form-urlencoded body and returns the response + body bytes.
func (c *Client) post(path string, form url.Values) (*http.Response, []byte, error) {
	req, err := http.NewRequest(http.MethodPost, c.url(path), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Cookie", c.cookieHeader())
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.httpc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	c.updateCookies(res)
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	return res, body, err
}

// PostHTML POSTs form, returns the body, and re-scrapes csrf_test_name.
func (c *Client) PostHTML(path string, form url.Values) (string, error) {
	_, body, err := c.post(path, form)
	if err != nil {
		return "", err
	}
	html := string(body)
	c.extractCSRF(html)
	return html, nil
}

// PostFollowRedirect POSTs form then manually follows up to 5 redirect hops as
// GET, returning the final URL. Matches client.ts postFollowRedirect.
func (c *Client) PostFollowRedirect(path string, form url.Values) (string, error) {
	noRedir := &http.Client{
		Transport: c.httpc.Transport,
		Timeout:   httpTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequest(http.MethodPost, c.url(path), strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Cookie", c.cookieHeader())
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := noRedir.Do(req)
	if err != nil {
		return "", err
	}
	c.updateCookies(res)
	current := res.Request.URL
	// 307/308 technically preserve the POST, but this loop exists to discover
	// the post-checkout landing URL; following them as GET matches how the
	// original client observed the success page.
	isRedirect := func(code int) bool {
		return code == 301 || code == 302 || code == 303 || code == 307 || code == 308
	}
	for redirects := 0; isRedirect(res.StatusCode) && redirects < 5; redirects++ {
		loc := res.Header.Get("Location")
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if loc == "" {
			break
		}
		next, err := current.Parse(loc)
		if err != nil {
			return "", err
		}
		greq, err := http.NewRequest(http.MethodGet, next.String(), nil)
		if err != nil {
			return "", err
		}
		greq.Header.Set("Cookie", c.cookieHeader())
		res, err = noRedir.Do(greq)
		if err != nil {
			return "", err
		}
		c.updateCookies(res)
		current = next
	}
	final := current.String()
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	return final, nil
}

// GetFullURL fetches an absolute URL with the cookie header (captcha image).
func (c *Client) GetFullURL(rawurl string) ([]byte, error) {
	res, err := c.doGet(rawurl)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return io.ReadAll(res.Body)
}

// updateCookies merges Set-Cookie headers into the jar (name=value, first
// segment). A deletion (empty value or Max-Age=0) removes the cookie: keeping
// a server-invalidated session cookie would send a dead token on every
// subsequent request.
func (c *Client) updateCookies(res *http.Response) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, sc := range res.Header["Set-Cookie"] {
		segs := strings.Split(sc, ";")
		first := segs[0]
		eq := strings.Index(first, "=")
		if eq <= 0 {
			continue
		}
		name := strings.TrimSpace(first[:eq])
		value := strings.TrimSpace(first[eq+1:])
		expired := value == ""
		for _, attr := range segs[1:] {
			if strings.EqualFold(strings.TrimSpace(attr), "Max-Age=0") {
				expired = true
			}
		}
		if expired {
			delete(c.jar, name)
			continue
		}
		c.jar[name] = value
	}
}
