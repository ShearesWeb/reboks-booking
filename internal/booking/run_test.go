package booking

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestFinalize_dryRunSkipsCheckoutAndClear(t *testing.T) {
	f := &fakeSearcher{searchHTML: oneRowSearchHTML}
	rows, err := finalize(context.Background(), f, true /*dryRun*/, "remark", map[slotKey]int{})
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
	idBySlot := map[slotKey]int{{sub: "Stadium Field 1", date: "2026-08-25", hour: 19}: 1}
	rows, err := finalize(context.Background(), f, false /*dryRun*/, "remark", idBySlot)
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

func TestFinalize_liveCheckoutFailureIsErrorAfterRetry(t *testing.T) {
	f := &checkoutSearcher{
		fakeSearcher: fakeSearcher{},
		cart:         []model.CartItem{{SubVenue: "Stadium Field 1", Date: "2026-08-25", TimeFrom: "7:00 PM", TimeTo: "8:00 PM"}},
		ok:           false, // checkout never reaches the success page
	}
	idBySlot := map[slotKey]int{{sub: "Stadium Field 1", date: "2026-08-25", hour: 19}: 1}
	rows, err := finalize(context.Background(), f, false, "remark", idBySlot)
	if err == nil {
		t.Fatal("checkout failure with a non-empty cart must be an error (slots were secured then lost)")
	}
	if rows != nil {
		t.Fatalf("checkout failure still produced %d rows", len(rows))
	}
	// One retry: soft failure is attempted twice before giving up.
	if n := atomic.LoadInt32(&f.checkoutN); n != 2 {
		t.Fatalf("Checkout called %d times, want 2 (initial + one retry)", n)
	}
}

// checkoutSearcher returns a fixed cart and a configurable checkout result.
type checkoutSearcher struct {
	fakeSearcher
	cart      []model.CartItem
	ok        bool
	gotRemark string
}

func (c *checkoutSearcher) GetCart() ([]model.CartItem, error) {
	atomic.AddInt32(&c.cartCalls, 1)
	return c.cart, nil
}

// PruneCartExcept filters the fake cart in place, mirroring the real client so
// finalize's pre-checkout pruning is exercised end-to-end.
func (c *checkoutSearcher) PruneCartExcept(keep func(model.CartItem) bool) (int, error) {
	var kept []model.CartItem
	pruned := 0
	for _, it := range c.cart {
		if keep(it) {
			kept = append(kept, it)
		} else {
			pruned++
		}
	}
	c.cart = kept
	return pruned, nil
}
func (c *checkoutSearcher) Checkout(remark string) (bool, error) {
	atomic.AddInt32(&c.checkoutN, 1)
	c.gotRemark = remark
	return c.ok, nil
}

func TestFinalize_passesCheckoutRemark(t *testing.T) {
	f := &checkoutSearcher{
		fakeSearcher: fakeSearcher{},
		cart:         []model.CartItem{{SubVenue: "Stadium Field 1", Date: "2026-08-25", TimeFrom: "7:00 PM", TimeTo: "8:00 PM"}},
		ok:           true,
	}
	idBySlot := map[slotKey]int{{sub: "Stadium Field 1", date: "2026-08-25", hour: 19}: 1}
	if _, err := finalize(context.Background(), f, false, checkoutRemark, idBySlot); err != nil {
		t.Fatalf("err: %v", err)
	}
	if f.gotRemark != "Sheares Hall Trainings" {
		t.Fatalf("checkout remark = %q, want %q", f.gotRemark, "Sheares Hall Trainings")
	}
}

func TestFinalize_prunesUnintendedCartItemBeforeCheckout(t *testing.T) {
	// The cart holds an intended slot (Stadium Field 1 @ 19:00) plus a
	// positional-race stray (Outdoor Handball Court 2 @ 07:00) that idBySlot never
	// scheduled. finalize must prune the stray so it is neither booked nor
	// recorded, and record only the intended one.
	f := &checkoutSearcher{
		fakeSearcher: fakeSearcher{},
		cart: []model.CartItem{
			{SubVenue: "Stadium Field 1", Date: "2026-09-14", TimeFrom: "19:00:00", TimeTo: "20:00:00"},
			{SubVenue: "Outdoor Handball Court 2", Date: "2026-09-14", TimeFrom: "07:00:00", TimeTo: "08:00:00"},
		},
		ok: true,
	}
	idBySlot := map[slotKey]int{{sub: "Stadium Field 1", date: "2026-09-14", hour: 19}: 1}
	rows, err := finalize(context.Background(), f, false, "remark", idBySlot)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(rows) != 1 || rows[0].FacilityID != 1 || rows[0].Hour != 19 {
		t.Fatalf("rows = %+v, want only the Stadium Field 1 @19 row (handball pruned)", rows)
	}
	for _, it := range f.cart {
		if it.SubVenue == "Outdoor Handball Court 2" {
			t.Fatal("handball 07:00 item was not pruned from the cart before checkout")
		}
	}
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
			if len(added) != 0 {
				t.Fatal("dry-run fireGroup reported added hours")
			}
		}
	}
	rows, err := finalize(context.Background(), f, true, "remark", map[slotKey]int{})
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

