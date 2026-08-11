package booking

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"sync"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/notify"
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

// startKeepalive runs tick every intervalSeconds while waiting for fire time
// (keeps the CodeIgniter session warm; in pre-warm the tick also provokes and
// solves any captcha early). Returns an idempotent stop func; the goroutine also
// exits on ctx cancel. An interval < 1s is floored to 50ms (test mode).
func startKeepalive(ctx context.Context, intervalSeconds int, tick func()) func() {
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
				tick()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() { close(done) })
	}
}

// finalize runs the post-fire step. In dry-run it is a strict no-op (no GetCart,
// no Checkout, no ClearCart, no DB rows). In live mode it reads the cart, checks
// out (one retry on a soft failure), and on success returns the per-hour
// FacilitySingleSchedule rows to publish. A checkout that never reaches the
// success page with a non-empty cart is an ERROR: slots were secured and then
// lost, and the summary must say so instead of reporting "nothing available".
func finalize(ctx context.Context, sr searcher, dryRun bool, remark string, idBySlot map[slotKey]int) ([]model.FacilitySingleSchedule, error) {
	if dryRun {
		return nil, nil
	}
	cart, err := sr.GetCart()
	if err != nil {
		return nil, fmt.Errorf("get cart: %w", err)
	}
	if len(cart) == 0 {
		return nil, nil
	}
	ok, err := sr.Checkout(remark)
	if err == nil && !ok {
		log.Print("checkout: success page not reached — retrying once")
		ok, err = sr.Checkout(remark)
	}
	if err != nil {
		return nil, fmt.Errorf("checkout: %w", err)
	}
	if !ok {
		return nil, fmt.Errorf("checkout failed: cart held %d item(s) but the success page was never reached", len(cart))
	}
	return singleSchedulesFromCart(cart, idBySlot)
}

// venueSubKey is the venue-qualified facility key. Sub-venue names repeat
// across venues (identical swimming-lane/court names under different venues),
// so nothing may key on sub-venue alone.
func venueSubKey(venue, sub string) string {
	return venue + "\x00" + sub
}

// facilityIDsByVenueSub builds the (venue, sub-venue)→id map used for the
// post-checkout write and the collation, from the reboks rows in the facilities
// table. The catalog is append-only, so a retired venue is still listed here;
// it simply has no schedule group pointing at it.
func facilityIDsByVenueSub(facs []model.Facility) map[string]int {
	m := make(map[string]int, len(facs))
	for _, f := range facs {
		m[venueSubKey(f.Venue, f.SubVenue)] = f.ID
	}
	return m
}

// filterGroupsWithFacilityID returns a new map keeping only the groups whose
// (venue, sub-venue) has an entry in idByVenueSub (groups that can't be written
// even if booked are dropped), plus the total count of groups kept across all
// weekdays. Pure: no logging, no mutation of the input map.
func filterGroupsWithFacilityID(groupsByWeekday map[time.Weekday][]bookingGroup, idByVenueSub map[string]int) (kept map[time.Weekday][]bookingGroup, total int) {
	kept = make(map[time.Weekday][]bookingGroup, len(groupsByWeekday))
	for wd, gs := range groupsByWeekday {
		var keptGroups []bookingGroup
		for _, g := range gs {
			if _, ok := idByVenueSub[venueSubKey(g.Venue, g.SubVenue)]; ok {
				keptGroups = append(keptGroups, g)
			}
		}
		kept[wd] = keptGroups
		total += len(keptGroups)
	}
	return kept, total
}

// buildSlotFacilityMap flattens the post-collation shots into the
// (sub, date, hour)→facility-id map used to resolve cart items (which carry no
// venue) and to snapshot the attempted set for the summary. Two shots mapping
// the same (sub, date, hour) to DIFFERENT facilities is a hard error: the cart
// line would be ambiguous and the DB write could credit the wrong facility.
func buildSlotFacilityMap(shotsByISO map[string][]shot, idByVenueSub map[string]int) (map[slotKey]int, error) {
	out := make(map[slotKey]int)
	for iso, shots := range shotsByISO {
		for _, sh := range shots {
			fid := idByVenueSub[venueSubKey(sh.Group.Venue, sh.Group.SubVenue)]
			for h := range sh.Wanted {
				k := slotKey{sub: sh.Group.SubVenue, date: iso, hour: h}
				if prev, dup := out[k]; dup && prev != fid {
					return nil, fmt.Errorf("ambiguous schedule: %q %s hour %d is booked under two venues (facilities %d and %d) — cart items cannot be attributed",
						sh.Group.SubVenue, iso, h, prev, fid)
				}
				out[k] = fid
			}
		}
	}
	return out, nil
}

