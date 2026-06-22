package booking

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// Local aliases so tests and helpers avoid the long model import path.
type slot = model.Slot
type cartItem = model.CartItem

// startHour parses a normalized "H:MM" (reboks.NormalizeHour output, NOT
// zero-padded) into its integer start hour, and reports whether the slot starts
// exactly on the hour (MM == 00). Off-the-hour slots (e.g. 21:30 after-hours)
// are not bookable on the hour grid and are dropped by inWindowRows.
func startHour(timeStr string) (hour int, onHour bool) {
	norm := reboks.NormalizeHour(timeStr)
	parts := strings.SplitN(norm, ":", 2)
	if len(parts) != 2 {
		return 0, false
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, false
	}
	return h, parts[1] == "00"
}

// inWindowRows keeps only slots whose real start hour is on the hour AND is in
// wantedHours. A slot outside the window (a 7am or 9:30pm row) is never selected
// — this is the "book the real time, never a positional guess" guard from the TS
// bookVenue.
func inWindowRows(slots []model.Slot, wantedHours map[int]bool) []model.Slot {
	out := make([]model.Slot, 0, len(slots))
	for _, s := range slots {
		h, onHour := startHour(s.TimeFrom)
		if onHour && wantedHours[h] {
			out = append(out, s)
		}
	}
	return out
}

// bookingRowsFromCart turns secured cart items into one FacilityBooking per
// (facility, date, hour). BookedDate is SGT midnight of the item's ISO date;
// Hour is the slot's start hour. An item whose sub-venue is unknown is a hard
// error (we must not silently drop a secured booking from the DB write).
func bookingRowsFromCart(items []model.CartItem, facilityIDByVenueSub map[string]int) ([]model.FacilityBooking, error) {
	loc := sgt()
	out := make([]model.FacilityBooking, 0, len(items))
	for _, it := range items {
		fid, ok := facilityIDByVenueSub[it.SubVenue]
		if !ok {
			return nil, fmt.Errorf("bookingRowsFromCart: no facility id for sub-venue %q", it.SubVenue)
		}
		d, err := parseISODate(it.Date, loc)
		if err != nil {
			return nil, fmt.Errorf("bookingRowsFromCart: bad date %q: %w", it.Date, err)
		}
		h, _ := startHour(it.TimeFrom)
		out = append(out, model.FacilityBooking{FacilityID: fid, BookedDate: d, Hour: h})
	}
	return out, nil
}
