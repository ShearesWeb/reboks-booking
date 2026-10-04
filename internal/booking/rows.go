package booking

import (
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/ShearesWeb/reboks-booking/internal/model"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// Local aliases so tests and helpers avoid the long model import path.
type slot = model.Slot
type cartItem = model.CartItem

// hourOf parses a normalized "H:MM" (reboks.NormalizeHour output, NOT
// zero-padded) into its integer start hour. It returns whether the slot starts
// exactly on the hour (MM == 00) and a non-nil error only when the input is
// truly unparseable (no colon, non-numeric hour, or hour outside 0..23). An
// off-the-hour-but-valid time (e.g. "9:30 PM" -> 21, onHour=false, err=nil) is
// NOT an error: it carries a real hour, it just is not on the bookable grid.
// Distinguishing these two cases matters: singleSchedulesFromCart records a row
// from the hour, so an unparseable TimeFrom must error rather than silently
// insert Hour=0 (DB corruption), while an off-the-hour slot is recorded fine.
func hourOf(timeStr string) (hour int, onHour bool, err error) {
	norm := reboks.NormalizeHour(timeStr)
	parts := strings.SplitN(norm, ":", 2)
	if len(parts) != 2 {
		return 0, false, fmt.Errorf("unparseable time %q", timeStr)
	}
	h, convErr := strconv.Atoi(parts[0])
	if convErr != nil {
		return 0, false, fmt.Errorf("unparseable hour in %q: %w", timeStr, convErr)
	}
	if h < 0 || h > 23 {
		return 0, false, fmt.Errorf("hour %d out of range in %q", h, timeStr)
	}
	return h, parts[1] == "00", nil
}

// inWindowRows keeps only slots whose real start hour is on the hour AND is in
// wantedHours. A slot outside the window (a 7am or 9:30pm row) is never selected
// — this is the "book the real time, never a positional guess" guard from the TS
// bookVenue.
func inWindowRows(slots []model.Slot, wantedHours map[int]bool) []model.Slot {
	out := make([]model.Slot, 0, len(slots))
	for _, s := range slots {
		// Selection, not recording: an unparseable TimeFrom is simply not in
		// the window, so drop it silently (err -> onHour stays false).
		h, onHour, err := hourOf(s.TimeFrom)
		if err == nil && onHour && wantedHours[h] {
			out = append(out, s)
		}
	}
	return out
}

// intendedCartItem reports whether a cart item is one this run scheduled: its
// start hour parses on the hour AND (sub, date, hour) is present in idBySlot (the
// pre-fire snapshot of every wanted court-hour). An unparseable or off-the-grid
// time is never intended. Used by finalize to prune the positional add-to-cart
// race's stray slots before checkout commits the cart.
func intendedCartItem(it model.CartItem, idBySlot map[slotKey]int) bool {
	h, onHour, err := hourOf(it.TimeFrom)
	if err != nil || !onHour {
		return false
	}
	_, ok := idBySlot[slotKey{sub: it.SubVenue, date: it.Date, hour: h}]
	return ok
}

// singleSchedulesFromCart turns secured cart items into one FacilitySingleSchedule per
// (facility, date, hour). Date is SGT midnight of the item's ISO date;
// Hour is the slot's start hour. Cart items carry only the sub-venue name,
// which repeats across venues, so the facility id is resolved through
// idBySlot — the (sub, date, hour)→facility map built from this run's own
// venue-qualified shots. An item with no mapping is a hard error (we must not
// silently drop or mis-attribute a secured booking in the DB write).
func singleSchedulesFromCart(items []model.CartItem, idBySlot map[slotKey]int) ([]model.FacilitySingleSchedule, error) {
	loc := sgt()
	out := make([]model.FacilitySingleSchedule, 0, len(items))
	for _, it := range items {
		d, err := parseISODate(it.Date, loc)
		if err != nil {
			return nil, fmt.Errorf("singleSchedulesFromCart: bad date %q: %w", it.Date, err)
		}
		// Recording: an unparseable TimeFrom must error, never silently insert
		// Hour=0. Off-the-hour-but-valid ("9:30 PM" -> 21) succeeds.
		h, _, err := hourOf(it.TimeFrom)
		if err != nil {
			return nil, fmt.Errorf("singleSchedulesFromCart: %w", err)
		}
		fid, ok := idBySlot[slotKey{sub: it.SubVenue, date: it.Date, hour: h}]
		if !ok {
			// Foreign cart item: human-added or stale on the shared account, or a
			// slot this run never scheduled. Skip it (logged for visibility)
			// instead of hard-erroring — one unattributed item must not fail the
			// whole checkout and discard the run's real bookings.
			// Regression: 2026-07-13, a 07:00 "Outdoor Handball Court 2" item (the
			// schedule is 19-22) crashed the run and lost every secured slot.
			log.Printf("singleSchedulesFromCart: skipping unattributed cart item %q %s hour %d (not in this run's schedule)", it.SubVenue, it.Date, h)
			continue
		}
		out = append(out, model.FacilitySingleSchedule{FacilityID: fid, Date: d, Hour: h})
	}
	return out, nil
}

// inWindowRowsBySub is inWindowRows for a venue search that returns every
// court: a row is kept only if its court is one we asked for AND its real start
// hour is on the hour and still wanted by that court, and its date is iso.
// Unlike the per-court inWindowRows, this must pin the date: the venue search
// spans every court, an empty-court search has been seen to return the whole
// booking window, and a stray-date row would be posted and wrongly cross an
// hour off today's member. For one court and one date it selects exactly what
// the per-court path selects.
func inWindowRowsBySub(slots []model.Slot, iso string, wantedBySub map[string]map[int]bool) []model.Slot {
	out := make([]model.Slot, 0, len(slots))
	for _, s := range slots {
		h, onHour, err := hourOf(s.TimeFrom)
		if err == nil && onHour && s.Date == iso && wantedBySub[s.SubVenue][h] {
			out = append(out, s)
		}
	}
	return out
}
