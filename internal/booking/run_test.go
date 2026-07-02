package booking

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestFinalize_dryRunSkipsCheckoutAndClear(t *testing.T) {
	f := &fakeSearcher{searchHTML: oneRowSearchHTML}
	rows, err := finalize(context.Background(), f, true /*dryRun*/, "remark", map[string]int{})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if rows != nil {
		t.Fatalf("dry-run produced %d booking rows, want nil", len(rows))
	}
	if n := atomic.LoadInt32(&f.clearCalls); n != 0 {
		t.Fatalf("dry-run called ClearCart %d times, want 0", n)
	}
	if n := atomic.LoadInt32(&f.cartCalls); n != 0 {
		t.Fatalf("dry-run called GetCart %d times, want 0", n)
	}
	if n := atomic.LoadInt32(&f.checkoutN); n != 0 {
		t.Fatalf("dry-run called Checkout %d times, want 0", n)
	}
}

func TestFinalize_liveCheckoutBuildsBookingRows(t *testing.T) {
	f := &checkoutSearcher{
		fakeSearcher: fakeSearcher{},
		cart: []model.CartItem{
			{SubVenue: "Stadium Field 1", Date: "2026-08-25", TimeFrom: "7:00 PM", TimeTo: "8:00 PM"},
		},
		ok: true,
	}
	rows, err := finalize(context.Background(), f, false /*dryRun*/, "remark", map[string]int{"Stadium Field 1": 1})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(rows) != 1 || rows[0].FacilityID != 1 || rows[0].Hour != 19 {
		t.Fatalf("rows = %+v, want one facility 1 hour 19", rows)
	}
	if atomic.LoadInt32(&f.checkoutN) != 1 {
		t.Fatal("Checkout not called once in live mode")
	}
}

func TestFinalize_liveCheckoutFailureNoRows(t *testing.T) {
	f := &checkoutSearcher{
		fakeSearcher: fakeSearcher{},
		cart:         []model.CartItem{{SubVenue: "Stadium Field 1", Date: "2026-08-25", TimeFrom: "7:00 PM", TimeTo: "8:00 PM"}},
		ok:           false, // checkout fails
	}
	rows, err := finalize(context.Background(), f, false, "remark", map[string]int{"Stadium Field 1": 1})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if rows != nil {
		t.Fatalf("checkout failure still produced %d rows", len(rows))
	}
}

// checkoutSearcher returns a fixed cart and a configurable checkout result.
type checkoutSearcher struct {
	fakeSearcher
	cart []model.CartItem
	ok   bool
}

func (c *checkoutSearcher) GetCart() ([]model.CartItem, error) {
	atomic.AddInt32(&c.cartCalls, 1)
	return c.cart, nil
}
func (c *checkoutSearcher) Checkout(remark string) (bool, error) {
	atomic.AddInt32(&c.checkoutN, 1)
	return c.ok, nil
}

func TestDryRunFireThenFinalize_zeroMutations(t *testing.T) {
	f := &checkoutSearcher{fakeSearcher: fakeSearcher{searchHTML: oneRowSearchHTML}, ok: true}
	groups := []bookingGroup{
		{FacilityID: 1, SubVenue: "Stadium Field 1", ReboksActivity: "Stadium Field No 1 (Halls/RCs)", Priority: 0, Hours: map[int]bool{19: true}},
	}
	// Simulate the per-date fire over a 2-date window in dry-run.
	for di := 0; di < 2; di++ {
		for _, g := range groups {
			_, _, added, err := fireGroup(context.Background(), f, noopSolver{}, "/search", "fallback", g.Hours, true)
			if err != nil {
				t.Fatalf("fireGroup err: %v", err)
			}
			if added {
				t.Fatal("dry-run fireGroup reported added")
			}
		}
	}
	rows, err := finalize(context.Background(), f, true, "remark", map[string]int{"Stadium Field 1": 1})
	if err != nil {
		t.Fatalf("finalize err: %v", err)
	}
	if rows != nil {
		t.Fatalf("dry-run produced %d rows", len(rows))
	}
	if atomic.LoadInt32(&f.addCalls)+atomic.LoadInt32(&f.cartCalls)+atomic.LoadInt32(&f.clearCalls)+atomic.LoadInt32(&f.checkoutN) != 0 {
		t.Fatalf("dry-run mutated server state: add=%d cart=%d clear=%d checkout=%d",
			f.addCalls, f.cartCalls, f.clearCalls, f.checkoutN)
	}
}
