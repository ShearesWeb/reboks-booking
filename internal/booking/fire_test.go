package booking

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/notify"
)

// fakeSearcher records mutating calls; GetHTML returns a canned search page.
type fakeSearcher struct {
	searchHTML string
	addCalls   int32
	cartCalls  int32
	clearCalls int32
	checkoutN  int32
}

func (f *fakeSearcher) GetHTML(path string) (string, error) { return f.searchHTML, nil }
func (f *fakeSearcher) PostHTML(path string, form url.Values) (string, error) {
	return f.searchHTML, nil
}
func (f *fakeSearcher) GetFullURL(rawurl string) ([]byte, error) { return []byte{}, nil }
func (f *fakeSearcher) AddToCart(result, params string) (bool, error) {
	atomic.AddInt32(&f.addCalls, 1)
	return true, nil
}
func (f *fakeSearcher) GetCart() ([]model.CartItem, error) {
	atomic.AddInt32(&f.cartCalls, 1)
	return nil, nil
}
func (f *fakeSearcher) ClearCart() (int, error) {
	atomic.AddInt32(&f.clearCalls, 1)
	return 0, nil
}
func (f *fakeSearcher) PruneCartExcept(keep func(model.CartItem) bool) (int, error) {
	return 0, nil
}
func (f *fakeSearcher) Checkout(remark string) (bool, error) {
	atomic.AddInt32(&f.checkoutN, 1)
	return true, nil
}

// noopSolver satisfies notify.CaptchaSolver; never invoked when no captcha page.
type noopSolver struct{}

func (noopSolver) Solve(ctx context.Context) (string, error) { return "", nil }
func (noopSolver) Invalidate(code string)                    {}
func (noopSolver) Confirm(code string)                       {}

// A search page with one bookable 19:00 row (RowNum 1) and the params hidden field.
const oneRowSearchHTML = `<html><body>
<input type="hidden" id="params" value="732|260|9|2026-08-25|2026-08-25||5|73||"/>
<table><tr><td>1</td><td>Kent Ridge - Stadium</td><td>Stadium Field 1</td><td>Mon, 25 Aug 2026</td><td>7:00 PM</td><td>8:00 PM</td></tr></table>
</body></html>`

func TestFireGroup_dryRunDoesNotAddToCart(t *testing.T) {
	f := &fakeSearcher{searchHTML: oneRowSearchHTML}
	added, err := fireGroup(context.Background(), f, noopSolver{}, "/search?x=1", "fallback", map[int]bool{19: true}, true)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(added) != 0 {
		t.Fatal("dry-run reported booking hours added")
	}
	// SAFETY CONTRACT: dry-run must perform ZERO mutating calls. Assert every
	// mutating method count is 0 so a future refactor that slips a ClearCart or
	// Checkout in before the dry-run guard fails this test.
	if n := atomic.LoadInt32(&f.addCalls); n != 0 {
		t.Fatalf("dry-run called AddToCart %d times, want 0", n)
	}
	if n := atomic.LoadInt32(&f.clearCalls); n != 0 {
		t.Fatalf("dry-run called ClearCart %d times, want 0", n)
	}
	if n := atomic.LoadInt32(&f.checkoutN); n != 0 {
		t.Fatalf("dry-run called Checkout %d times, want 0", n)
	}
}

func TestFireGroup_liveAddsInWindowRow(t *testing.T) {
	f := &fakeSearcher{searchHTML: oneRowSearchHTML}
	added, err := fireGroup(context.Background(), f, noopSolver{}, "/search?x=1", "fallback", map[int]bool{19: true}, false)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !added[19] || len(added) != 1 {
		t.Fatalf("added = %v, want exactly hour 19", added)
	}
	if n := atomic.LoadInt32(&f.addCalls); n != 1 {
		t.Fatalf("AddToCart called %d times, want 1", n)
	}
}

