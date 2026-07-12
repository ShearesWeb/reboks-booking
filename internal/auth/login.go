package auth

import (
	"context"
	"os"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

// Login drives the ADFS/SAML flow with headless Chrome and returns the
// reboks.nus.edu.sg cookies as a name->value map. Reproduces the saml.ts
// selector/URL-wait contract: click the NUS Student anchor (XPath, since
// chromedp has no :has-text), wait for the ADFS host, fill UserName/Password,
// submit, wait for /home, then export cookies.
func Login(ctx context.Context, baseURL, username, password string) (map[string]string, error) {
	// Hard deadline on the whole SAML dance: wrong credentials or a changed
	// ADFS page otherwise hang the wait-loops forever, and the scheduled run
	// dies at the container cap with no Telegram alert. 3 minutes is ample for
	// the redirect chain and leaves the cron lead time intact.
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	// Build the exec allocator explicitly: Chrome runs as root inside the
	// container (Fargate/CI), which requires --no-sandbox, and CHROME_BIN points
	// at the installed chromium. chromedp's default allocator does neither.
	allocOpts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.NoSandbox)
	if p := os.Getenv("CHROME_BIN"); p != "" {
		allocOpts = append(allocOpts, chromedp.ExecPath(p))
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, allocOpts...)
	defer cancelAlloc()
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	defer cancelBrowser()

	cookies := map[string]string{}
	err := chromedp.Run(browserCtx,
		chromedp.Navigate(baseURL),
		chromedp.WaitVisible(`//a[contains(text(),"Sign in as NUS Student")]`, chromedp.BySearch),
		chromedp.Click(`//a[contains(text(),"Sign in as NUS Student")]`, chromedp.BySearch),
		waitURLContains("vafs.u.nus.edu"),
		chromedp.WaitVisible(`input[name="UserName"]`, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="UserName"]`, username, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="Password"]`, password, chromedp.ByQuery),
		chromedp.Click(`#submitButton`, chromedp.ByQuery),
		waitURLContains("/home"),
		chromedp.ActionFunc(func(ctx context.Context) error {
			cs, err := network.GetCookies().Do(ctx)
			if err != nil {
				return err
			}
			for _, c := range cs {
				cookies[c.Name] = c.Value
			}
			return nil
		}),
	)
	if err != nil {
		return nil, err
	}
	return cookies, nil
}

// waitURLContains polls the current location until it contains sub.
func waitURLContains(sub string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			var loc string
			if err := chromedp.Location(&loc).Do(ctx); err == nil {
				if containsURL(loc, sub) {
					return nil
				}
			}
			// Cancel-aware poll interval: avoids busy-spinning a CPU core
			// during the seconds-long cross-origin ADFS redirect waits,
			// while still failing fast on context cancellation.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	})
}

func containsURL(loc, sub string) bool {
	for i := 0; i+len(sub) <= len(loc); i++ {
		if loc[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
