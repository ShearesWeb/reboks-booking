package booking

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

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
		{SubVenue: "Stadium Field 1", ReboksActivity: "Stadium Field No 1 (Halls/RCs)", Priority: 0, Hours: map[int]bool{19: true}},
	}
	// Simulate the per-date fire over a 2-date window in dry-run.
	for di := 0; di < 2; di++ {
		for _, g := range groups {
			added, err := fireGroup(context.Background(), f, noopSolver{}, "/search", "fallback", g.Hours, true)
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

func TestActiveFacilityIDsBySubVenue_onlyActiveKeyedBySubVenue(t *testing.T) {
	facs := []model.Facility{
		{ID: 1, Venue: "UTown", SubVenue: "Stadium Field 1", Active: true},
		{ID: 2, Venue: "UTown", SubVenue: "Stadium Field 2", Active: false},
		{ID: 3, Venue: "Kent Ridge", SubVenue: "Court A", Active: true},
	}
	got := activeFacilityIDsBySubVenue(facs)
	want := map[string]int{"Stadium Field 1": 1, "Court A": 3}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if _, ok := got["Stadium Field 2"]; ok {
		t.Fatal("inactive facility's sub-venue leaked into map")
	}
}

func TestActiveFacilityIDsBySubVenue_empty(t *testing.T) {
	got := activeFacilityIDsBySubVenue(nil)
	if len(got) != 0 {
		t.Fatalf("got %+v, want empty map", got)
	}
}

func TestPrimeKeepaliveShot_returnsFirstShotOfNewestOpenDate(t *testing.T) {
	target := time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC)
	d25 := time.Date(2026, 8, 25, 0, 0, 0, 0, time.UTC)
	d26 := time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC)
	window := []time.Time{d25, d26, target}
	shot25a := shot{ISO: "2026-08-25", Human: "first-25"}
	shot25b := shot{ISO: "2026-08-25", Human: "second-25"}
	shot26 := shot{ISO: "2026-08-26", Human: "first-26"}
	shotsByISO := map[string][]shot{
		"2026-08-25": {shot25a, shot25b},
		"2026-08-26": {shot26},
		// target date has shots too, but must be skipped — it opens at fire time.
		"2026-08-27": {{ISO: "2026-08-27", Human: "target"}},
	}

	got, ok := primeKeepaliveShot(window, target, shotsByISO)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if !reflect.DeepEqual(got, shot26) {
		t.Fatalf("got %+v, want newest-before-target's first shot %+v", got, shot26)
	}
}

func TestPrimeKeepaliveShot_skipsDatesWithNoShots(t *testing.T) {
	target := time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC)
	d25 := time.Date(2026, 8, 25, 0, 0, 0, 0, time.UTC)
	d26 := time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC)
	window := []time.Time{d25, d26, target}
	shot25 := shot{ISO: "2026-08-25", Human: "only-25"}
	shotsByISO := map[string][]shot{
		"2026-08-25": {shot25},
		// 2026-08-26 has no shots — must fall through to 25.
	}

	got, ok := primeKeepaliveShot(window, target, shotsByISO)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if !reflect.DeepEqual(got, shot25) {
		t.Fatalf("got %+v, want %+v", got, shot25)
	}
}

func TestPrimeKeepaliveShot_noOpenDateHasShots(t *testing.T) {
	target := time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC)
	d25 := time.Date(2026, 8, 25, 0, 0, 0, 0, time.UTC)
	d26 := time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC)
	window := []time.Time{d25, d26, target}
	shotsByISO := map[string][]shot{
		// Only the target date has shots — not eligible (must be strictly before target).
		"2026-08-27": {{ISO: "2026-08-27"}},
	}

	_, ok := primeKeepaliveShot(window, target, shotsByISO)
	if ok {
		t.Fatal("ok = true, want false when no open date has shots")
	}
}

func TestFilterGroupsWithFacilityID_keepsOnlyGroupsWithID(t *testing.T) {
	groupsByWeekday := map[time.Weekday][]bookingGroup{
		time.Monday: {
			{SubVenue: "Stadium Field 1"},
			{SubVenue: "Unreconciled Court"},
		},
		time.Tuesday: {
			{SubVenue: "Court A"},
		},
	}
	idBySub := map[string]int{"Stadium Field 1": 1, "Court A": 3}

	kept, total := filterGroupsWithFacilityID(groupsByWeekday, idBySub)

	if total != 2 {
		t.Fatalf("total = %d, want 2", total)
	}
	if len(kept[time.Monday]) != 1 || kept[time.Monday][0].SubVenue != "Stadium Field 1" {
		t.Fatalf("Monday groups = %+v, want only Stadium Field 1", kept[time.Monday])
	}
	if len(kept[time.Tuesday]) != 1 || kept[time.Tuesday][0].SubVenue != "Court A" {
		t.Fatalf("Tuesday groups = %+v, want only Court A", kept[time.Tuesday])
	}
}

func TestFilterGroupsWithFacilityID_dropsAllYieldsZeroTotal(t *testing.T) {
	groupsByWeekday := map[time.Weekday][]bookingGroup{
		time.Monday: {{SubVenue: "Not Reconciled"}},
	}
	kept, total := filterGroupsWithFacilityID(groupsByWeekday, map[string]int{})

	if total != 0 {
		t.Fatalf("total = %d, want 0", total)
	}
	if len(kept[time.Monday]) != 0 {
		t.Fatalf("Monday groups = %+v, want empty", kept[time.Monday])
	}
}

func TestFilterGroupsWithFacilityID_emptyInput(t *testing.T) {
	kept, total := filterGroupsWithFacilityID(map[time.Weekday][]bookingGroup{}, map[string]int{})
	if total != 0 {
		t.Fatalf("total = %d, want 0", total)
	}
	if len(kept) != 0 {
		t.Fatalf("kept = %+v, want empty", kept)
	}
}