func TestFireGroup_noInWindowRowsSkips(t *testing.T) {
	f := &fakeSearcher{searchHTML: oneRowSearchHTML}
	// wanted hour 9 is not present in the page (only 19:00) -> nothing to add.
	added, err := fireGroup(context.Background(), f, noopSolver{}, "/search?x=1", "fallback", map[int]bool{9: true}, false)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(added) != 0 {
		t.Fatal("reported added hours when no in-window rows")
	}
	if n := atomic.LoadInt32(&f.addCalls); n != 0 {
		t.Fatalf("AddToCart called %d times, want 0", n)
	}
}

// captchaThenResultsSearcher serves a captcha page (carrying a fresh
// csrf_test_name) on GET, captures the resubmit POST form, then returns the
// results page.
type captchaThenResultsSearcher struct {
	captchaHTML string
	resultsHTML string
	lastForm    url.Values
}

func (s *captchaThenResultsSearcher) GetHTML(path string) (string, error) { return s.captchaHTML, nil }
func (s *captchaThenResultsSearcher) PostHTML(path string, form url.Values) (string, error) {
	s.lastForm = form
	return s.resultsHTML, nil
}
func (s *captchaThenResultsSearcher) GetFullURL(rawurl string) ([]byte, error)      { return []byte{}, nil }
func (s *captchaThenResultsSearcher) AddToCart(result, params string) (bool, error) { return true, nil }
func (s *captchaThenResultsSearcher) GetCart() ([]model.CartItem, error)            { return nil, nil }
func (s *captchaThenResultsSearcher) ClearCart() (int, error)                       { return 0, nil }
func (s *captchaThenResultsSearcher) PruneCartExcept(func(model.CartItem) bool) (int, error) {
	return 0, nil
}
func (s *captchaThenResultsSearcher) Checkout(remark string) (bool, error) { return true, nil }

// codeSolver returns a fixed captcha code.
type codeSolver struct{ code string }

func (c codeSolver) Solve(ctx context.Context) (string, error) { return c.code, nil }
func (codeSolver) Invalidate(string)                           {}
func (codeSolver) Confirm(string)                              {}

func TestFireGroup_captchaResubmitCarriesFreshCSRF(t *testing.T) {
	s := &captchaThenResultsSearcher{
		captchaHTML: `<html><body>Solving Captcha
<input name="csrf_test_name" value="freshtok123">
<img src="/securimage/captcha_setup?x=1"></body></html>`,
		resultsHTML: oneRowSearchHTML,
	}
	if _, err := fireGroup(context.Background(), s, codeSolver{code: "AB12"}, "/search?x=1", "fallback", map[int]bool{19: true}, false); err != nil {
		t.Fatalf("err: %v", err)
	}
	if got := s.lastForm.Get("csrf_test_name"); got == "" {
		t.Fatal("resubmit POST body missing csrf_test_name")
	} else if got != "freshtok123" {
		t.Fatalf("csrf_test_name = %q, want the fresh token scraped from the captcha page", got)
	}
	if got := s.lastForm.Get("captcha_response"); got != "AB12" {
		t.Fatalf("captcha_response = %q, want AB12", got)
	}
}

func TestMaxConcurrentSearches(t *testing.T) {
	if got := maxConcurrentSearches(); got != 6 {
		t.Fatalf("default = %d, want 6", got)
	}
	t.Setenv("REBOKS_MAX_CONCURRENT_SEARCHES", "3")
	if got := maxConcurrentSearches(); got != 3 {
		t.Fatalf("override = %d, want 3", got)
	}
	for _, bad := range []string{"", "x", "0", "-1"} {
		t.Setenv("REBOKS_MAX_CONCURRENT_SEARCHES", bad)
		if got := maxConcurrentSearches(); got != 6 {
			t.Fatalf("bad %q -> %d, want fallback 6", bad, got)
		}
	}
}

