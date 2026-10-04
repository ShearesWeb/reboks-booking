package reboks

import (
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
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
// category id carried in s.GroupTwo. Param order is INSERTION order (matching
// the TS URLSearchParams in booking.ts), NOT alphabetical: url.Values.Encode
// would sort keys, which must not happen against this live anti-bot target.
func BuildSearchURL(s config.Settings, ids model.ReboksIDs, fromHuman, toHuman, csrf string) string {
	params := []struct{ k, v string }{
		{"csrf_test_name", csrf},
		{"group_filter_one", groupOneID},
		{"group_filter_two", s.GroupTwo},
		{"group_activity_filter", ids.ActivityID},
		{"group_venue_filter", ids.VenueID},
		{"group_subvenue_filter", ids.SubVenueID},
		{"day_filter", ""},
		{"date_filter_from", fromHuman},
		{"date_filter_to", toHuman},
		{"time_filter_from", ""},
		{"time_filter_to", ""},
		{"search", "Search"},
	}
	var b strings.Builder
	b.WriteString(groupBookingPath)
	b.WriteByte('?')
	for i, p := range params {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(url.QueryEscape(p.k))
		b.WriteByte('=')
		b.WriteString(url.QueryEscape(p.v))
	}
	return b.String()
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

var captchaRe = regexp.MustCompile(`(?i)Solving Captcha|captcha_setup|captcha_response`)
var captchaImgRe = regexp.MustCompile(`src="([^"]*captcha_setup[^"]*)"`)

// IsCaptchaPage reports whether html is the securimage challenge page.
func IsCaptchaPage(html string) bool {
	return captchaRe.MatchString(html)
}

// IsGroupBookingPage reports whether html is a group-booking search page —
// either a results page OR a genuine no-availability search — as opposed to an
// interstitial (login / error / redirect). REBOKS renders a no-availability
// search as the search FORM with no results panel and no hidden #params token,
// so "no rows AND no #params" does NOT imply a broken page: it usually means the
// (venue, sub-venue, activity) has nothing bookable directly (e.g. tennis courts
// 1-3 / squash court 4 never offer Halls/RCs slots on their own search; their
// slots surface via the pooled combined-activity search anchored on a sibling
// court). The activity-filter form field is present on every group-booking page
// but absent on an interstitial, so it tells the two apart.
func IsGroupBookingPage(html string) bool {
	return strings.Contains(html, "group_activity_filter")
}

// ExtractCaptchaImageURL returns the per-challenge captcha image URL from html,
// or "" if absent.
func ExtractCaptchaImageURL(html string) string {
	m := captchaImgRe.FindStringSubmatch(html)
	if m == nil {
		return ""
	}
	return m[1]
}

// ExtractCaptchaFormCSRF returns the csrf_test_name value from the captcha
// page form, or "" if absent.
func ExtractCaptchaFormCSRF(html string) string {
	m := csrfRe.FindStringSubmatch(html)
	if m == nil {
		return ""
	}
	return m[1]
}

// FetchCaptchaImage extracts the per-challenge captcha image URL from the page
// HTML, resolves it against the REBOKS origin, and downloads the bytes.
func FetchCaptchaImage(c *Client, pageHTML string) ([]byte, error) {
	ref := ExtractCaptchaImageURL(pageHTML)
	if ref == "" {
		return nil, fmt.Errorf("reboks: no captcha image url in page")
	}
	base, err := url.Parse(reboksBaseURL())
	if err != nil {
		return nil, err
	}
	rel, err := url.Parse(ref)
	if err != nil {
		return nil, err
	}
	abs := base.ResolveReference(rel)
	// Securimage issues a new code when its image is requested under a new URL
	// (its own refresh link appends a random value). Re-fetching the page's exact
	// URL can return the SAME picture, and the deterministic OCR then re-reads the
	// same wrong code (2026-09-29: "v91SR" three times at 09:00). A unique value
	// per fetch asks for a genuinely new image; the page's own query is kept.
	q := abs.Query()
	q.Set("_r", strconv.FormatInt(time.Now().UnixNano(), 36)+"-"+strconv.FormatUint(captchaFetchSeq.Add(1), 36))
	abs.RawQuery = q.Encode()
	log.Printf("captcha: fetching image %s", abs.RequestURI())
	return c.GetFullURL(abs.String())
}

// captchaFetchSeq makes each captcha image URL unique even when two fetches land
// in the same clock tick.
var captchaFetchSeq atomic.Uint64

// BuildParams constructs the add-to-cart params token from IDs and ISO dates.
// Format: 732|{activityId}|{venueId}|{isoFrom}|{isoTo}||5|{subVenueId}|| (732,5 constant).
func BuildParams(ids model.ReboksIDs, isoFrom, isoTo string) string {
	return "732|" + ids.ActivityID + "|" + ids.VenueID + "|" + isoFrom + "|" + isoTo + "||5|" + ids.SubVenueID + "||"
}

// BuildAddToCartURL ports buildAddToCartUrl. Param order is INSERTION order
// (matching TS URLSearchParams), NOT alphabetical.
func BuildAddToCartURL(csrf, resultRows, params string) string {
	kv := []struct{ k, v string }{
		{"csrf_test_name", csrf},
		{"result", resultRows},
		{"params", params},
		{"add_cart", "Add to shopping cart"},
	}
	var b strings.Builder
	b.WriteString(groupBookingPath)
	b.WriteByte('?')
	for i, p := range kv {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(url.QueryEscape(p.k))
		b.WriteByte('=')
		b.WriteString(url.QueryEscape(p.v))
	}
	return b.String()
}
