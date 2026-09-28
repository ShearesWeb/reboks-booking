package booking

import (
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func hourSet(hs ...int) map[int]bool {
	m := make(map[int]bool, len(hs))
	for _, h := range hs {
		m[h] = true
	}
	return m
}

// Regression: 2026-09-26. The stadium after-hours add returned OK, so fireShot
// crossed 21 and 22 off its Wanted; the pre-checkout prune then deleted what the
// add had actually put in the cart, and the second pass skipped the shot because
// its Wanted was already empty. The real 21:00-23:00 slots stayed free and were
// never retried. An hour only counts as secured once checkout books it.
func TestRequeueUncheckedOut_restoresHoursLostAfterAdd(t *testing.T) {
	const iso = "2026-11-27"
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, sgt())

	daytime := shot{ISO: iso, Group: bookingGroup{SubVenue: "Stadium Field 1", ReboksActivity: "Stadium Field No 1 (Halls/RCs)", Hours: hourSet(16, 17, 18, 19, 20)},
		Wanted: hourSet(16, 17, 18, 19, 20)} // nothing was available: untouched
	afterHours := shot{ISO: iso, Group: bookingGroup{SubVenue: "Stadium Field 1", ReboksActivity: "Field No 1 (Halls/RCs) - After Hours (Start 9.30pm", Hours: hourSet(21, 22)},
		Wanted: hourSet()} // add returned OK: crossed off, then pruned before checkout
	tennis := shot{ISO: iso, Group: bookingGroup{SubVenue: "Tennis Court 10", ReboksActivity: "Tennis Court 1 to 13 (Halls/RCs)", Hours: hourSet(19, 20)},
		Wanted: hourSet()} // added AND checked out

	shotsByISO := map[string][]shot{iso: {daytime, afterHours, tennis}}
	idBySlot := map[slotKey]int{}
	for h := 16; h <= 22; h++ {
		idBySlot[slotKey{sub: "Stadium Field 1", date: iso, hour: h}] = 10
	}
	idBySlot[slotKey{sub: "Tennis Court 10", date: iso, hour: 19}] = 20
	idBySlot[slotKey{sub: "Tennis Court 10", date: iso, hour: 20}] = 20
	checkedOut := []model.FacilitySingleSchedule{
		{FacilityID: 20, Date: day, Hour: 19},
		{FacilityID: 20, Date: day, Hour: 20},
	}

	n := requeueUncheckedOut(shotsByISO, idBySlot, checkedOut)

	if n != 2 {
		t.Fatalf("re-queued %d hour(s), want 2 (stadium 21,22)", n)
	}
	if got := afterHours.Wanted; len(got) != 2 || !got[21] || !got[22] {
		t.Fatalf("after-hours Wanted = %v, want {21,22}", got)
	}
	if got := daytime.Wanted; len(got) != 5 || got[21] || got[22] {
		t.Fatalf("daytime Wanted = %v, want its own 16-20 only (hours must go back to the shot that owns them)", got)
	}
	if len(tennis.Wanted) != 0 {
		t.Fatalf("tennis Wanted = %v, want empty (it checked out)", tennis.Wanted)
	}
	missed := collectMissedShots(shotsByISO)
	var found bool
	for _, sh := range missed {
		if sh.Group.ReboksActivity == afterHours.Group.ReboksActivity {
			found = true
		}
	}
	if !found {
		t.Fatal("second pass would skip the stadium after-hours shot")
	}
}

// Hours collate dropped as already booked are absent from idBySlot and must not
// be re-queued: they are already ours.
func TestRequeueUncheckedOut_ignoresPreBookedHours(t *testing.T) {
	const iso = "2026-11-27"
	sh := shot{ISO: iso, Group: bookingGroup{SubVenue: "Squash Court 1", Hours: hourSet(17, 18)},
		Wanted: hourSet()}
	idBySlot := map[slotKey]int{{sub: "Squash Court 1", date: iso, hour: 18}: 30} // 17 was pre-booked

	n := requeueUncheckedOut(map[string][]shot{iso: {sh}}, idBySlot, nil)

	if n != 1 || !sh.Wanted[18] || sh.Wanted[17] {
		t.Fatalf("re-queued %d, Wanted=%v; want only 18", n, sh.Wanted)
	}
}

// Run's second-pass input: what the first pass actually failed to book, which
// includes hours that were added but did not survive checkout.
func TestMissedAfterCheckout_includesShotLostAtCheckout(t *testing.T) {
	const iso = "2026-11-27"
	lost := shot{ISO: iso, Group: bookingGroup{SubVenue: "Stadium Field 1", Hours: hourSet(21, 22)}, Wanted: hourSet()}
	idBySlot := map[slotKey]int{
		{sub: "Stadium Field 1", date: iso, hour: 21}: 10,
		{sub: "Stadium Field 1", date: iso, hour: 22}: 10,
	}

	missed := missedAfterCheckout(map[string][]shot{iso: {lost}}, idBySlot, nil)

	if len(missed) != 1 || !missed[0].Wanted[21] || !missed[0].Wanted[22] {
		t.Fatalf("missed = %+v, want the stadium shot re-wanting 21 and 22", missed)
	}
}
