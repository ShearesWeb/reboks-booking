package booking

import (
	"fmt"
	"testing"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/model"
)

func TestInWindowRows_keepsOnlySlotsWhoseStartHourIsWanted(t *testing.T) {
	slots := []slotFixture{
		{Row: 1, From: "19:00", To: "20:00"},
		{Row: 2, From: "20:00", To: "21:00"},
		{Row: 3, From: "9:30 PM", To: "10:30 PM"}, // 21:30, not on the hour -> dropped
		{Row: 4, From: "7:00 AM", To: "8:00 AM"},  // 7:00, not wanted -> dropped
	}
	wanted := map[int]bool{19: true, 20: true, 21: true}
	got := inWindowRows(toModelSlots(slots), wanted)
	if len(got) != 2 {
		t.Fatalf("kept %d slots, want 2: %+v", len(got), got)
	}
	if got[0].RowNum != 1 || got[1].RowNum != 2 {
		t.Fatalf("kept rows %d,%d, want 1,2", got[0].RowNum, got[1].RowNum)
	}
}

func TestSingleSchedulesFromCart_onePerHourWithFacilityAndDate(t *testing.T) {
	items := []cartFixture{
		{SubVenue: "Stadium Field 1", Date: "2026-08-25", From: "19:00", To: "20:00"},
		{SubVenue: "Stadium Field 1", Date: "2026-08-25", From: "20:00", To: "21:00"},
		{SubVenue: "Whole USC Sport Halls", Date: "2026-08-25", From: "9:30 PM", To: "10:30 PM"}, // 21:30 -> hour 21
	}
	idBySlot := map[slotKey]int{
		{sub: "Stadium Field 1", date: "2026-08-25", hour: 19}:       1,
		{sub: "Stadium Field 1", date: "2026-08-25", hour: 20}:       1,
		{sub: "Whole USC Sport Halls", date: "2026-08-25", hour: 21}: 7,
	}
	got, err := singleSchedulesFromCart(toModelCart(items), idBySlot)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d rows, want 3", len(got))
	}
	want := time.Date(2026, 8, 25, 0, 0, 0, 0, sgt())
	for _, r := range got {
		if !r.Date.Equal(want) {
			t.Fatalf("Date = %s, want %s", r.Date.Format(time.RFC3339), want.Format(time.RFC3339))
		}
	}
	if got[0].FacilityID != 1 || got[0].Hour != 19 {
		t.Fatalf("row0 = facility %d hour %d, want 1/19", got[0].FacilityID, got[0].Hour)
	}
	if got[2].FacilityID != 7 || got[2].Hour != 21 {
		t.Fatalf("row2 = facility %d hour %d, want 7/21", got[2].FacilityID, got[2].Hour)
	}
}

func TestSingleSchedulesFromCart_foreignItemSkippedNotError(t *testing.T) {
	// A foreign / unattributed cart item (human-added or stale on the shared
	// account, or a slot this run never scheduled) must be SKIPPED, not crash the
	// whole run — the run's own bookings still record. Regression for the
	// 2026-07-13 handball-7am incident (cart 24h "07:00:00" -> hour 7, but the
	// schedule only had 19-22).
	items := []cartFixture{
		{SubVenue: "Stadium Field 1", Date: "2026-08-25", From: "19:00:00", To: "20:00:00"},          // scheduled
		{SubVenue: "Outdoor Handball Court 2", Date: "2026-08-25", From: "07:00:00", To: "08:00:00"}, // FOREIGN 7am
	}
	idBySlot := map[slotKey]int{{sub: "Stadium Field 1", date: "2026-08-25", hour: 19}: 1}
	got, err := singleSchedulesFromCart(toModelCart(items), idBySlot)
	if err != nil {
		t.Fatalf("foreign cart item must not error: %v", err)
	}
	if len(got) != 1 || got[0].FacilityID != 1 || got[0].Hour != 19 {
		t.Fatalf("got %+v, want exactly the scheduled Stadium Field 1 @19 (foreign item skipped)", got)
	}
}

func TestSingleSchedulesFromCart_unparseableTimeFromIsError(t *testing.T) {
	idBySlot := map[slotKey]int{{sub: "Stadium Field 1", date: "2026-08-25", hour: 19}: 1}
	for _, bad := range []string{"", "bogus", "noon"} {
		items := []cartFixture{{SubVenue: "Stadium Field 1", Date: "2026-08-25", From: bad, To: "20:00"}}
		got, err := singleSchedulesFromCart(toModelCart(items), idBySlot)
		if err == nil {
			t.Fatalf("From=%q: expected error for unparseable time, got nil (rows=%+v)", bad, got)
		}
		if got != nil {
			t.Fatalf("From=%q: expected nil rows on error, got %+v", bad, got)
		}
	}
}

