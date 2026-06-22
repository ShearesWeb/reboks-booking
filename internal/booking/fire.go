package booking

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/notify"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

const (
	captchaRetries = 4
	addRetries     = 3
)

// lastSearchHTML holds the most recent search/captcha page HTML so the captcha
// solver's fetchImage closure can resolve the per-challenge image URL from the
// live page (the image is never a static path). htmlMu guards it.
var (
	lastSearchHTML string
	htmlMu         sync.Mutex
)

func setLastSearchHTML(h string) {
	htmlMu.Lock()
	lastSearchHTML = h
	htmlMu.Unlock()
}

// LastSearchHTML returns the most recent search/captcha page HTML, for the
// captcha solver's fetchImage closure (bound in cmd/reboks).
func LastSearchHTML() string {
	htmlMu.Lock()
	h := lastSearchHTML
	htmlMu.Unlock()
	return h
}

// searchWithCaptcha GETs searchURL; on a captcha page it solves via the shared
// solver and POSTs the resubmit (captcha resubmit is POST, per the INVARIANT),
// re-arming the solver on a still-captcha page. Returns parsed slots + the
// page's add-to-cart params token.
func searchWithCaptcha(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL string) (slots []reboksSlot, paramsToken string, err error) {
	html, err := sr.GetHTML(searchURL)
	if err != nil {
		return nil, "", err
	}
	setLastSearchHTML(html) // share the live page HTML with the captcha fetchImage closure
	for attempt := 1; attempt <= captchaRetries && reboks.IsCaptchaPage(html); attempt++ {
		code, serr := solver.Solve(ctx)
		if serr != nil {
			return nil, "", fmt.Errorf("captcha solve: %w", serr)
		}
		// CSRF rotates on the captcha page; scrape it fresh from the current page
		// HTML and include it in the resubmit POST body (INVARIANT).
		freshCSRF := reboks.ExtractCaptchaFormCSRF(html)
		form := url.Values{}
		form.Set("csrf_test_name", freshCSRF)
		form.Set("captcha_response", code)
		html, err = sr.PostHTML(searchURL, form)
		if err != nil {
			return nil, "", err
		}
		setLastSearchHTML(html) // refresh shared HTML so the next challenge re-fetches its image
		if reboks.IsCaptchaPage(html) {
			solver.Invalidate(code)
		} else {
			solver.Confirm(code)
		}
	}
	if reboks.IsCaptchaPage(html) {
		return nil, "", fmt.Errorf("captcha still present after %d retries", captchaRetries)
	}
	s, tok := reboks.ParseSearchResults(html)
	return s, tok, nil
}

type reboksSlot = slot // model.Slot alias from rows.go

// fireGroup searches one (booking,date), filters in-window rows, builds the
// add-to-cart `result` token, and (unless dryRun) AddToCart with 3x backoff.
// In dry-run it returns after the read-only search: NO AddToCart. Returns
// whether a non-empty add succeeded.
func fireGroup(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL, fallbackParams string, wanted map[int]bool, dryRun bool) (bool, error) {
	slots, serverParams, err := searchWithCaptcha(ctx, sr, solver, searchURL)
	if err != nil {
		return false, err
	}
	inWin := inWindowRows(slots, wanted)
	if len(inWin) == 0 {
		return false, nil
	}
	result := buildResultToken(inWin)
	if result == "" {
		return false, nil
	}
	if dryRun {
		// --dry-run contract: read-only search done; do not mutate cart.
		return false, nil
	}
	params := serverParams
	if params == "" {
		params = fallbackParams
	}
	var lastErr error
	for attempt := 1; attempt <= addRetries; attempt++ {
		ok, aerr := sr.AddToCart(result, params)
		if aerr == nil && ok {
			return true, nil
		}
		lastErr = aerr
		if attempt < addRetries {
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(time.Duration(1<<(attempt-1)) * time.Second):
			}
		}
	}
	if lastErr != nil {
		return false, lastErr
	}
	return false, nil
}

// buildResultToken joins the in-window slot RowNums into the pipe-delimited
// `result` field the add-to-cart URL expects (e.g. "1|2").
func buildResultToken(slots []reboksSlot) string {
	parts := make([]string, 0, len(slots))
	for _, s := range slots {
		parts = append(parts, strconv.Itoa(s.RowNum))
	}
	return strings.Join(parts, "|")
}
