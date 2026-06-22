package reboks

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/model"
)

var hourRe = regexp.MustCompile(`(?i)(\d{1,2}):(\d{2})\s*(am|pm)?`)

// NormalizeHour converts "9:00 am" / "10:00 PM" / "18:00" to non-zero-padded
// 24h "H:MM" (e.g. "9:00", "22:00", "0:00"). Unparseable input is returned as-is.
func NormalizeHour(timeStr string) string {
	m := hourRe.FindStringSubmatch(timeStr)
	if m == nil {
		return timeStr
	}
	hour, _ := strconv.Atoi(m[1])
	min := m[2]
	ampm := ""
	if len(m) > 3 {
		ampm = m[3]
	}
	switch {
	case (ampm == "pm" || ampm == "PM" || ampm == "Pm" || ampm == "pM") && hour != 12:
		hour += 12
	case (ampm == "am" || ampm == "AM" || ampm == "Am" || ampm == "aM") && hour == 12:
		hour = 0
	}
	return strconv.Itoa(hour) + ":" + min
}

// FormatDateHuman renders t as the REBOKS search date format "Mon, 25 Aug 2026".
func FormatDateHuman(t time.Time) string {
	return t.Format("Mon, 02 Jan 2006")
}

const groupBookingPath = "/facilities/group_booking"
const groupExclusivePath = "/facilities/group_exclusive_booking"

// groupOneID is the locked constant for "NUS Halls & Residential Colleges".
const groupOneID = "94"

var rowRe = regexp.MustCompile(`<tr>\s*<td>(\d+)</td>\s*<td>([^<]+)</td>\s*<td>([^<]+)</td>\s*<td>([^<]+)</td>\s*<td>([^<]+)</td>\s*<td>([^<]+)</td>\s*</tr>`)
var paramsRe = regexp.MustCompile(`id="params"[^>]*value="([^"]*)"`)


// BuildSearchURL ports buildSearchUrl: an ordered query against group_booking.
// group_filter_one is the locked constant 94; group_filter_two is the resolved
// category id carried in s.GroupTwo.
func BuildSearchURL(s config.Settings, ids model.ReboksIDs, fromHuman, toHuman, csrf string) string {
	q := url.Values{}
	q.Set("csrf_test_name", csrf)
	q.Set("group_filter_one", groupOneID)
	q.Set("group_filter_two", s.GroupTwo)
	q.Set("group_activity_filter", ids.ActivityID)
	q.Set("group_venue_filter", ids.VenueID)
	q.Set("group_subvenue_filter", ids.SubVenueID)
	q.Set("day_filter", "")
	q.Set("date_filter_from", fromHuman)
	q.Set("date_filter_to", toHuman)
	q.Set("time_filter_from", "")
	q.Set("time_filter_to", "")
	q.Set("search", "Search")
	return groupBookingPath + "?" + q.Encode()
}

// ParseSearchResults ports parseSearchResults: extract result rows and the
// hidden #params add-to-cart token. Fields are trimmed.
func ParseSearchResults(html string) ([]model.Slot, string) {
	var slots []model.Slot
	for _, m := range rowRe.FindAllStringSubmatch(html, -1) {
		n, _ := strconv.Atoi(strings.TrimSpace(m[1]))
		slots = append(slots, model.Slot{
			RowNum:   n,
			Venue:    strings.TrimSpace(m[2]),
			SubVenue: strings.TrimSpace(m[3]),
			Date:     strings.TrimSpace(m[4]),
			TimeFrom: strings.TrimSpace(m[5]),
			TimeTo:   strings.TrimSpace(m[6]),
		})
	}
	params := ""
	if pm := paramsRe.FindStringSubmatch(html); pm != nil {
		params = pm[1]
	}
	return slots, params
}
