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

const addRetries = 3

// captchaSubmitCap bounds the captcha solve→submit loop. Default 4 (the
// Telegram-only path, unchanged). SetCaptchaSubmitCap raises it when OCR is
// enabled so the OCR retries + human fallback fit; the solver owns the real
// give-up decision, this is only a safety bound. Set once before firing — Run
// is single-threaded at the point it would be set, so no concurrent writers.
var captchaSubmitCap = 4

// SetCaptchaSubmitCap overrides the captcha submit-loop bound. n <= 0 is ignored.
func SetCaptchaSubmitCap(n int) {
	if n > 0 {
		captchaSubmitCap = n
	}
}

// lastSearchHTML holds the most recent search/captcha page HTML so the captcha
// solver's fetchImage closure can resolve the per-challenge image URL from the
// live page (the image is never a static path). htmlMu guards the read/write.
//
// SAFETY INVARIANT (single-tenant captcha solving): Captcha must be solved
// during the solo prime (single-tenant) before any concurrent fireGroup calls;
// concurrent burst relies on the cached solved code, not on lastSearchHTML.
// The live-fire (Task 8) solves the captcha during a SOLO prime search run
// sequentially BEFORE the concurrent burst, and the single-flight solver then
// returns the cached code without re-reading lastSearchHTML — so the burst
// never races on this global for a fresh challenge. htmlMu still guards every
// access so the value is never read/written under a torn write.
var (
	lastSearchHTML string
	htmlMu         sync.Mutex
)

// setLastSearchHTML records the latest search/captcha page. Safe to call from
// the solo prime (see SAFETY INVARIANT above); the concurrent burst does not
// rely on the value it writes because the captcha code is already cached.
func setLastSearchHTML(h string) {
	htmlMu.Lock()
	lastSearchHTML = h
	htmlMu.Unlock()
}

// LastSearchHTML returns the most recent search/captcha page HTML, for the
// captcha solver's fetchImage closure (bound in cmd/reboks). It is only read
// for a live captcha challenge, which by the SAFETY INVARIANT above happens
// during the single-tenant solo prime — never concurrently across the burst.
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
	for attempt := 1; attempt <= captchaSubmitCap && reboks.IsCaptchaPage(html); attempt++ {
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
		return nil, "", fmt.Errorf("captcha still present after %d retries", captchaSubmitCap)
	}
	s, tok := reboks.ParseSearchResults(html)
	return s, tok, nil
}

type reboksSlot = slot // model.Slot alias from rows.go

// fireGroup searches one (booking,date), filters in-window rows, builds the
// add-to-cart `result` token, and (unless dryRun) AddToCart with 3x backoff.
// In dry-run it returns after the read-only search: NO AddToCart. Returns
// `found` (slots the search returned), `matched` (those hitting the wanted
// hours), and whether a non-empty add succeeded — for per-group diagnostics.
func fireGroup(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL, fallbackParams string, wanted map[int]bool, dryRun bool) (found, matched int, added bool, err error) {
	slots, serverParams, err := searchWithCaptcha(ctx, sr, solver, searchURL)
	if err != nil {
		return 0, 0, false, err
	}
	found = len(slots)
	inWin := inWindowRows(slots, wanted)
	matched = len(inWin)
	if matched == 0 {
		return found, 0, false, nil
	}
	result := buildResultToken(inWin)
	if result == "" {
		return found, matched, false, nil
	}
	if dryRun {
		// --dry-run contract: read-only search done; do not mutate cart.
		return found, matched, false, nil
	}
	params := serverParams
	if params == "" {
		params = fallbackParams
	}
	var lastErr error
	for attempt := 1; attempt <= addRetries; attempt++ {
		ok, aerr := sr.AddToCart(result, params)
		if aerr == nil && ok {
			return found, matched, true, nil
		}
		lastErr = aerr
		if attempt < addRetries {
			select {
			case <-ctx.Done():
				return found, matched, false, ctx.Err()
			case <-time.After(time.Duration(1<<(attempt-1)) * time.Second):
			}
		}
	}
	if lastErr != nil {
		return found, matched, false, lastErr
	}
	return found, matched, false, nil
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