// Run is the live-fire orchestration, split into a serial pre-warm phase and a
// concurrent hot path at fire time.
func Run(ctx context.Context, store *db.Store, c *reboks.Client, s config.Settings, ix *config.CatalogIndex, solver notify.CaptchaSolver, schedulesDir string, dryRun bool) (*Summary, error) {
	// ================= PRE-WARM (serial, before fire) =================
	if err := c.SelectGroup(s.GroupSID); err != nil {
		return nil, fmt.Errorf("select group: %w", err)
	}
	if err := c.InitExclusiveSession(); err != nil {
		return nil, fmt.Errorf("init exclusive session: %w", err)
	}

	// group_filter_two must be the NUMERIC category id in every search URL.
	// settings.yaml may carry the human category name; resolve it once here.
	if !allDigits(s.GroupTwo) {
		id, rerr := c.ResolveCategoryID(s.GroupTwo)
		if rerr != nil {
			return nil, fmt.Errorf("prewarm: %w", rerr)
		}
		log.Printf("prewarm: resolved group_two %q -> id %s", s.GroupTwo, id)
		s.GroupTwo = id
	}

	groupsByWeekday, err := LoadWeekdaySchedules(schedulesDir)
	if err != nil {
		return nil, fmt.Errorf("load schedules: %w", err)
	}

	// Facility-id map for the post-checkout write (from the reconciled table).
	facs, err := store.ListReboksFacilities(ctx)
	if err != nil {
		return nil, fmt.Errorf("list facilities: %w", err)
	}
	facilityIDByVenueSub := facilityIDsByVenueSub(facs)

	// Drop groups whose (venue, sub-venue) has no facility id (can't be written
	// even if booked). Log each drop before handing off to the pure filter.
	for _, gs := range groupsByWeekday {
		for _, g := range gs {
			if _, ok := facilityIDByVenueSub[venueSubKey(g.Venue, g.SubVenue)]; !ok {
				log.Printf("  prewarm: %s / %s: no facility id (missing from data/facilities/reboks.csv) — skipping group", g.Venue, g.SubVenue)
			}
		}
	}
	groupsByWeekday, total := filterGroupsWithFacilityID(groupsByWeekday, facilityIDByVenueSub)
	if total == 0 {
		return nil, fmt.Errorf("no reboks schedule groups to fire")
	}

	now := time.Now()
	target := CalcTargetDate(now, s.BookingWindowDays)
	window := BuildWindow(target, s.CatchupDays)
	log.Printf("target=%s catchup_days=%d (%d-date window, newest first)",
		target.Format("2006-01-02"), s.CatchupDays, len(window))

	// Precompute per-(date,group) shots off the hot path.
	shotsByISO, skipped := buildShots(groupsByWeekday, window, ix)
	for _, msg := range skipped {
		log.Printf("  prewarm: %s", msg)
	}

	// Collate: drop (shot,hour) pairs already published in
	// facility_single_schedules so the catch-up wave re-fires only what is still
	// missing. Read-only, so it also runs in dry-run for parity.
	type venueSub struct{ venue, sub string }
	facByID := make(map[int]venueSub, len(facs))
	subByFacilityID := make(map[int]string, len(facs))
	for _, f := range facs {
		facByID[f.ID] = venueSub{venue: f.Venue, sub: f.SubVenue}
		subByFacilityID[f.ID] = f.SubVenue
	}
	preRows, err := store.ListSingleSchedules(ctx, window)
	if err != nil {
		return nil, fmt.Errorf("list single schedules: %w", err)
	}
	preBookedSet := make(map[collateKey]bool, len(preRows))
	for _, b := range preRows {
		if vs, ok := facByID[b.FacilityID]; ok {
			preBookedSet[collateKey{venue: vs.venue, sub: vs.sub, date: b.Date.Format("2006-01-02"), hour: b.Hour}] = true
		}
	}
	var preBooked int
	shotsByISO, preBooked = collateShots(shotsByISO, preBookedSet)
	if preBooked > 0 {
		log.Printf("collate: skipped %d already-booked slot-hours", preBooked)
	}

	// Snapshot the attempted set BEFORE firing: fireShot consumes shot.Wanted
	// hours as they are secured. idBySlot both resolves cart items to facility
	// ids (fail-fast on cross-venue ambiguity) and is the summary denominator.
	idBySlot, err := buildSlotFacilityMap(shotsByISO, facilityIDByVenueSub)
	if err != nil {
		return nil, err
	}

	// Clear a prior run's stale cart now (live only) — no reason to wait for
	// fire. An incomplete clear is fatal: whatever stays in the cart would be
	// checked out with this run's bookings.
	if !dryRun {
		n, cerr := c.ClearCart()
		if cerr != nil {
			return nil, fmt.Errorf("prewarm clear cart (%d deleted): %w", n, cerr)
		}
		if n > 0 {
			log.Printf("prewarm: cleared %d stale cart items", n)
		}
	}

	// Keepalive-as-search: warm the session AND pre-solve any captcha on an
	// already-open date (target-1; the target date itself opens only at fire).
	// Fall back to /home when no group resolves ids for that day.
	primeShot, havePrime := openPrimeShot(groupsByWeekday, target, ix)
	// kaCtx scopes the keepalive-search tick so an in-flight searchWithCaptcha
	// (which can take seconds waiting on a Telegram/OCR captcha solve) can be
	// aborted immediately at fire time, rather than only stopping BETWEEN
	// ticks like the plain done-channel stop() does.
	kaCtx, kaCancel := context.WithCancel(ctx)
	defer kaCancel()
	tick := func() { _, _ = c.Get("/home") }
	if havePrime {
		tick = func() {
			ps := reboks.BuildSearchURL(s, primeShot.IDs, primeShot.Human, primeShot.Human, c.CSRF())
			if _, _, err := searchWithCaptcha(kaCtx, c, solver, ps); err != nil {
				log.Printf("prewarm keepalive-search %s: %v", primeShot.ISO, err)
			} else {
				log.Printf("prewarm keepalive-search %s: session warm (captcha cleared if any)", primeShot.ISO)
			}
		}
	}
	stop := startKeepalive(ctx, s.KeepaliveIntervalSeconds, tick)
	defer stop()

	WaitUntil(ctx, FireTimestamp(now, s.FireTime))
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Stop the pre-warm keepalive NOW, before the hot path starts. If the prime
	// tick is a live searchWithCaptcha (havePrime), letting it keep firing during
	// the hot-path fire loop and checkout would race a second concurrent
	// searchWithCaptcha against each date's solo-prime search: both write the
	// shared lastSearchHTML (fire.go) and share the singleflight solver, so a
	// captcha code can be solved against the wrong challenge image. Keepalive-
	// as-search is scoped to pre-warm ONLY. stop() is idempotent (sync.Once), so
	// the deferred call above is still safe. kaCancel() aborts an in-flight
	// keepalive searchWithCaptcha (mid-solve) so it can't outlive pre-warm and
	// overlap the hot path's first solo-prime search.
	kaCancel()
	stop()

	// ================= HOT PATH (concurrent, at fire) =================
	log.Print("=== FIRING ===")
	targetISO := target.Format("2006-01-02")
	totalShots := 0
	for _, shots := range shotsByISO {
		totalShots += len(shots)
	}
	// fireShot runs ONE attempt and reports whether the shot is resolved
	// (everything wanted secured, or nothing left worth retrying). Hours that
	// were added are consumed from sh.Wanted, so a partial fill re-queues only
	// the missing hours. Unresolved shots go to the retry queue; a retry is
	// worthwhile on any error, and on missing hours only for the target date
	// (it opens at fire time, so the first search can race the server's window
	// flip). Older catch-up dates have been open for days — missing there means
	// taken, not early.
	fireShot := func(sh shot) bool {
		searchURL := reboks.BuildSearchURL(s, sh.IDs, sh.Human, sh.Human, c.CSRF())
		added, ferr := fireGroup(ctx, c, solver, searchURL, sh.Fallback, sh.Wanted, dryRun)
		if ferr != nil {
			log.Printf("  %s %s: %v", sh.Group.SubVenue, sh.ISO, ferr)
			return false
		}
		if len(added) > 0 {
			for h := range added {
				delete(sh.Wanted, h)
			}
			log.Printf("  %s %s: added %d hour(s), %d still wanted", sh.Group.SubVenue, sh.ISO, len(added), len(sh.Wanted))
		}
		if len(sh.Wanted) == 0 {
			return true
		}
		return dryRun || sh.ISO != targetISO
	}
	retries := newRetryQueue(ctx, totalShots, fireShot)

	// Dates fire serially, newest first (t-0, t-1, ...): the freshly-opened
	// target is the contested race, so it gets the wire first.
	for _, date := range window {
		shots := shotsByISO[date.Format("2006-01-02")]
		if len(shots) == 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			break
		}
		// Solo-prime the first shot of EVERY date so a fresh captcha is solved
		// once before the waves — closes the lastSearchHTML race and lets the
		// waves ride the solved session. The prime is the captcha GATE: the spec
		// says dispatch only after the fire-time solve, so a failed prime is
		// retried SERIALLY here (bounded: maxShotRetries × 1s/2s/4s), never
		// concurrently with the waves it is supposed to gate. If it still fails,
		// dispatch anyway — the failure may not be captcha-related, and each
		// wave shot self-gates on the singleflight solver if a challenge is up.
		for attempt := 0; ; attempt++ {
			if fireShot(shots[0]) {
				break
			}
			if attempt >= maxShotRetries {
				log.Printf("  prime %s %s: unresolved after %d serial retries — dispatching waves anyway",
					shots[0].Group.SubVenue, shots[0].ISO, maxShotRetries)
				break
			}
			if !sleepCtx(ctx, retryBackoff(attempt+1)) {
				break
			}
		}
		// Waves by CSV priority tier: one goroutine per shot, full barrier
		// between tiers. Failures fall to the retry queue instead of blocking
		// the wave, so the barrier is only as slow as the slowest first attempt.
		for _, wave := range wavesByPriority(shots[1:]) {
			var wg sync.WaitGroup
			for _, sh := range wave {
				wg.Add(1)
				go func(sh shot) {
					defer wg.Done()
					if !fireShot(sh) {
						retries.push(sh, 0)
					}
				}(sh)
			}
			wg.Wait()
		}
	}
	// All waves done; wait for the retry tail before checkout.
	retries.Drain()

	// ================= CHECKOUT + WRITE (live only) =================
	remark := "booking"
	secured, err := finalize(ctx, c, dryRun, remark, idBySlot)
	if err != nil {
		return nil, err
	}
	sum := &Summary{DryRun: dryRun, Target: targetISO, Dates: len(window), PreBooked: preBooked}
	if dryRun {
		log.Print("DRY RUN — no checkout, no DB write")
		return sum, nil
	}

	for _, b := range secured {
		if ierr := store.InsertSingleSchedule(ctx, b); ierr != nil {
			log.Printf("  publish single schedule facility=%d %s h=%d: %v", b.FacilityID, b.Date.Format("2006-01-02"), b.Hour, ierr)
		}
		sum.Booked = append(sum.Booked, BookedSlot{
			SubVenue: subByFacilityID[b.FacilityID],
			Date:     b.Date.Format("2006-01-02"),
			Hour:     b.Hour,
		})
	}
	log.Printf("wrote %d facility_single_schedules rows", len(secured))

	sum.Total, sum.Missed = summarizeDesired(idBySlot, sum.Booked)
	log.Printf("summary: booked %d / %d attempted (%d missed, %d pre-booked)",
		len(sum.Booked), sum.Total, len(sum.Missed), preBooked)
	return sum, nil
}

// allDigits reports whether s is non-empty and entirely ASCII digits (a
// numeric REBOKS id rather than a display name).
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// openPrimeShot builds a keepalive-as-search shot on an already-open date
// (target-1) to warm the session and pre-solve any captcha before fire. The
// target date itself opens only at fire time, so it can't be used to prime;
// target-1 is bookable now and shares the captcha/session state. Returns
// ok=false when no group on that weekday resolves catalog ids (caller falls
// back to GET /home). This shot is used ONLY for priming, never booked.
func openPrimeShot(groupsByWeekday map[time.Weekday][]bookingGroup, target time.Time, ix *config.CatalogIndex) (shot, bool) {
	primeDate := target.AddDate(0, 0, -1)
	iso := primeDate.Format("2006-01-02")
	human := reboks.FormatDateHuman(primeDate)
	for _, g := range groupsByWeekday[primeDate.Weekday()] {
		if ids, ok := ix.Lookup(g.Venue, g.SubVenue, g.ReboksActivity); ok {
			return shot{
				Date:     primeDate,
				Group:    g,
				Human:    human,
				ISO:      iso,
				IDs:      ids,
				Fallback: reboks.BuildParams(ids, iso, iso),
			}, true
		}
	}
	return shot{}, false
}
