package booking

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/notify"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// captchaSubmitCap bounds the captcha solve→submit loop. Default 4 (the
// Telegram-only path, unchanged). SetCaptchaSubmitCap raises it when OCR is
// enabled so the OCR retries + human fallback fit; the solver owns the real
// give-up decision, this is only a safety bound. Set once before firing — Run
// is single-threaded at the point it would be set, so no concurrent writers.
var captchaSubmitCap = 4

// maxCaptchaReloads bounds how many times one search reloads its page because
// REBOKS kept serving a picture every reader already failed on. Separate from
// captchaSubmitCap, which is sized for real answers (OCR budget + human tries).
const maxCaptchaReloads = 3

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
// SAFETY INVARIANT (single-tenant captcha solving) — HOLDS ONLY WHILE THE
// SESSION STAYS CAPTCHA-CLEAR THROUGH THE BURST: captcha must be solved
// during the solo prime (single-tenant) before any concurrent fireGroup
// calls; the concurrent burst then relies on the cached solved code, not on
// lastSearchHTML. The live-fire (Task 8) solves the captcha during a SOLO
// prime search run sequentially BEFORE the concurrent burst, and the
// single-flight solver returns the cached code without re-reading
// lastSearchHTML — so the burst does not race on this global AS LONG AS no
// captcha re-arms mid-burst. If REBOKS re-arms a fresh captcha while the
// burst is in flight, this breaks down: every concurrent fireGroup goroutine
// would read/write lastSearchHTML for a DIFFERENT challenge image, and the
// shared single-flight solver could solve against the wrong page. htmlMu
// only guards against a torn read/write — it does NOT prevent this
// cross-goroutine clobber. This is an UNRESOLVED RISK, left pending the
// Task 5 captcha spike (fire captcha: session-global vs per-request scoping)
// rather than fixed here.
var (
	lastSearchHTML string
	htmlMu         sync.Mutex
)

// setLastSearchHTML records the latest search/captcha page. Safe to call
// from the solo prime (see SAFETY INVARIANT above); the concurrent burst
// does not rely on the value it writes because the captcha code is already
// cached — PROVIDED no captcha re-arms mid-burst (see the invariant's
// unresolved-risk note above).
func setLastSearchHTML(h string) {
	htmlMu.Lock()
	lastSearchHTML = h
	htmlMu.Unlock()
}

// LastSearchHTML returns the most recent search/captcha page HTML, for the
// captcha solver's fetchImage closure (bound in cmd/reboks). It is only read
// for a live captcha challenge, which by the SAFETY INVARIANT above is
// expected during the single-tenant solo prime, not concurrently across the
// burst — unless REBOKS re-arms a captcha mid-burst, in which case see that
// invariant's unresolved-risk note.
func LastSearchHTML() string {
	htmlMu.Lock()
	h := lastSearchHTML
	htmlMu.Unlock()
	return h
}

// searchSem caps concurrent REBOKS searches. The fire's unbounded burst
// snowballs the server's rate limit (search latency climbs 300ms -> 6s), so
// every searchWithCaptcha acquires a slot before hitting the server: prime,
// concurrent burst, and retry workers all share this one global cap. Sized from
// REBOKS_MAX_CONCURRENT_SEARCHES at package init; a test may replace it to
// exercise a specific size.
var searchSem = make(chan struct{}, maxConcurrentSearches())