func TestFireWarmCount(t *testing.T) {
	// No env -> the search cap.
	if got := fireWarmCount(); got != maxConcurrentSearches() {
		t.Fatalf("default = %d, want %d (search cap)", got, maxConcurrentSearches())
	}
	t.Setenv("REBOKS_FIRE_WARM_COUNT", "3")
	if got := fireWarmCount(); got != 3 {
		t.Fatalf("override = %d, want 3", got)
	}
	t.Setenv("REBOKS_FIRE_WARM_COUNT", "0")
	if got := fireWarmCount(); got != 0 {
		t.Fatalf("explicit 0 = %d, want 0 (disabled)", got)
	}
	for _, bad := range []string{"x", "-1"} {
		t.Setenv("REBOKS_FIRE_WARM_COUNT", bad)
		if got := fireWarmCount(); got != maxConcurrentSearches() {
			t.Fatalf("bad %q -> %d, want default", bad, got)
		}
	}
}

// blockingSearcher blocks in GetHTML until released, reporting each entry on
// `running`, so a test can observe how many searches run concurrently.
type blockingSearcher struct {
	fakeSearcher
	running chan struct{}
	release chan struct{}
}

func (b *blockingSearcher) GetHTML(path string) (string, error) {
	b.running <- struct{}{}
	<-b.release
	return "", nil
}

func TestSearchWithCaptcha_capsConcurrentSearches(t *testing.T) {
	old := searchSem
	searchSem = make(chan struct{}, 2) // cap of 2 for the test
	defer func() { searchSem = old }()

	b := &blockingSearcher{running: make(chan struct{}, 5), release: make(chan struct{})}
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _, _ = searchWithCaptcha(context.Background(), b, noopSolver{}, "/s") }()
	}

	// Exactly 2 acquire the semaphore and enter GetHTML; the other 3 block on the
	// acquire and must NOT enter.
	<-b.running
	<-b.running
	select {
	case <-b.running:
		t.Fatal("a 3rd search entered GetHTML — concurrency cap of 2 exceeded")
	case <-time.After(100 * time.Millisecond):
		// good: the cap held
	}
	close(b.release) // let all five finish
	wg.Wait()
}

// TestUpdateSearchesPeakTracksMaxAndResets verifies the per-fire concurrency
// high-water mark: concurrent updates converge on the true max, and
// takeSearchesPeak returns it and resets to 0 for the next fire.
func TestUpdateSearchesPeakTracksMaxAndResets(t *testing.T) {
	takeSearchesPeak() // clear any state a prior test left behind

	const N = 200
	var wg sync.WaitGroup
	wg.Add(N)
	for i := 0; i < N; i++ {
		n := int32(i%9) + 1 // values 1..9 → the true peak is 9
		go func() { defer wg.Done(); updateSearchesPeak(n) }()
	}
	wg.Wait()

	if got := takeSearchesPeak(); got != 9 {
		t.Fatalf("peak = %d, want 9", got)
	}
	if got := takeSearchesPeak(); got != 0 {
		t.Fatalf("peak after take = %d, want 0 (reset for next fire)", got)
	}
}

// TestFormatAvailableTimes covers the zero-in-window diagnostic: the times a
// search offered are deduped and sorted so the fire log can show WHY a group
// (e.g. tennis at 19:00) posted 0 in-window — what hours it did return.
func TestFormatAvailableTimes(t *testing.T) {
	got := formatAvailableTimes([]reboksSlot{
		{Date: "2026-10-23", TimeFrom: "9:00 AM", TimeTo: "10:00 AM"},
		{Date: "2026-10-23", TimeFrom: "8:00 AM", TimeTo: "9:00 AM"},
		{Date: "2026-10-23", TimeFrom: "9:00 AM", TimeTo: "10:00 AM"}, // duplicate of row 1
	})
	want := "2026-10-23 8:00 AM-9:00 AM, 2026-10-23 9:00 AM-10:00 AM"
	if got != want {
		t.Errorf("dedup/sort:\n got %q\nwant %q", got, want)
	}
}

