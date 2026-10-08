package booking

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"sort"
	"sync"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/notify"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// checkoutRemark is the REBOKS booking "reason" recorded on every confirmation.
const checkoutRemark = "Sheares Hall Trainings"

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
	PruneCartExcept(keep func(model.CartItem) bool) (int, error)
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
// FacilitySingleSchedule rows to insert. A checkout that never reaches the success
// page with a non-empty cart is an ERROR: slots were secured and then lost, and
// the summary must say so instead of reporting "nothing available".
func finalize(ctx context.Context, sr searcher, dryRun bool, remark string, idBySlot map[slotKey]int) ([]model.FacilitySingleSchedule, error) {
	if dryRun {
		return nil, nil
	}
	// Positional-race guard: the add-to-cart identifies slots by ROW NUMBER, which
	// the server resolves against a live result set that shifts as slots are
	// booked during the 9am rush — so a row the bot read as 9pm can land a 7am
	// slot in the cart. Checkout commits the WHOLE cart, so strip every item not
	// in this run's intended (sub,date,hour) set BEFORE checkout; otherwise a
	// wrong slot (e.g. a 7am handball court) gets booked.
	pruned, err := sr.PruneCartExcept(func(it model.CartItem) bool {
		return intendedCartItem(it, idBySlot)
	})
	if err != nil {
		return nil, fmt.Errorf("prune cart: %w", err)
	}
	if pruned > 0 {
		log.Printf("prune: removed %d unintended cart item(s) before checkout (positional add-to-cart guard)", pruned)
	}
	cart, err := sr.GetCart()
	if err != nil {
		return nil, fmt.Errorf("get cart: %w", err)
	}
	if len(cart) == 0 {
		return nil, nil
	}
	// Log exactly what is about to be checked out, with each item's date+time —
	// after pruning this should be only intended slots, and it pairs with the
	// fire-diag lines to trace any slot that still slips through.
	for _, it := range cart {
		log.Printf("  pre-checkout cart item: %q %s %s-%s", it.SubVenue, it.Date, it.TimeFrom, it.TimeTo)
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

// collectMissedShots returns the shots still wanting hours after the first wave.
// fireShot deletes each secured hour from a shot's Wanted map (a shared reference,
// so the mutation is visible here), so a shot with a non-empty Wanted was not fully
// booked. These are the second pass's re-attempt set — mostly the target date's
// window-flip slots (tennis 7-9pm) that published a few seconds after fire.
func collectMissedShots(shotsByISO map[string][]shot) []shot {
	var missed []shot
	for _, shots := range shotsByISO {
		for _, sh := range shots {
			if len(sh.Wanted) > 0 {
				missed = append(missed, sh)
			}
		}
	}
	return missed
}

// requeueUncheckedOut puts back into each shot's Wanted every attempted hour that
// checkout did not actually book, and returns how many it restored. fireShot
// crosses an hour off when add-to-cart answers OK, but that is not the booking:
// the pre-checkout prune can delete what the add really put in the cart (the
// row-number race lands a different slot), and checkout can drop items. Without
// this, such a shot looks finished and the second pass never retries it, even
// though the slot it wanted is still free. Regression: 2026-09-26, stadium
// after-hours 21-22 "added", pruned, never retried.
//
// "Attempted" is the pre-fire snapshot idBySlot, so hours collate dropped as
// already booked are never re-queued. Each hour goes back only to the shot whose
// own Group.Hours holds it, since one sub-venue can carry several activities.
func requeueUncheckedOut(shotsByISO map[string][]shot, idBySlot map[slotKey]int, checkedOut []model.FacilitySingleSchedule) int {
	type bookedKey struct {
		fid  int
		date string
		hour int
	}
	booked := make(map[bookedKey]bool, len(checkedOut))
	for _, b := range checkedOut {
		booked[bookedKey{b.FacilityID, b.Date.Format("2006-01-02"), b.Hour}] = true
	}
	restored := 0
	for iso, shots := range shotsByISO {
		for _, sh := range shots {
			for h := range sh.Group.Hours {
				fid, attempted := idBySlot[slotKey{sub: sh.Group.SubVenue, date: iso, hour: h}]
				if !attempted || booked[bookedKey{fid, iso, h}] || sh.Wanted[h] {
					continue
				}
				sh.Wanted[h] = true
				restored++
			}
		}
	}
	return restored
}

// missedAfterCheckout is the second pass's input: every shot the first pass did
// not actually book, counting an hour as booked only if checkout booked it.
func missedAfterCheckout(shotsByISO map[string][]shot, idBySlot map[slotKey]int, checkedOut []model.FacilitySingleSchedule) []shot {
	if n := requeueUncheckedOut(shotsByISO, idBySlot, checkedOut); n > 0 {
		log.Printf("reconcile: %d hour(s) were added to the cart but not booked at checkout — re-queued for the second pass", n)
	}
	return collectMissedShots(shotsByISO)
}

// secondPass re-attempts every still-unbooked shot and checks out separately. The
// target date's window opens at fire, but the server finishes publishing some slots
// (the tennis 7-9pm evenings) a few seconds later, so the first wave — which searches
// in the first ~10s — misses them; re-searching past the flip catches them. The
// first checkout has already committed and emptied the cart, so this starts clean:
// clear any residue, re-fire every missed shot, then check out the newly-secured
// slots. Live-only (the caller returns before this in dry-run). A checkout error is
// returned so the caller can log it without losing the first pass's bookings.
func secondPass(ctx context.Context, sr searcher, missed []shot, fireShot func(shot) bool, remark string, idBySlot map[slotKey]int) ([]model.FacilitySingleSchedule, error) {
	if len(missed) == 0 {
		return nil, nil
	}
	if n, err := sr.ClearCart(); err != nil {
		return nil, fmt.Errorf("second pass clear cart (%d deleted): %w", n, err)
	} else if n > 0 {
		log.Printf("second pass: cleared %d residual cart item(s)", n)
	}
	resolved := 0
	for _, sh := range missed {
		if fireShot(sh) {
			resolved++
		}
	}
	log.Printf("second pass: re-fired %d missed shot(s), %d now resolved", len(missed), resolved)
	return finalize(ctx, sr, false /*live*/, remark, idBySlot)
}

// venueSubKey is the venue-qualified facility key. Sub-venue names repeat
// across venues (identical swimming-lane/court names under different venues),
// so nothing may key on sub-venue alone.
func venueSubKey(venue, sub string) string {
	return venue + "\x00" + sub
}

// facilityIDsByVenueSub builds the (venue, sub-venue)→id map used for the
// post-checkout write and the collation, from the reboks rows in the facilities
// catalog. There is no active flag any more: the catalog is append-only and a
// venue is retired by removing its schedules, so every row it returns counts.
func facilityIDsByVenueSub(facs []model.Facility) map[string]int {
	m := make(map[string]int, len(facs))
	for _, f := range facs {
		m[venueSubKey(f.Venue, f.SubVenue)] = f.ID
	}
	return m
}

// syntheticFacilityIDs assigns a placeholder facility id to every scheduled
// (venue, sub-venue) so a dry-run — which never writes the DB and cannot reach
// the prod-only facilities table — still passes the facility-id gate and fires
// every catalog-resolvable group. The ids are positional and meaningless; only
// the write path (skipped in dry-run) needs real facility ids.
func syntheticFacilityIDs(groupsByWeekday map[time.Weekday][]bookingGroup) map[string]int {
	out := make(map[string]int)
	next := 1
	for _, gs := range groupsByWeekday {
		for _, g := range gs {
			k := venueSubKey(g.Venue, g.SubVenue)
			if _, ok := out[k]; !ok {
				out[k] = next
				next++
			}
		}
	}
	return out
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

// buildSlotMeta snapshots each wanted (sub,date,hour)'s priority and venue from
// the pre-fire shots, for the summary's per-priority tier breakdown. Built at the
// same point as buildSlotFacilityMap — BEFORE firing, since fireShot consumes
// shot.Wanted.
func buildSlotMeta(shotsByISO map[string][]shot) (prioBySlot map[slotKey]int, venueBySlot map[slotKey]string) {
	prioBySlot = make(map[slotKey]int)
	venueBySlot = make(map[slotKey]string)
	for iso, shots := range shotsByISO {
		for _, sh := range shots {
			for h := range sh.Wanted {
				k := slotKey{sub: sh.Group.SubVenue, date: iso, hour: h}
				prioBySlot[k] = sh.Group.Priority
				venueBySlot[k] = sh.Group.Venue
			}
		}
	}
	return prioBySlot, venueBySlot
}

// fireDate fires one date's shots: prime the first shot with a SINGLE search to
// clear a fresh fire-time captcha (so the concurrent blast doesn't race the
// single-flight solver), then blast every remaining shot concurrently. There is
// NO serial prime retry and NO inter-priority barrier — the shots slice is
// already priority-sorted, so launching in order gives premium venues the wire
// first while everything runs in parallel. Unresolved shots (including a failed
// prime) go to the retry queue.
func fireDate(shots []shot, fire func(sh shot) bool, retries *retryQueue) {
	if len(shots) == 0 {
		return
	}
	if !fire(shots[0]) {
		retries.push(shots[0], 0)
	}
	var wg sync.WaitGroup
	for _, sh := range shots[1:] {
		wg.Add(1)
		go func(sh shot) {
			defer wg.Done()
			if !fire(sh) {
				retries.push(sh, 0)
			}
		}(sh)
	}
	wg.Wait()
}

// Run is the live-fire orchestration, split into a serial pre-warm phase and a
// concurrent hot path at fire time.
func Run(ctx context.Context, store *db.Store, c *reboks.Client, s config.Settings, ix *config.CatalogIndex, solver notify.CaptchaSolver, schedulesDir string, dryRun bool) (*Summary, error) {
	// The window is computed first so a fully blacked-out run exits before any
	// REBOKS call. runBook makes the same check earlier, before login and DB.
	now := time.Now()
	target := CalcTargetDate(now, s.BookingWindowDays)
	window, skippedDates := filterBlackout(BuildWindow(target, s.CatchupDays), s.BlackoutDates)
	for _, sk := range skippedDates {
		log.Printf("blackout: skipping %s (%s)", sk.Date.Format("2006-01-02"), blackoutReason(sk.Reason))
	}
	if len(window) == 0 {
		return BlackedOutSummary(now, s, dryRun), nil
	}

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

	// Facility-id map for the post-checkout write (from the reconciled table). A
	// dry-run writes nothing and cannot reach the prod-only DB, so it synthesizes
	// the map from the schedule instead — every scheduled (venue, sub) gets a
	// placeholder id so catalog-resolvable groups still fire and search. Real
	// facility ids only matter for the DB write, which dry-run skips.
	var facs []model.Facility
	var facilityIDByVenueSub map[string]int
	if store == nil { // --no-db: gate off the local schedule, no prod DB reachable
		facilityIDByVenueSub = syntheticFacilityIDs(groupsByWeekday)
	} else {
		facs, err = store.ListReboksFacilities(ctx)
		if err != nil {
			return nil, fmt.Errorf("list facilities: %w", err)
		}
		facilityIDByVenueSub = facilityIDsByVenueSub(facs)
	}

	// Drop groups whose (venue, sub-venue) has no active facility id (can't be
	// written even if booked). Log each drop before handing off to the pure filter.
	for _, gs := range groupsByWeekday {
		for _, g := range gs {
			if _, ok := facilityIDByVenueSub[venueSubKey(g.Venue, g.SubVenue)]; !ok {
				log.Printf("  prewarm: %s / %s: no facility id (not reconciled) — skipping group", g.Venue, g.SubVenue)
			}
		}
	}
	groupsByWeekday, total := filterGroupsWithFacilityID(groupsByWeekday, facilityIDByVenueSub)
	if total == 0 {
		return nil, fmt.Errorf("no active reboks schedule groups to fire")
	}

	log.Printf("target=%s catchup_days=%d (%d-date window, newest first, %d blacked out)",
		target.Format("2006-01-02"), s.CatchupDays, len(window), len(skippedDates))

	// Precompute per-(date,group) shots off the hot path.
	shotsByISO, skipped := buildShots(groupsByWeekday, window, ix)
	for _, msg := range skipped {
		log.Printf("  prewarm: %s", msg)
	}

	// Collate: drop (shot,hour) pairs already secured in facility_single_schedules so
	// the catch-up wave re-fires only what is still missing. Read-only, so it
	// also runs in dry-run for parity.
	type venueSub struct{ venue, sub string }
	facByID := make(map[int]venueSub, len(facs))
	subByFacilityID := make(map[int]string, len(facs))
	for _, f := range facs {
		facByID[f.ID] = venueSub{venue: f.Venue, sub: f.SubVenue}
		subByFacilityID[f.ID] = f.SubVenue
	}
	// Skip the already-booked lookup when there's no DB (--no-db): collateShots
	// reads a nil map as "nothing pre-booked", so every scheduled shot is searched
	// — which is what a DB-less dry-run wants anyway.
	var preBookedSet map[collateKey]bool
	if store != nil {
		preRows, lerr := store.ListSingleSchedules(ctx, window)
		if lerr != nil {
			return nil, fmt.Errorf("list booked slots: %w", lerr)
		}
		preBookedSet = make(map[collateKey]bool, len(preRows))
		for _, b := range preRows {
			if vs, ok := facByID[b.FacilityID]; ok {
				preBookedSet[collateKey{venue: vs.venue, sub: vs.sub, date: b.Date.Format("2006-01-02"), hour: b.Hour}] = true
			}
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
	prioBySlot, venueBySlot := buildSlotMeta(shotsByISO)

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
	if n := fireWarmCount(); n > 0 {
		log.Printf("prewarm: warming %d connection(s) during the fire captcha", n)
		go c.WarmConnections("/home", n)
	}
	targetISO := target.Format("2006-01-02")
	totalShots := 0
	for _, shots := range shotsByISO {
		totalShots += len(shots)
	}
	venues := venueSearchVenues()
	if len(venues) > 0 {
		names := make([]string, 0, len(venues))
		for v := range venues {
			names = append(names, v)
		}
		sort.Strings(names)
		log.Printf("venue-search: one search per venue for %q", names)
		for _, v := range unmatchedVenues(venues, shotsByISO) {
			log.Printf("venue-search: %q is switched on but no scheduled group uses it (typo or wrong case?)", v)
		}
	}
	fireAt := FireTimestamp(now, s.FireTime)
	// fireShot runs ONE attempt and reports whether the shot is resolved
	// (everything wanted secured, or nothing left worth retrying). Hours that
	// were added are consumed from sh.Wanted, so a partial fill re-queues only
	// the missing hours. Unresolved shots go to the retry queue; a retry is
	// worthwhile on any error, and on missing hours only for the target date
	// (it opens at fire time, so the first search can race the server's window
	// flip). Older catch-up dates have been open for days — missing there means
	// taken, not early.
	fireShot := func(sh shot) bool {
		if len(sh.Members) > 0 {
			searchURL := reboks.BuildSearchURL(s, sh.IDs, sh.Human, sh.Human, c.CSRF())
			res, ferr := fireVenueGroup(ctx, c, solver, searchURL, sh.Fallback, sh.Members, dryRun)
			log.Printf("  venue-search [%s %s]: %d court(s), parsed %d row(s) on %d court(s) (%d matched), posting %d, +%.1fs after fire",
				sh.Group.Venue, sh.ISO, len(sh.Members), res.Parsed, res.RowCourts, res.MatchedCourts, res.Posted, time.Since(fireAt).Seconds())
			if res.Parsed > 0 && res.MatchedCourts == 0 {
				log.Printf("  WARN venue-search [%s %s]: rows returned but no court name matched the schedule — check sub_venue spelling", sh.Group.Venue, sh.ISO)
			}
			if ferr != nil {
				log.Printf("  %s %s: %v", sh.Group.Venue, sh.ISO, ferr)
				return false
			}
			if applyVenueAdds(sh.Members, res.Added) {
				return true
			}
			return dryRun || sh.ISO != targetISO
		}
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
	retries := newRetryQueue(ctx, totalShots, targetISO, fireShot)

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
		fireDate(mergeVenueShots(shots, venues), fireShot, retries)
	}
	// All shots dispatched; wait for the retry tail before checkout.
	retries.Drain()

	// ================= CHECKOUT + WRITE (live only) =================
	bookings, err := finalize(ctx, c, dryRun, checkoutRemark, idBySlot)
	if err != nil {
		return nil, err
	}
	sum := &Summary{DryRun: dryRun, Target: targetISO, Dates: len(window), PreBooked: preBooked}
	if dryRun {
		log.Print("DRY RUN — no checkout, no DB write")
		return sum, nil
	}

	// Second pass: the target date's window opens at fire, but the server finishes
	// publishing some slots (tennis's 7-9pm evenings) ~10s later — the first wave
	// searches them in the first few seconds and gets 0. Now that the first checkout
	// has secured everything live at fire, re-fire every shot still unbooked, past the
	// flip, and check out again. WaitUntil is a floor from fire time, so it's skipped
	// when the first checkout already ran long enough (it usually has).
	if missed := missedAfterCheckout(shotsByISO, idBySlot, bookings); len(missed) > 0 {
		WaitUntil(ctx, FireTimestamp(now, s.FireTime).Add(secondPassBackoff()))
		if ctx.Err() == nil {
			log.Printf("second pass: %d shot(s) unbooked after the first checkout — re-firing to catch the window flip", len(missed))
			if bookings2, serr := secondPass(ctx, c, mergeVenueShots(missed, venues), fireShot, checkoutRemark, idBySlot); serr != nil {
				log.Printf("second pass: %v", serr)
			} else {
				bookings = append(bookings, bookings2...)
			}
		}
	}

	var allBooked []BookedSlot
	for _, b := range bookings {
		if ierr := store.InsertSingleSchedule(ctx, b); ierr != nil {
			log.Printf("  insert booking facility=%d %s h=%d: %v", b.FacilityID, b.Date.Format("2006-01-02"), b.Hour, ierr)
		}
		allBooked = append(allBooked, BookedSlot{
			SubVenue: subByFacilityID[b.FacilityID],
			Date:     b.Date.Format("2006-01-02"),
			Hour:     b.Hour,
		})
	}
	log.Printf("wrote %d facility_single_schedules rows", len(bookings))

	// Scope the rate to the target day; earlier-date wins are reported as catch-up.
	sum.Total, sum.Booked, sum.Missed, sum.Catchup = summarizeDesired(idBySlot, allBooked, targetISO)
	sum.Tiers = tierStats(idBySlot, allBooked, prioBySlot, venueBySlot, targetISO)
	log.Printf("summary: booked %d / %d on target %s (%d missed, %d catch-up, %d pre-booked); search peak %d/%d concurrent",
		len(sum.Booked), sum.Total, targetISO, len(sum.Missed), len(sum.Catchup), preBooked, takeSearchesPeak(), searchConcurrencyCap())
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
