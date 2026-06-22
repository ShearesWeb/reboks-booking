// /Users/bytedance/shearesweb/reboks-booking/internal/reboks/client.go
package reboks

import (
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
)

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

// NewClient seeds the cookie jar from the given name->value map (typically the
// chromedp SAML cookies for reboks.nus.edu.sg).
func NewClient(cookies map[string]string) *Client {
	jar := make(map[string]string, len(cookies))
	for k, v := range cookies {
		jar[k] = v
	}
	return &Client{httpc: &http.Client{}, jar: jar}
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

// updateCookies merges Set-Cookie headers into the jar (name=value, first segment).
func (c *Client) updateCookies(res *http.Response) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, sc := range res.Header["Set-Cookie"] {
		first := strings.SplitN(sc, ";", 2)[0]
		eq := strings.Index(first, "=")
		if eq > 0 {
			name := strings.TrimSpace(first[:eq])
			value := strings.TrimSpace(first[eq+1:])
			c.jar[name] = value
		}
	}
}
