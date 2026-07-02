package booking

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"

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
// out, and on success returns the per-hour FacilityBooking rows to insert.
func finalize(ctx context.Context, sr searcher, dryRun bool, remark string, facilityIDByVenueSub map[string]int) ([]model.FacilityBooking, error) {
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
	if err != nil {
		return nil, fmt.Errorf("checkout: %w", err)
	}
	if !ok {
		return nil, nil
	}
	return bookingRowsFromCart(cart, facilityIDByVenueSub)
}

// activeFacilityIDsBySubVenue builds the sub-venue→id map used for the
// post-checkout write, from the reconciled facilities table (active reboks rows).
// Cart items carry only sub-venue, so the write keys on sub-venue.
func activeFacilityIDsBySubVenue(facs []model.Facility) map[string]int {
	m := make(map[string]int, len(facs))
	for _, f := range facs {
		if f.Active {
			m[f.SubVenue] = f.ID
		}
	}
	return m
}

// filterGroupsWithFacilityID returns a new map keeping only the groups whose
// SubVenue has an entry in idBySub (groups that can't be written even if
// booked are dropped), plus the total count of groups kept across all
// weekdays. Pure: no logging, no mutation of the input map.
func filterGroupsWithFacilityID(groupsByWeekday map[time.Weekday][]bookingGroup, idBySub map[string]int) (kept map[time.Weekday][]bookingGroup, total int) {
	kept = make(map[time.Weekday][]bookingGroup, len(groupsByWeekday))
	for wd, gs := range groupsByWeekday {
		var keptGroups []bookingGroup
		for _, g := range gs {
			if _, ok := idBySub[g.SubVenue]; ok {
				keptGroups = append(keptGroups, g)
			}
		}
		kept[wd] = keptGroups
		total += len(keptGroups)
	}
	return kept, total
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

	groupsByWeekday, err := LoadWeekdaySchedules(schedulesDir)
	if err != nil {
		return nil, fmt.Errorf("load schedules: %w", err)
	}

	// Facility-id map for the post-checkout write (from the reconciled table).
	facs, err := store.ListReboksFacilities(ctx)
	if err != nil {
		return nil, fmt.Errorf("list facilities: %w", err)
	}
	facilityIDByVenueSub := activeFacilityIDsBySubVenue(facs)

	// Drop groups whose sub-venue has no active facility id (can't be written
	// even if booked). Log each drop before handing off to the pure filter.
	for _, gs := range groupsByWeekday {
		for _, g := range gs {
			if _, ok := facilityIDByVenueSub[g.SubVenue]; !ok {
				log.Printf("  prewarm: %s: no facility id (not reconciled) — skipping group", g.SubVenue)
			}
		}
	}
	groupsByWeekday, total := filterGroupsWithFacilityID(groupsByWeekday, facilityIDByVenueSub)
	if total == 0 {
		return nil, fmt.Errorf("no active reboks schedule groups to fire")
	}

	now := time.Now()
	target := CalcTargetDate(now, s.BookingWindowDays)
	window := []time.Time{target} // single-date fire: only the newly-opened target date
	log.Printf("target=%s (single-date fire)", target.Format("2006-01-02"))

	// Precompute per-(date,group) shots off the hot path.
	shotsByISO, skipped := buildShots(groupsByWeekday, window, ix)
	for _, msg := range skipped {
		log.Printf("  prewarm: %s", msg)
	}

	// Clear a prior run's stale cart now (live only) — no reason to wait for fire.
	if !dryRun {
		if n, _ := c.ClearCart(); n > 0 {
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
	sem := semaphore.NewWeighted(int64(maxInt(1, s.SearchConcurrency)))
	for _, date := range window {
		iso := date.Format("2006-01-02")
		shots := shotsByISO[iso]
		if len(shots) == 0 {
			continue
		}
		fire := func(sh shot) {
			searchURL := reboks.BuildSearchURL(s, sh.IDs, sh.Human, sh.Human, c.CSRF())
			added, ferr := fireGroup(ctx, c, solver, searchURL, sh.Fallback, sh.Group.Hours, dryRun)
			if ferr != nil {
				log.Printf("  %s %s: %v", sh.Group.SubVenue, iso, ferr)
				return
			}
			if added {
				log.Printf("  %s %s: added", sh.Group.SubVenue, iso)
			}
		}

		// Solo-prime the first shot of EVERY date (serial) so a fresh captcha is
		// solved once before the burst — closes the lastSearchHTML race and lets
		// the burst ride the solved session.
		var wg sync.WaitGroup
		runOne := func(sh shot) {
			defer wg.Done()
			defer sem.Release(1)
			fire(sh)
		}
		fire(shots[0])
		for i := 1; i < len(shots); i++ {
			if err := sem.Acquire(ctx, 1); err != nil {
				log.Printf("  %s: acquire aborted: %v", iso, err)
				break
			}
			wg.Add(1)
			go runOne(shots[i])
		}
		wg.Wait()
	}

	// ================= CHECKOUT + WRITE (live only) =================
	remark := "booking"
	bookings, err := finalize(ctx, c, dryRun, remark, facilityIDByVenueSub)
	if err != nil {
		return nil, err
	}
	sum := &Summary{DryRun: dryRun, Target: target.Format("2006-01-02"), Dates: len(window)}
	if dryRun {
		log.Print("DRY RUN — no checkout, no DB write")
		return sum, nil
	}

	subByFacilityID := make(map[int]string, len(facilityIDByVenueSub))
	for sub, id := range facilityIDByVenueSub {
		subByFacilityID[id] = sub
	}
	for _, b := range bookings {
		if ierr := store.InsertBooking(ctx, b); ierr != nil {
			log.Printf("  insert booking facility=%d %s h=%d: %v", b.FacilityID, b.BookedDate.Format("2006-01-02"), b.Hour, ierr)
		}
		sum.Booked = append(sum.Booked, BookedSlot{
			SubVenue: subByFacilityID[b.FacilityID],
			Date:     b.BookedDate.Format("2006-01-02"),
			Hour:     b.Hour,
		})
	}
	log.Printf("wrote %d facility_bookings rows", len(bookings))

	sum.Total, sum.Missed = summarizeScheduledByWeekday(groupsByWeekday, window, sum.Booked)
	log.Printf("summary: booked %d / %d scheduled (%d missed)", len(sum.Booked), sum.Total, len(sum.Missed))
	return sum, nil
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

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