type slotFixture struct {
	Row      int
	From, To string
}
type cartFixture struct {
	SubVenue, Date, From, To string
}

func toModelSlots(fs []slotFixture) []slot {
	out := make([]slot, len(fs))
	for i, f := range fs {
		out[i] = slot{RowNum: f.Row, TimeFrom: f.From, TimeTo: f.To}
	}
	return out
}
func toModelCart(fs []cartFixture) []cartItem {
	out := make([]cartItem, len(fs))
	for i, f := range fs {
		out[i] = cartItem{SubVenue: f.SubVenue, Date: f.Date, TimeFrom: f.From, TimeTo: f.To}
	}
	return out
}

func TestInWindowRowsBySub_keepsOnlyMemberCourtsAtWantedHours(t *testing.T) {
	slots := []model.Slot{
		{RowNum: 1, Date: "2026-11-27", SubVenue: "Tennis Court 4", TimeFrom: "7:00 pm"},
		{RowNum: 2, Date: "2026-11-27", SubVenue: "Tennis Court 4", TimeFrom: "8:00 pm"},
		{RowNum: 3, Date: "2026-11-27", SubVenue: "Tennis Court 5", TimeFrom: "7:00 pm"},
		{RowNum: 4, Date: "2026-11-27", SubVenue: "Tennis Court 9", TimeFrom: "7:00 pm"},  // not a member
		{RowNum: 5, Date: "2026-11-27", SubVenue: "Tennis Court 5", TimeFrom: "9:30 pm"},  // off the hour
		{RowNum: 6, Date: "2026-11-27", SubVenue: "Tennis Court 5", TimeFrom: "10:00 am"}, // not wanted
	}
	wanted := map[string]map[int]bool{
		"Tennis Court 4": {19: true, 20: true},
		"Tennis Court 5": {19: true, 20: true, 21: true},
	}
	got := inWindowRowsBySub(slots, "2026-11-27", wanted)
	var rows []int
	for _, s := range got {
		rows = append(rows, s.RowNum)
	}
	if len(rows) != 3 || rows[0] != 1 || rows[1] != 2 || rows[2] != 3 {
		t.Fatalf("kept rows %v, want [1 2 3]", rows)
	}
}

// Switching a venue off must be a true rollback: for a single court and a
// single date, the court-aware filter selects exactly what today's per-court
// filter selects.
func TestInWindowRowsBySub_matchesPerCourtFilterForOneCourt(t *testing.T) {
	slots := []model.Slot{
		{RowNum: 1, SubVenue: "Stadium Field 1", Date: "2026-11-27", TimeFrom: "9:00 pm"},
		{RowNum: 2, SubVenue: "Stadium Field 1", Date: "2026-11-27", TimeFrom: "10:00 pm"},
		{RowNum: 3, SubVenue: "Stadium Field 1", Date: "2026-11-27", TimeFrom: "7:00 am"},
		{RowNum: 4, SubVenue: "Stadium Field 1", Date: "2026-11-27", TimeFrom: "9:30 pm"},
	}
	wanted := map[int]bool{21: true, 22: true}
	a := inWindowRows(slots, wanted)
	b := inWindowRowsBySub(slots, "2026-11-27", map[string]map[int]bool{"Stadium Field 1": wanted})
	if got := rowNums(a); fmt.Sprint(got) != "[1 2]" {
		t.Fatalf("per-court kept %v, want [1 2]", got)
	}
	if got := rowNums(b); fmt.Sprint(got) != "[1 2]" {
		t.Fatalf("court-aware kept %v, want [1 2]", got)
	}
}

// A venue search spans every court, and an empty-court search has been seen to
// return the whole booking window, so a row on another date must never be kept.
func TestInWindowRowsBySub_dropsOtherDates(t *testing.T) {
	slots := []model.Slot{
		{RowNum: 1, SubVenue: "Tennis Court 4", Date: "2026-11-27", TimeFrom: "7:00 pm"},
		{RowNum: 2, SubVenue: "Tennis Court 4", Date: "2026-11-28", TimeFrom: "7:00 pm"}, // right court+hour, wrong date
		{RowNum: 3, SubVenue: "Tennis Court 5", Date: "2026-11-27", TimeFrom: "8:00 pm"},
	}
	wanted := map[string]map[int]bool{"Tennis Court 4": {19: true}, "Tennis Court 5": {20: true}}
	got := rowNums(inWindowRowsBySub(slots, "2026-11-27", wanted))
	if fmt.Sprint(got) != "[1 3]" {
		t.Fatalf("kept %v, want [1 3]", got)
	}
}

func rowNums(slots []model.Slot) []int {
	out := []int{}
	for _, s := range slots {
		out = append(out, s.RowNum)
	}
	return out
}