// maxConcurrentSearches reads REBOKS_MAX_CONCURRENT_SEARCHES (default 6 — the
// proven-fast zone). Empty / non-numeric / <=0 falls back to 6. Tunable via env
// + redeploy; no code change to adjust N.
func maxConcurrentSearches() int {
	if v := os.Getenv("REBOKS_MAX_CONCURRENT_SEARCHES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return 6
}

// fireWarmCount is how many connections to pre-warm at fire (REBOKS_FIRE_WARM_COUNT).
// Default is the search cap, so the first full concurrent wave rides warm sockets;
// an explicit 0 disables warming; empty/invalid/negative -> default. Env-tunable so
// warming can be A/B'd live (set 0 one run, default the next).
func fireWarmCount() int {
	if v := os.Getenv("REBOKS_FIRE_WARM_COUNT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return maxConcurrentSearches()
}

// secondPassBackoff is how long AFTER fire the second-pass re-search waits before
// re-attempting the shots the first wave missed. The target date's window opens at
// fire, but the server finishes publishing some slots (the tennis 7-9pm evenings)
// ~10s later — the first wave searches them in the first few seconds and gets 0, so
// a re-search past the flip catches them. It's a FLOOR from fire time: if the first
// checkout already ran past it, the second pass fires immediately with no extra wait.
// Env-tunable (REBOKS_SECOND_PASS_BACKOFF_SECONDS) so we tighten it to the observed
// flip; default 15s (flip observed ~10s after fire). 0 disables the floor;
// empty/invalid/negative -> default.
func secondPassBackoff() time.Duration {
	if v := os.Getenv("REBOKS_SECOND_PASS_BACKOFF_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return time.Duration(n) * time.Second
		}
	}
	return 15 * time.Second
}

// searchesInFlight counts concurrent searchWithCaptcha calls, so a captcha can
// be attributed to the single-tenant prime (count 1) vs the concurrent burst
// (count > 1). Step-1 measurement for the mid-burst captcha race; see the
// captcha-phase log in searchWithCaptcha.
var searchesInFlight int32

// searchesPeak is the high-water mark of searchesInFlight — the most concurrent
// searches a fire actually reached. Read + reset per fire (takeSearchesPeak) and
// logged against the cap in the run summary, so a live run reveals whether the
// concurrency cap is binding (peak == cap) or has headroom (peak < cap).
var searchesPeak int32

// updateSearchesPeak raises the concurrency high-water mark to n when n exceeds
// it (lock-free CAS; safe under the concurrent burst).
func updateSearchesPeak(n int32) {
	for {
		p := atomic.LoadInt32(&searchesPeak)
		if n <= p {
			return
		}
		if atomic.CompareAndSwapInt32(&searchesPeak, p, n) {
			return
		}
	}
}

// takeSearchesPeak returns the peak concurrency since the last call and resets it
// to 0 for the next fire.
func takeSearchesPeak() int32 { return atomic.SwapInt32(&searchesPeak, 0) }

// searchConcurrencyCap is the active REBOKS_MAX_CONCURRENT_SEARCHES cap, reported
// alongside the peak so the two are read together.
func searchConcurrencyCap() int { return cap(searchSem) }

// searchWithCaptchaPage GETs searchURL; on a captcha page it solves via the shared
// solver and POSTs the resubmit (captcha resubmit is POST, per the INVARIANT),
// re-arming the solver on a still-captcha page. Returns parsed slots + the
// page's add-to-cart params token.
func searchWithCaptchaPage(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL string) (slots []reboksSlot, paramsToken string, broken bool, err error) {
	// Global concurrency cap: acquire a slot before hitting REBOKS so the burst
	// never outruns the server's rate limit (an unbounded blast snowballs latency
	// 300ms -> 6s). ctx-aware so a cancelled run doesn't block on a full semaphore;
	// the release defer only registers on the acquire path.
	select {
	case searchSem <- struct{}{}:
		defer func() { <-searchSem }()
	case <-ctx.Done():
		return nil, "", false, ctx.Err()
	}
	updateSearchesPeak(atomic.AddInt32(&searchesInFlight, 1))
	defer atomic.AddInt32(&searchesInFlight, -1)
	tGet := time.Now()
	html, err := sr.GetHTML(searchURL)
	getMs := time.Since(tGet).Milliseconds()
	if err != nil {
		return nil, "", false, err
	}
	// Share the live page HTML with the captcha fetchImage closure — but never
	// from a cancelled caller (a pre-warm keepalive tick straddling fire time
	// must not clobber the hot path's challenge page).
	if ctx.Err() == nil {
		setLastSearchHTML(html)
	}
	// STEP-1 captcha measurement (see SAFETY INVARIANT above): a captcha solved
	// while only THIS search is in flight is single-tenant (the solo prime — the
	// safe, expected case). A captcha seen while >1 search is concurrent means
	// REBOKS re-armed a challenge mid-burst — the exact race the invariant warns
	// about. This line lets the next live run reveal which world we are in: grep
	// for "RACE RISK" — its absence across runs confirms the burst stays clear.
	if reboks.IsCaptchaPage(html) {
		if cur := atomic.LoadInt32(&searchesInFlight); cur > 1 {
			log.Printf("captcha-phase: RACE RISK — captcha while %d searches concurrent (mid-burst re-arm) %s", cur, searchURL)
		} else {
			log.Printf("captcha-phase: single-tenant captcha (in-flight=1, prime/safe) %s", searchURL)
		}
	}
	tSolve := time.Now()
	reloads := 0
	for submits := 0; submits < captchaSubmitCap && reboks.IsCaptchaPage(html); {
		if cerr := ctx.Err(); cerr != nil {
			return nil, "", false, cerr
		}
		code, serr := solver.Solve(ctx)
		if errors.Is(serr, notify.ErrSameImage) {
			// REBOKS kept serving a picture every reader has already failed on;
			// re-reading it cannot help. Reload the search page for a new
			// challenge. Reloads have their own bound (maxCaptchaReloads) so they
			// never eat the submissions captchaSubmitCap was sized for.
			if reloads >= maxCaptchaReloads {
				return nil, "", false, fmt.Errorf("captcha: picture still repeated after %d reloads", maxCaptchaReloads)
			}
			reloads++
			log.Printf("captcha: same picture after every reader failed — reloading the search page for a new challenge (%d/%d)", reloads, maxCaptchaReloads)
			if html, err = sr.GetHTML(searchURL); err != nil {
				return nil, "", false, err
			}
			if ctx.Err() == nil {
				setLastSearchHTML(html)
			}
			continue
		}
		if serr != nil {
			return nil, "", false, fmt.Errorf("captcha solve: %w", serr)
		}
		// CSRF rotates on the captcha page; scrape it fresh from the current page
		// HTML and include it in the resubmit POST body (INVARIANT).
		freshCSRF := reboks.ExtractCaptchaFormCSRF(html)
		form := url.Values{}
		form.Set("csrf_test_name", freshCSRF)
		form.Set("captcha_response", code)
		html, err = sr.PostHTML(searchURL, form)
		submits++
		if err != nil {
			return nil, "", false, err
		}
		if ctx.Err() == nil {
			setLastSearchHTML(html) // refresh shared HTML so the next challenge re-fetches its image
		}
		if reboks.IsCaptchaPage(html) {
			solver.Invalidate(code)
		} else {
			solver.Confirm(code)
		}
	}
	solveMs := time.Since(tSolve).Milliseconds()
	if reboks.IsCaptchaPage(html) {
		return nil, "", false, fmt.Errorf("captcha still present after %d retries", captchaSubmitCap)
	}
	// TIMING: get = server search-response latency (the throttle signal); solve =
	// captcha fetch+OCR+submit (0 when no captcha). Per-search so the next run
	// shows whether the burst is server-throttled (get high) or dispatch-bound.
	log.Printf("  search-timing: get=%dms solve=%dms inflight=%d %s", getMs, solveMs, atomic.LoadInt32(&searchesInFlight), searchURL)
	s, tok := reboks.ParseSearchResults(html)
	// No rows AND no #params: distinguish a genuine no-availability result (still a
	// valid booking page — normal for courts that don't offer this activity
	// directly, e.g. tennis 1-3 / squash 4) from an actual interstitial / markup
	// change (login, error, an empty "" body). Only the latter is "broken".
	broken = len(s) == 0 && tok == "" && !reboks.IsGroupBookingPage(html)
	if broken {
		log.Printf("  search %s: no rows, no #params, and not a booking page — possible interstitial or markup change", searchURL)
	}
	return s, tok, broken, nil
}

// searchWithCaptcha is searchWithCaptchaPage for callers that do not care
// whether the page was broken (the per-court path treats it as no rows).
func searchWithCaptcha(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL string) (slots []reboksSlot, paramsToken string, err error) {
	s, tok, _, err := searchWithCaptchaPage(ctx, sr, solver, searchURL)
	return s, tok, err
}

type reboksSlot = slot // model.Slot alias from rows.go

// fireGroup searches one (booking,date), filters in-window rows, builds the
// add-to-cart `result` token, and (unless dryRun) issues ONE AddToCart. In
// dry-run it returns after the read-only search: NO AddToCart. It never retries
// — retry policy lives in the retryQueue so a failing shot cannot stall a
// firing wave. Returns the set of start hours actually added to the cart (nil
// in dry-run or when nothing was available), so the caller can re-queue the
// still-missing hours of a partially-filled shot.
func fireGroup(ctx context.Context, sr searcher, solver notify.CaptchaSolver, searchURL, fallbackParams string, wanted map[int]bool, dryRun bool) (map[int]bool, error) {
	slots, serverParams, err := searchWithCaptcha(ctx, sr, solver, searchURL)
	if err != nil {
		return nil, err
	}
	inWin := inWindowRows(slots, wanted)
	result := buildResultToken(inWin)
	params := serverParams
	if params == "" {
		params = fallbackParams
	}
	// DEBUG (handball-7am incident): log the parse shape + what we'd post for
	// EVERY search — even when nothing is in-window. The block-book search can
	// ignore the single-date filter and return the whole booking window (params
	// spans ~62 days) with 7am/8am "after hours" rows interleaved among 9pm/10pm;
	// a booked-out date still reveals the date span (M dates) that drives the
	// RowNum→server misalignment. Logged in dry-run too (read-only), so
	// `book --dry-run` reproduces the diagnostic without booking. Pairs with
	// finalize's pre-checkout cart dump.
	logFireDiag(searchURL, slots, inWin, result, params)
	if len(inWin) == 0 {
		// The empty-vs-interstitial warning now lives in searchWithCaptcha (it has
		// the page HTML); a genuine no-availability search is normal here.
		return nil, nil
	}
	if result == "" {
		return nil, nil
	}
	if dryRun {
		// --dry-run contract: read-only search done; do not mutate cart.
		return nil, nil
	}
	ok, err := sr.AddToCart(result, params)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("add to cart: non-OK response")
	}
	added := make(map[int]bool, len(inWin))
	for _, s := range inWin {
		if h, onHour, herr := hourOf(s.TimeFrom); herr == nil && onHour {
			added[h] = true
		}
	}
	return added, nil
}