func TestFacilityIDsByVenueSub_venueQualified(t *testing.T) {
	facs := []model.Facility{
		{ID: 1, Venue: "UTown", SubVenue: "Stadium Field 1"},
		{ID: 2, Venue: "UTown", SubVenue: "Stadium Field 2"},
		{ID: 3, Venue: "Kent Ridge", SubVenue: "Court A"},
		// Same sub-venue name under a different venue must get its own key
		// (real catalog case: identical swimming-lane names under two pools).
		{ID: 4, Venue: "Kent Ridge Indoor", SubVenue: "Court A"},
	}
	got := facilityIDsByVenueSub(facs)
	want := map[string]int{
		venueSubKey("UTown", "Stadium Field 1"):     1,
		venueSubKey("UTown", "Stadium Field 2"):     2,
		venueSubKey("Kent Ridge", "Court A"):        3,
		venueSubKey("Kent Ridge Indoor", "Court A"): 4,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestActiveFacilityIDsByVenueSub_empty(t *testing.T) {
	got := facilityIDsByVenueSub(nil)
	if len(got) != 0 {
		t.Fatalf("got %+v, want empty map", got)
	}
}

func TestBuildSlotFacilityMap_ambiguousSlotIsError(t *testing.T) {
	idByVenueSub := map[string]int{
		venueSubKey("Indoor Pool", "Swimming Lane 4"):  10,
		venueSubKey("Outdoor Pool", "Swimming Lane 4"): 20,
	}
	shotsByISO := map[string][]shot{
		"2026-09-12": {
			{Group: bookingGroup{Venue: "Indoor Pool", SubVenue: "Swimming Lane 4"}, Wanted: map[int]bool{19: true}},
			{Group: bookingGroup{Venue: "Outdoor Pool", SubVenue: "Swimming Lane 4"}, Wanted: map[int]bool{19: true}},
		},
	}
	if _, err := buildSlotFacilityMap(shotsByISO, idByVenueSub); err == nil {
		t.Fatal("same (sub,date,hour) under two venues must be a hard error — cart items cannot be attributed")
	}
	// Different hours do not collide.
	shotsByISO["2026-09-12"][1].Wanted = map[int]bool{20: true}
	m, err := buildSlotFacilityMap(shotsByISO, idByVenueSub)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if m[slotKey{sub: "Swimming Lane 4", date: "2026-09-12", hour: 19}] != 10 ||
		m[slotKey{sub: "Swimming Lane 4", date: "2026-09-12", hour: 20}] != 20 {
		t.Fatalf("map = %+v, want hour 19 -> 10, hour 20 -> 20", m)
	}
}

func TestOpenPrimeShot_primesOnTargetMinusOne(t *testing.T) {
	// Catalog resolves ids for (V, S, A).
	cat := &model.Catalog{Venues: []model.CatalogVenue{{
		Venue: "V",
		SubVenues: []model.CatalogSubVenue{{
			SubVenue:   "S",
			Activities: []model.CatalogActivity{{Activity: "A", ActivityID: "1", VenueID: "2", SubVenueID: "3"}},
		}},
	}}}
	ix := config.NewCatalogIndex(cat)
	target := time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC) // Thursday → target-1 = Wednesday 08-26
	byDay := map[time.Weekday][]bookingGroup{
		time.Wednesday: {{Venue: "V", SubVenue: "S", ReboksActivity: "A", Priority: 1, Hours: map[int]bool{19: true}}},
	}

	got, ok := openPrimeShot(byDay, target, ix)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if got.ISO != "2026-08-26" {
		t.Fatalf("prime ISO = %s, want 2026-08-26 (target-1)", got.ISO)
	}
	if got.IDs.ActivityID != "1" || got.Group.SubVenue != "S" || got.Fallback == "" || got.Human == "" {
		t.Fatalf("prime shot = %+v, want resolved (V/S/A) with fallback+human", got)
	}
}

func TestOpenPrimeShot_falseWhenNothingResolves(t *testing.T) {
	target := time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC) // target-1 = Wednesday
	group := bookingGroup{Venue: "V", SubVenue: "S", ReboksActivity: "A", Hours: map[int]bool{19: true}}

	// Catalog empty → no ids resolve → ok=false even though the weekday has a group.
	emptyIx := config.NewCatalogIndex(&model.Catalog{})
	if _, ok := openPrimeShot(map[time.Weekday][]bookingGroup{time.Wednesday: {group}}, target, emptyIx); ok {
		t.Fatal("ok = true, want false when catalog resolves nothing")
	}
	// No groups on target-1's weekday → ok=false.
	if _, ok := openPrimeShot(map[time.Weekday][]bookingGroup{}, target, emptyIx); ok {
		t.Fatal("ok = true, want false when no groups that weekday")
	}
}