// TestFormatAvailableTimes_capsWidth verifies a block-book search that returns
// more than the cap collapses to fireDiagMaxTimes entries plus a "+N more"
// suffix, so a ~62-day span stays a single log line.
func TestFormatAvailableTimes_capsWidth(t *testing.T) {
	slots := make([]reboksSlot, 0, fireDiagMaxTimes+5)
	for i := 0; i < fireDiagMaxTimes+5; i++ {
		// Distinct dates so nothing dedups; the date value is irrelevant to
		// formatting (no parsing happens here).
		slots = append(slots, reboksSlot{Date: fmt.Sprintf("2026-11-%02d", i+1), TimeFrom: "7:00 PM", TimeTo: "8:00 PM"})
	}
	got := formatAvailableTimes(slots)
	if !strings.HasSuffix(got, " (+5 more)") {
		t.Errorf("want a \"(+5 more)\" suffix, got %q", got)
	}
	if n := strings.Count(got, "2026-11-"); n != fireDiagMaxTimes {
		t.Errorf("want %d listed entries, got %d in %q", fireDiagMaxTimes, n, got)
	}
}

func TestSecondPassBackoff(t *testing.T) {
	if got := secondPassBackoff(); got != 15*time.Second {
		t.Fatalf("default = %v, want 15s", got)
	}
	t.Setenv("REBOKS_SECOND_PASS_BACKOFF_SECONDS", "8")
	if got := secondPassBackoff(); got != 8*time.Second {
		t.Fatalf("override = %v, want 8s", got)
	}
	t.Setenv("REBOKS_SECOND_PASS_BACKOFF_SECONDS", "0")
	if got := secondPassBackoff(); got != 0 {
		t.Fatalf("explicit 0 = %v, want 0 (floor disabled)", got)
	}
	for _, bad := range []string{"", "x", "-1"} {
		t.Setenv("REBOKS_SECOND_PASS_BACKOFF_SECONDS", bad)
		if got := secondPassBackoff(); got != 15*time.Second {
			t.Fatalf("bad %q -> %v, want default 15s", bad, got)
		}
	}
}

const captchaPageHTML = `<html><form><img src="/securimage/captcha_setup?x=1"><input name="captcha_response"></form></html>`

// reloadSearcher serves a captcha on the first GET, rejects every answer (the
// POST returns the captcha again), and serves results on the next GET.
type reloadSearcher struct {
	fakeSearcher
	gets, posts int
}

func (r *reloadSearcher) GetHTML(path string) (string, error) {
	r.gets++
	if r.gets == 1 {
		return captchaPageHTML, nil
	}
	return oneRowSearchHTML, nil
}

func (r *reloadSearcher) PostHTML(path string, form url.Values) (string, error) {
	r.posts++
	return captchaPageHTML, nil
}

// stuckImageSolver's first answer is wrong; after that every reader has failed
// on the same picture.
type stuckImageSolver struct{ calls int }

func (s *stuckImageSolver) Solve(ctx context.Context) (string, error) {
	s.calls++
	if s.calls == 1 {
		return "WRONG", nil
	}
	return "", notify.ErrSameImage
}
func (s *stuckImageSolver) Invalidate(code string) {}
func (s *stuckImageSolver) Confirm(code string)    {}

// When every reader has failed on the same picture, re-reading cannot help:
// reload the search page for a new challenge instead of failing the search.
func TestSearchWithCaptcha_reloadsPageWhenImageIsStuck(t *testing.T) {
	r := &reloadSearcher{}
	slots, _, err := searchWithCaptcha(context.Background(), r, &stuckImageSolver{}, "/search?x=1")
	if err != nil {
		t.Fatalf("err = %v, want the reloaded page's results", err)
	}
	if len(slots) != 1 || r.gets != 2 || r.posts != 1 {
		t.Fatalf("rows=%d gets=%d posts=%d, want 1 row after one rejected submit and one reload", len(slots), r.gets, r.posts)
	}
}