// logFireDiag records, for one add-to-cart, what the search returned vs what we
// post: the parsed row count and how many distinct DATES it spans (a value > 1
// means the server ignored our single-date filter, so posted row numbers resolve
// against a wider set than we parsed), each in-window row we selected
// (No/subvenue/date/time), and the exact result+params tokens sent. Counterpart
// to finalize's pre-checkout cart dump for tracing mis-mapped cart items.
func logFireDiag(searchURL string, parsed, selected []reboksSlot, result, params string) {
	dates := make(map[string]struct{}, len(parsed))
	for _, s := range parsed {
		dates[s.Date] = struct{}{}
	}
	log.Printf("  fire-diag [%s]: parsed %d row(s) across %d date(s); posting %d in-window row(s) result=%q params=%q",
		searchTag(searchURL), len(parsed), len(dates), len(selected), result, params)
	for _, s := range selected {
		log.Printf("    post No=%d %q %s %s-%s", s.RowNum, s.SubVenue, s.Date, s.TimeFrom, s.TimeTo)
	}
	// When nothing landed in-window but the search DID return rows, dump the
	// hours it offered. A group that is persistently zero-in-window — the tennis
	// courts at 19:00 across a whole month — reveals here WHY: either the wanted
	// hour is absent from the offered set entirely (not bookable at 7pm, the list
	// ends mid-afternoon), or it is present-but-taken (the list holds the evening
	// hours on either side but skips exactly 19:00). Counterpart to the posting-0
	// line: "what WAS available when none of it was what we wanted".
	if len(selected) == 0 && len(parsed) > 0 {
		log.Printf("    available (none in-window): %s", formatAvailableTimes(parsed))
	}
}