func TestFilterGroupsWithFacilityID_keepsOnlyGroupsWithID(t *testing.T) {
	groupsByWeekday := map[time.Weekday][]bookingGroup{
		time.Monday: {
			{Venue: "UTown", SubVenue: "Stadium Field 1"},
			{Venue: "UTown", SubVenue: "Unreconciled Court"},
		},
		time.Tuesday: {
			{Venue: "Kent Ridge", SubVenue: "Court A"},
		},
	}
	idBySub := map[string]int{
		venueSubKey("UTown", "Stadium Field 1"): 1,
		venueSubKey("Kent Ridge", "Court A"):    3,
	}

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
		time.Monday: {{Venue: "V", SubVenue: "Not Reconciled"}},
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

func TestFireDate_firesEveryShotExactlyOnce(t *testing.T) {
	var mu sync.Mutex
	calls := map[string]int{}
	fire := func(sh shot) bool {
		mu.Lock()
		calls[sh.Group.SubVenue]++
		mu.Unlock()
		return true // all resolve
	}
	shots := []shot{
		{ISO: "2026-09-21", Group: bookingGroup{SubVenue: "P", Priority: 0}},
		{ISO: "2026-09-21", Group: bookingGroup{SubVenue: "A", Priority: 1}},
		{ISO: "2026-09-21", Group: bookingGroup{SubVenue: "B", Priority: 2}},
	}
	q := newRetryQueue(context.Background(), 8, "2026-09-21", fire)
	fireDate(shots, fire, q)
	q.Drain()
	for _, name := range []string{"P", "A", "B"} {
		if calls[name] != 1 {
			t.Fatalf("shot %s fired %d times, want 1", name, calls[name])
		}
	}
}

func TestFireDate_primeNotSerialRetried(t *testing.T) {
	// A prime that fails must fire ONCE synchronously (old code retried it up to
	// maxShotRetries with backoff). Freeze backoff so the async retry can't fire
	// during the assert.
	oldBase := retryBackoffBase
	retryBackoffBase = time.Hour
	defer func() { retryBackoffBase = oldBase }()

	var mu sync.Mutex
	calls := map[string]int{}
	fire := func(sh shot) bool {
		mu.Lock()
		calls[sh.Group.SubVenue]++
		mu.Unlock()
		return sh.Group.SubVenue != "PrimeFail"
	}
	shots := []shot{
		{ISO: "2026-09-20", Group: bookingGroup{SubVenue: "PrimeFail", Priority: 0}}, // catch-up date so maxRetries=3
		{ISO: "2026-09-20", Group: bookingGroup{SubVenue: "A", Priority: 1}},
	}
	q := newRetryQueue(context.Background(), 8, "2026-09-21", fire)
	fireDate(shots, fire, q)
	mu.Lock()
	defer mu.Unlock()
	if calls["PrimeFail"] != 1 {
		t.Fatalf("prime fired %d times, want 1 (no serial retry)", calls["PrimeFail"])
	}
}

func TestRetryQueue_targetDateNoRetryCatchupKeepsLadder(t *testing.T) {
	q := &retryQueue{targetISO: "2026-09-21"}
	target := shot{ISO: "2026-09-21"}
	catchup := shot{ISO: "2026-09-20"}

	if got := q.maxRetriesFor(target); got != 0 {
		t.Fatalf("target maxRetries = %d, want 0 (contested date skips the 0%%-effective retry)", got)
	}
	if got := q.maxRetriesFor(catchup); got != maxShotRetries {
		t.Fatalf("catch-up maxRetries = %d, want %d", got, maxShotRetries)
	}
	if got := q.backoffFor(0, target); got != 0 {
		t.Fatalf("target backoff = %v, want 0 (immediate)", got)
	}
	if got := q.backoffFor(0, catchup); got != retryBackoff(1) {
		t.Fatalf("catch-up backoff = %v, want %v", got, retryBackoff(1))
	}
}

func TestCollectMissedShots_onlyUnresolved(t *testing.T) {
	shotsByISO := map[string][]shot{
		"2026-10-27": {
			{Group: bookingGroup{SubVenue: "Booked"}, Wanted: map[int]bool{}},                      // fully secured
			{Group: bookingGroup{SubVenue: "MissedOne"}, Wanted: map[int]bool{19: true}},           // still wants 19
			{Group: bookingGroup{SubVenue: "MissedTwo"}, Wanted: map[int]bool{20: true, 21: true}}, // wants 20,21
		},
	}
	missed := collectMissedShots(shotsByISO)
	if len(missed) != 2 {
		t.Fatalf("got %d missed, want 2 (only shots with a non-empty Wanted)", len(missed))
	}
	got := map[string]bool{}
	for _, sh := range missed {
		got[sh.Group.SubVenue] = true
	}
	if !got["MissedOne"] || !got["MissedTwo"] || got["Booked"] {
		t.Fatalf("missed set = %v, want MissedOne+MissedTwo only (Booked excluded)", got)
	}
}

// TestSecondPass_reFiresMissesAndChecksOut simulates the window flip: the first wave
// missed tennis (it's in `missed`), the re-search now finds it, and secondPass carts
// it and checks out separately — the fix for the flip-race that lost tennis.
func TestSecondPass_reFiresMissesAndChecksOut(t *testing.T) {
	f := &checkoutSearcher{fakeSearcher: fakeSearcher{}, ok: true} // cart starts empty
	missed := []shot{{
		ISO:    "2026-10-27",
		Group:  bookingGroup{SubVenue: "Tennis Court 6", Venue: "Kent Ridge - Outdoor Tennis Courts"},
		Wanted: map[int]bool{19: true},
	}}
	idBySlot := map[slotKey]int{{sub: "Tennis Court 6", date: "2026-10-27", hour: 19}: 6}
	fired := 0
	fireShot := func(sh shot) bool {
		fired++
		f.cart = append(f.cart, model.CartItem{SubVenue: "Tennis Court 6", Date: "2026-10-27", TimeFrom: "7:00 PM", TimeTo: "8:00 PM"})
		delete(sh.Wanted, 19)
		return true
	}
	rows, err := secondPass(context.Background(), f, missed, fireShot, "remark", idBySlot)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if fired != 1 {
		t.Fatalf("fireShot called %d times, want 1 (every miss re-fired)", fired)
	}
	if n := atomic.LoadInt32(&f.checkoutN); n != 1 {
		t.Fatalf("second checkout called %d times, want 1", n)
	}
	if len(rows) != 1 || rows[0].FacilityID != 6 || rows[0].Hour != 19 {
		t.Fatalf("rows = %+v, want one Tennis Court 6 @19 row", rows)
	}
}

func TestSecondPass_noMissesIsNoOp(t *testing.T) {
	f := &checkoutSearcher{fakeSearcher: fakeSearcher{}, ok: true}
	rows, err := secondPass(context.Background(), f, nil /*no misses*/, func(shot) bool { return true }, "remark", map[slotKey]int{})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if rows != nil {
		t.Fatalf("no misses produced %d rows, want none", len(rows))
	}
	if n := atomic.LoadInt32(&f.checkoutN) + atomic.LoadInt32(&f.clearCalls); n != 0 {
		t.Fatalf("no misses touched the server (checkout+clear = %d), want 0", n)
	}
}