// alwaysCaptchaSearcher never clears the captcha, counting GETs and POSTs.
type alwaysCaptchaSearcher struct {
	fakeSearcher
	gets, posts int
}

func (a *alwaysCaptchaSearcher) GetHTML(path string) (string, error) {
	a.gets++
	return captchaPageHTML, nil
}

func (a *alwaysCaptchaSearcher) PostHTML(path string, form url.Values) (string, error) {
	a.posts++
	return captchaPageHTML, nil
}

// alternatingStuckSolver answers, then reports the picture stuck, and repeats.
type alternatingStuckSolver struct{ calls int }

func (s *alternatingStuckSolver) Solve(ctx context.Context) (string, error) {
	s.calls++
	if s.calls%2 == 0 {
		return "", notify.ErrSameImage
	}
	return "WRONG", nil
}
func (s *alternatingStuckSolver) Invalidate(code string) {}
func (s *alternatingStuckSolver) Confirm(code string)    {}

// Codex P1 on #54: reloads must not use up the submission budget, or the
// answers it was sized for (OCR budget + human attempts) never get submitted.
func TestSearchWithCaptcha_reloadsDoNotConsumeSubmitBudget(t *testing.T) {
	a := &alwaysCaptchaSearcher{}
	_, _, err := searchWithCaptcha(context.Background(), a, &alternatingStuckSolver{}, "/search?x=1")
	if err == nil {
		t.Fatal("want an error: the captcha never clears")
	}
	if a.posts != captchaSubmitCap {
		t.Fatalf("posts = %d, want %d (every submission slot used for an answer)", a.posts, captchaSubmitCap)
	}
	if reloads := a.gets - 1; reloads != captchaSubmitCap-1 || reloads > maxCaptchaReloads {
		t.Fatalf("reloads = %d, want %d and at most %d", reloads, captchaSubmitCap-1, maxCaptchaReloads)
	}
}

// Reloads have their own bound, so a picture that never changes cannot loop.
func TestSearchWithCaptcha_reloadsAreBounded(t *testing.T) {
	a := &alwaysCaptchaSearcher{}
	_, _, err := searchWithCaptcha(context.Background(), a, &stuckImageSolver{}, "/search?x=1")
	if err == nil {
		t.Fatal("want an error once reloads are used up")
	}
	if a.posts != 1 || a.gets-1 != maxCaptchaReloads {
		t.Fatalf("posts=%d reloads=%d, want 1 and %d", a.posts, a.gets-1, maxCaptchaReloads)
	}
}

func TestSearchWithCaptchaPage_flagsBrokenPage(t *testing.T) {
	f := &fakeSearcher{searchHTML: `""`}
	_, _, broken, err := searchWithCaptchaPage(context.Background(), f, noopSolver{}, "/search?x=1")
	if err != nil || !broken {
		t.Fatalf("broken=%v err=%v, want broken=true for an empty body", broken, err)
	}
}

func TestSearchWithCaptchaPage_validEmptyBookingPageIsNotBroken(t *testing.T) {
	f := &fakeSearcher{searchHTML: `<html><select name="group_activity_filter"></select><table></table></html>`}
	slots, _, broken, err := searchWithCaptchaPage(context.Background(), f, noopSolver{}, "/search?x=1")
	if err != nil || broken || len(slots) != 0 {
		t.Fatalf("broken=%v rows=%d err=%v, want a valid page with no slots", broken, len(slots), err)
	}
}

func TestSearchWithCaptchaPage_pageWithRowsIsNotBroken(t *testing.T) {
	f := &fakeSearcher{searchHTML: oneRowSearchHTML}
	slots, params, broken, err := searchWithCaptchaPage(context.Background(), f, noopSolver{}, "/search?x=1")
	if err != nil || broken || len(slots) != 1 || params == "" {
		t.Fatalf("broken=%v rows=%d params=%q err=%v", broken, len(slots), params, err)
	}
}