// fireDiagMaxTimes caps how many distinct slot times one zero-in-window
// fire-diag line prints, so a block-book search that ignores the single-date
// filter and returns the whole ~62-day window can't flood the log. Tennis (≈9
// rows on 1 date) sits far under this.
const fireDiagMaxTimes = 30

// formatAvailableTimes renders the distinct (date, time) slots a search
// returned as one compact, sorted, capped string — the evidence for WHY a group
// posted 0 in-window. Deduped because a block-book search can repeat a slot
// across its pages; sorted so the output is stable and scannable (ISO dates
// order naturally); capped with a "+N more" suffix so a wide date span stays a
// single line.
func formatAvailableTimes(parsed []reboksSlot) string {
	seen := make(map[string]struct{}, len(parsed))
	times := make([]string, 0, len(parsed))
	for _, s := range parsed {
		entry := fmt.Sprintf("%s %s-%s", s.Date, s.TimeFrom, s.TimeTo)
		if _, dup := seen[entry]; dup {
			continue
		}
		seen[entry] = struct{}{}
		times = append(times, entry)
	}
	sort.Strings(times)
	suffix := ""
	if len(times) > fireDiagMaxTimes {
		suffix = fmt.Sprintf(" (+%d more)", len(times)-fireDiagMaxTimes)
		times = times[:fireDiagMaxTimes]
	}
	return strings.Join(times, ", ") + suffix
}

// searchTag extracts a compact activity/venue/subvenue identifier from a search
// URL so each fire-diag line names its group even when the search returned zero
// rows (nothing to read a sub-venue name from).
func searchTag(searchURL string) string {
	u, err := url.Parse(searchURL)
	if err != nil {
		return searchURL
	}
	q := u.Query()
	return fmt.Sprintf("act=%s ven=%s sub=%s", q.Get("group_activity_filter"), q.Get("group_venue_filter"), q.Get("group_subvenue_filter"))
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
