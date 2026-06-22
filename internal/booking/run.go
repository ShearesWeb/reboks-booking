package booking

import (
	"context"
	"net/url"
	"sync"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// searcher is the subset of *reboks.Client the fire path uses. Splitting it out
// lets tests inject a fake that records every mutating call, so the --dry-run
// contract (no ClearCart, no Checkout, no AddToCart) is asserted directly.
type searcher interface {
	GetHTML(path string) (string, error)
	PostHTML(path string, form url.Values) (string, error)
	GetFullURL(rawurl string) ([]byte, error)
	AddToCart(resultRows, params string) (bool, error)
	GetCart() ([]model.CartItem, error)
	ClearCart() (int, error)
	Checkout(remark string) (success bool, err error)
}

// startKeepalive GETs /home every intervalSeconds while waiting for fire time,
// keeping the CodeIgniter session warm. Returns a stop func; the goroutine also
// exits on ctx cancel. An interval < 1s is floored to 50ms (test mode).
func startKeepalive(ctx context.Context, c *reboks.Client, intervalSeconds int) func() {
	d := time.Duration(intervalSeconds) * time.Second
	if d < time.Second {
		d = 50 * time.Millisecond
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(d)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-t.C:
				_, _ = c.Get("/home")
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() { close(done) })
	}
}
