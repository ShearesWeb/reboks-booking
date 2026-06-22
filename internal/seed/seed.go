// Package seed performs the one-time port of bookings.yaml into the
// intranet booking_schedules table (priority + reboks_activity per row).
package seed

import (
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type yamlBooking struct {
	Activity string   `yaml:"activity"`
	Venue    string   `yaml:"venue"`
	SubVenue string   `yaml:"sub_venue"`
	Hours    []string `yaml:"hours"`
}

type yamlWave struct {
	Name     string        `yaml:"name"`
	Bookings []yamlBooking `yaml:"bookings"`
}

type yamlConfig struct {
	Waves []yamlWave `yaml:"waves"`
}

func parseConfig(data []byte) (yamlConfig, error) {
	var cfg yamlConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return yamlConfig{}, fmt.Errorf("parse bookings yaml: %w", err)
	}
	if len(cfg.Waves) == 0 {
		return yamlConfig{}, fmt.Errorf("parse bookings yaml: no waves")
	}
	return cfg, nil
}

type plannedRow struct {
	Venue          string
	SubVenue       string
	DayOfWeek      int
	Hour           int
	Priority       int
	ReboksActivity string
}

// expand flattens the parsed config into one plannedRow per
// (venue, sub_venue, day_of_week 0..6, hour). priority = wave index (0-based).
// It fails loudly if two yaml entries map to the same (venue, sub_venue, day,
// hour) with a different priority or reboks_activity; identical duplicates are
// deduped silently.
func expand(cfg yamlConfig) ([]plannedRow, error) {
	type key struct {
		venue, subVenue string
		day, hour       int
	}
	seen := make(map[key]plannedRow)
	for wave, w := range cfg.Waves {
		for _, b := range w.Bookings {
			if b.Activity == "" || b.Venue == "" || b.SubVenue == "" {
				return nil, fmt.Errorf("wave %d (%q): empty activity/venue/sub_venue", wave, w.Name)
			}
			for _, hs := range b.Hours {
				hour, err := parseHour(hs)
				if err != nil {
					return nil, fmt.Errorf("wave %d %q: %w", wave, b.SubVenue, err)
				}
				for day := 0; day <= 6; day++ {
					k := key{b.Venue, b.SubVenue, day, hour}
					row := plannedRow{
						Venue:          b.Venue,
						SubVenue:       b.SubVenue,
						DayOfWeek:      day,
						Hour:           hour,
						Priority:       wave,
						ReboksActivity: b.Activity,
					}
					if prev, ok := seen[k]; ok {
						if prev.Priority != row.Priority || prev.ReboksActivity != row.ReboksActivity {
							return nil, fmt.Errorf(
								"collision at (%q / %q day=%d hour=%d): priority %d activity %q vs priority %d activity %q",
								k.venue, k.subVenue, k.day, k.hour,
								prev.Priority, prev.ReboksActivity, row.Priority, row.ReboksActivity)
						}
						continue // identical duplicate
					}
					seen[k] = row
				}
			}
		}
	}
	out := make([]plannedRow, 0, len(seen))
	for _, r := range seen {
		out = append(out, r)
	}
	return out, nil
}

// parseHour turns "19:00" / "9:00" into the integer start hour 19 / 9.
func parseHour(s string) (int, error) {
	part := s
	if i := strings.IndexByte(s, ':'); i >= 0 {
		part = s[:i]
	}
	h, err := strconv.Atoi(strings.TrimSpace(part))
	if err != nil {
		return 0, fmt.Errorf("bad hour %q: %w", s, err)
	}
	if h < 0 || h > 23 {
		return 0, fmt.Errorf("hour %d out of range 0..23", h)
	}
	return h, nil
}
