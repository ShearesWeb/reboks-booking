package booking

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// bookingGroup is one (venue, sub_venue, activity) with its wanted START hours.
// It carries no facility id: the id used for the post-checkout DB write is
// resolved at pre-warm from the reconciled facilities table, keyed by sub-venue.
type bookingGroup struct {
	Venue          string
	SubVenue       string
	ReboksActivity string
	Priority       int
	Hours          map[int]bool
}

// weekdayFiles maps each schedule CSV filename to its time.Weekday.
var weekdayFiles = map[string]time.Weekday{
	"sunday.csv":    time.Sunday,
	"monday.csv":    time.Monday,
	"tuesday.csv":   time.Tuesday,
	"wednesday.csv": time.Wednesday,
	"thursday.csv":  time.Thursday,
	"friday.csv":    time.Friday,
	"saturday.csv":  time.Saturday,
}

// LoadWeekdaySchedules reads config/schedules/{weekday}.csv into per-weekday
// bookingGroups. A row is one (venue, sub_venue, activity) with a space-separated
// hours list. Groups within a weekday are sorted (Priority, SubVenue, activity):
// lower priority fires/primes first. An absent weekday file is allowed (no groups
// that day); a malformed row is a hard error naming the file (fail fast pre-fire).
func LoadWeekdaySchedules(dir string) (map[time.Weekday][]bookingGroup, error) {
	out := make(map[time.Weekday][]bookingGroup)
	for name, wd := range weekdayFiles {
		path := filepath.Join(dir, name)
		f, err := os.Open(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("open %s: %w", path, err)
		}
		groups, err := parseScheduleCSV(f, name)
		f.Close()
		if err != nil {
			return nil, err
		}
		sort.SliceStable(groups, func(i, j int) bool {
			if groups[i].Priority != groups[j].Priority {
				return groups[i].Priority < groups[j].Priority
			}
			if groups[i].SubVenue != groups[j].SubVenue {
				return groups[i].SubVenue < groups[j].SubVenue
			}
			return groups[i].ReboksActivity < groups[j].ReboksActivity
		})
		out[wd] = groups
	}
	return out, nil
}

// parseScheduleCSV decodes one weekday CSV. name is used only for error context.
func parseScheduleCSV(f *os.File, name string) ([]bookingGroup, error) {
	r := csv.NewReader(f)
	r.FieldsPerRecord = 5
	r.TrimLeadingSpace = true
	records, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	// The header must actually BE a header: a file saved without one would
	// otherwise silently lose its first booking group to the index-based skip.
	if len(records) > 0 && strings.TrimSpace(records[0][0]) != "priority" {
		return nil, fmt.Errorf("%s: first row %q is not the header (expected it to start with \"priority\")", name, records[0][0])
	}
	var groups []bookingGroup
	for i, rec := range records {
		if i == 0 {
			continue // header
		}
		// Trim every field: catalog and facility matching are exact-string, so
		// stray padding (quoted-field spaces survive TrimLeadingSpace) would
		// silently skip the group at prewarm.
		priStr := strings.TrimSpace(rec[0])
		venue := strings.TrimSpace(rec[1])
		sub := strings.TrimSpace(rec[2])
		activity := strings.TrimSpace(rec[3])
		hoursField := rec[4]
		if venue == "" || sub == "" || activity == "" {
			return nil, fmt.Errorf("%s row %d: empty venue/sub_venue/activity", name, i+1)
		}
		priority, err := strconv.Atoi(priStr)
		if err != nil {
			return nil, fmt.Errorf("%s row %d: bad priority %q: %w", name, i+1, priStr, err)
		}
		hours, err := parseScheduleHours(hoursField)
		if err != nil {
			return nil, fmt.Errorf("%s row %d: %w", name, i+1, err)
		}
		groups = append(groups, bookingGroup{
			Venue:          venue,
			SubVenue:       sub,
			ReboksActivity: activity,
			Priority:       priority,
			Hours:          hours,
		})
	}
	return groups, nil
}

// parseScheduleHours turns "19:00 20:00 9" into {9,19,20}. Each token is a start
// hour (the minutes, if present, are ignored). Empty or out-of-range → error.
func parseScheduleHours(field string) (map[int]bool, error) {
	toks := strings.Fields(field)
	if len(toks) == 0 {
		return nil, fmt.Errorf("empty hours")
	}
	out := make(map[int]bool, len(toks))
	for _, tok := range toks {
		hp := tok
		if i := strings.IndexByte(tok, ':'); i >= 0 {
			hp = tok[:i]
		}
		h, err := strconv.Atoi(strings.TrimSpace(hp))
		if err != nil {
			return nil, fmt.Errorf("bad hour %q: %w", tok, err)
		}
		if h < 0 || h > 23 {
			return nil, fmt.Errorf("hour %d out of range 0..23", h)
		}
		out[h] = true
	}
	return out, nil
}
