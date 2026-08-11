package booking

import (
	"testing"
	"time"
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
