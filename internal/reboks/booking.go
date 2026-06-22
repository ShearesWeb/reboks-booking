package reboks

import (
	"regexp"
	"strconv"
	"time"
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
