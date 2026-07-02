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

// finalize runs the post-fire step. In dry-run it is a strict no-op (no GetCart,
// no Checkout, no ClearCart, no DB rows) — fixing the TS bug where the live cart
// was cleared before the dry-run guard. In live mode it reads the cart, checks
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

// Run is the live-fire orchestration. Pre-warm is assumed done by the caller for
// auth (cookies already on c); here we SelectGroup + InitExclusiveSession, read
// and group schedules, wait for fire, then prime-then-burst per window date.
func Run(ctx context.Context, store *db.Store, c *reboks.Client, s config.Settings, ix *config.CatalogIndex, solver notify.CaptchaSolver, dryRun bool) (*Summary, error) {
	// --- PRE-WARM ---
	if err := c.SelectGroup(s.GroupSID); err != nil {
		return nil, fmt.Errorf("select group: %w", err)
	}
	if err := c.InitExclusiveSession(); err != nil {
		return nil, fmt.Errorf("init exclusive session: %w", err)
	}

	rows, err := store.ReadSchedules(ctx)
	if err != nil {
		return nil, fmt.Errorf("read schedules: %w", err)
	}
	groups := groupSchedules(rows)
	if len(groups) == 0 {
		return nil, fmt.Errorf("no active reboks schedules to fire")
	}

	// facility id lookup by sub-venue, for the post-checkout FB write.
	facilityIDByVenueSub := map[string]int{}
	for _, g := range groups {
		facilityIDByVenueSub[g.SubVenue] = g.FacilityID
	}

	now := time.Now()
	target := CalcTargetDate(now, s.BookingWindowDays)
	window := EnumerateDateWindow(target, s.BookingRangeDays)
	log.Printf("target=%s window=%d dates", target.Format("2006-01-02"), len(window))

	// --- WAIT FOR FIRE ---
	stop := startKeepalive(ctx, c, s.KeepaliveIntervalSeconds)
	defer stop()
	WaitUntil(ctx, FireTimestamp(now, s.FireTime))
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// --- CLEAR STALE CART (live only; dry-run never mutates server state) ---
	if !dryRun {
		if n, _ := c.ClearCart(); n > 0 {
			log.Printf("cleared %d stale cart items", n)
		}
	}

	// --- FIRE: per date, prime-then-burst across groups ---
	log.Print("=== FIRING ===")
	sem := semaphore.NewWeighted(int64(maxInt(1, s.SearchConcurrency)))
	for di, date := range window {
		human := reboks.FormatDateHuman(date)
		iso := date.Format("2006-01-02")
		fire := func(g bookingGroup) {
			ids, ok := ix.Lookup(g.Venue, g.SubVenue, g.ReboksActivity)
			if !ok {
				log.Printf("  %s %s: no catalog ids for activity %q — skipping", g.SubVenue, iso, g.ReboksActivity)
				return
			}
			searchURL := reboks.BuildSearchURL(s, ids, human, human, c.CSRF())
			fallback := reboks.BuildParams(ids, iso, iso)
			found, matched, added, ferr := fireGroup(ctx, c, solver, searchURL, fallback, g.Hours, dryRun)
			if ferr != nil {
				log.Printf("  %s %s: %v", g.SubVenue, iso, ferr)
				return
			}
			log.Printf("  %s %s: found=%d matched=%d added=%t", g.SubVenue, iso, found, matched, added)
		}

		// First date: solo prime (one search via the shared solver) before the
		// burst, so exactly one captcha photo goes out and the burst rides the
		// solved session. Later dates: straight burst.
		var wg sync.WaitGroup
		runOne := func(g bookingGroup) {
			defer wg.Done()
			defer sem.Release(1)
			fire(g)
		}
		start := 0
		if di == 0 && len(groups) > 1 {
			fire(groups[0]) // solo prime, blocking
			start = 1
		}
		for i := start; i < len(groups); i++ {
			if err := sem.Acquire(ctx, 1); err != nil {
				break
			}
			wg.Add(1)
			go runOne(groups[i])
		}
		wg.Wait()
	}

	// --- CHECKOUT + WRITE (live only) ---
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

	// Invert the sub-venue→id map so the summary can name each secured slot.
	subByFacilityID := make(map[int]string, len(facilityIDByVenueSub))
	for sub, id := range facilityIDByVenueSub {
		subByFacilityID[id] = sub
	}
	var allBooked []BookedSlot
	for _, b := range bookings {
		if ierr := store.InsertBooking(ctx, b); ierr != nil {
			log.Printf("  insert booking facility=%d %s h=%d: %v", b.FacilityID, b.BookedDate.Format("2006-01-02"), b.Hour, ierr)
		}
		allBooked = append(allBooked, BookedSlot{
			SubVenue: subByFacilityID[b.FacilityID],
			Date:     b.BookedDate.Format("2006-01-02"),
			Hour:     b.Hour,
		})
	}
	log.Printf("wrote %d facility_bookings rows", len(bookings))

	// Scope the success rate to the booking day (target); slots on the earlier
	// window dates are reported as released-slot catches, not counted in the rate.
	sum.Total, sum.Booked, sum.Missed, sum.Released = summarizeScheduled(groups, target, allBooked)
	log.Printf("summary: booked %d / %d on %s (%d missed, %d released)",
		len(sum.Booked), sum.Total, sum.Target, len(sum.Missed), len(sum.Released))
	return sum, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
