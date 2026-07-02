package booking

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCSV(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestLoadWeekdaySchedules(t *testing.T) {
	dir := t.TempDir()
	// monday: two rows, out of priority order to prove sorting.
	writeCSV(t, dir, "monday.csv",
		"priority,venue,sub_venue,activity,hours\n"+
			"2,Kent Ridge - Squash Courts,Squash Court 1,Squash Court 1-4 (Halls/RCs),17:00 18:00\n"+
			"1,Kent Ridge - Stadium,Stadium Field 1,Stadium Field No 1 (Halls/RCs),19:00 20:00\n")
	// tuesday present but empty of data rows (header only) → no groups.
	writeCSV(t, dir, "tuesday.csv", "priority,venue,sub_venue,activity,hours\n")
	// wednesday..sunday absent entirely → allowed.

	byDay, err := LoadWeekdaySchedules(dir)
	if err != nil {
		t.Fatalf("LoadWeekdaySchedules: %v", err)
	}

	mon := byDay[time.Monday]
	if len(mon) != 2 {
		t.Fatalf("monday groups = %d, want 2", len(mon))
	}
	// Sorted by priority ascending: Stadium (1) before Squash (2).
	if mon[0].SubVenue != "Stadium Field 1" || mon[0].Priority != 1 {
		t.Fatalf("monday[0] = %+v, want Stadium Field 1 priority 1", mon[0])
	}
	if !mon[0].Hours[19] || !mon[0].Hours[20] || len(mon[0].Hours) != 2 {
		t.Fatalf("monday[0].Hours = %v, want {19,20}", mon[0].Hours)
	}
	if mon[0].ReboksActivity != "Stadium Field No 1 (Halls/RCs)" {
		t.Fatalf("monday[0].ReboksActivity = %q", mon[0].ReboksActivity)
	}
	if len(byDay[time.Tuesday]) != 0 {
		t.Fatalf("tuesday groups = %d, want 0", len(byDay[time.Tuesday]))
	}
	if len(byDay[time.Wednesday]) != 0 {
		t.Fatalf("wednesday (absent file) groups = %d, want 0", len(byDay[time.Wednesday]))
	}
}

func TestParseScheduleHours(t *testing.T) {
	h, err := parseScheduleHours("19:00 20:00 9")
	if err != nil {
		t.Fatalf("parseScheduleHours: %v", err)
	}
	if !h[19] || !h[20] || !h[9] || len(h) != 3 {
		t.Fatalf("hours = %v, want {9,19,20}", h)
	}
	if _, err := parseScheduleHours(""); err == nil {
		t.Fatal("empty hours should error")
	}
	if _, err := parseScheduleHours("25"); err == nil {
		t.Fatal("out-of-range hour should error")
	}
	if _, err := parseScheduleHours("nope"); err == nil {
		t.Fatal("non-numeric hour should error")
	}
}

func TestLoadWeekdaySchedules_malformedRowErrors(t *testing.T) {
	dir := t.TempDir()
	writeCSV(t, dir, "monday.csv",
		"priority,venue,sub_venue,activity,hours\n"+
			"1,Kent Ridge - Stadium,,Stadium Field No 1 (Halls/RCs),19:00\n") // empty sub_venue
	if _, err := LoadWeekdaySchedules(dir); err == nil {
		t.Fatal("expected error for empty sub_venue row")
	}
}
