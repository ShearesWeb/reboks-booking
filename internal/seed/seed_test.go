package seed

import (
	"os"
	"path/filepath"
	"testing"
)

const sampleYAML = `
settings:
  fire_time: "09:00:00"
waves:
  - name: "Wave 1"
    bookings:
      - activity: "Stadium Field No 1 (Halls/RCs)"
        venue: "Kent Ridge - Stadium"
        sub_venue: "Stadium Field 1"
        hours: ["19:00", "20:00"]
        remark: "Sheares IHG Training"
  - name: "Wave 2"
    bookings:
      - activity: "Field (Halls/RCs) - After Hours (Start 9.30pm)"
        venue: "Kent Ridge - Multi-purpose Fields"
        sub_venue: "Multipurpose Field 2"
        hours: ["21:00", "22:00"]
        remark: "Sheares IHG Training"
`

func TestParseConfig(t *testing.T) {
	cfg, err := parseConfig([]byte(sampleYAML))
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	if len(cfg.Waves) != 2 {
		t.Fatalf("waves = %d, want 2", len(cfg.Waves))
	}
	b := cfg.Waves[0].Bookings[0]
	if b.Activity != "Stadium Field No 1 (Halls/RCs)" {
		t.Errorf("activity = %q", b.Activity)
	}
	if b.Venue != "Kent Ridge - Stadium" || b.SubVenue != "Stadium Field 1" {
		t.Errorf("venue/sub = %q / %q", b.Venue, b.SubVenue)
	}
	if len(b.Hours) != 2 || b.Hours[0] != "19:00" || b.Hours[1] != "20:00" {
		t.Errorf("hours = %v", b.Hours)
	}
}

func TestParseRealFile(t *testing.T) {
	path := filepath.Join("..", "..", "config", "bookings.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("config/bookings.yaml not present yet: %v", err)
	}
	cfg, err := parseConfig(data)
	if err != nil {
		t.Fatalf("parseConfig real: %v", err)
	}
	wantSizes := []int{5, 4, 23, 9}
	if len(cfg.Waves) != len(wantSizes) {
		t.Fatalf("waves = %d, want %d", len(cfg.Waves), len(wantSizes))
	}
	for i, w := range cfg.Waves {
		if len(w.Bookings) != wantSizes[i] {
			t.Errorf("wave %d bookings = %d, want %d", i, len(w.Bookings), wantSizes[i])
		}
	}
}

func TestExpandWeekdaysAndPriority(t *testing.T) {
	cfg, err := parseConfig([]byte(sampleYAML))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := expand(cfg)
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	// 2 bookings, each 2 hours -> 4 (facility,hour) combos * 7 weekdays = 28
	if len(rows) != 28 {
		t.Fatalf("rows = %d, want 28", len(rows))
	}
	// Every weekday 0..6 present for the wave-1 19:00 Stadium slot.
	seen := map[int]bool{}
	for _, r := range rows {
		if r.Venue == "Kent Ridge - Stadium" && r.Hour == 19 {
			seen[r.DayOfWeek] = true
			if r.Priority != 0 {
				t.Errorf("stadium priority = %d, want 0", r.Priority)
			}
			if r.ReboksActivity != "Stadium Field No 1 (Halls/RCs)" {
				t.Errorf("stadium activity = %q", r.ReboksActivity)
			}
		}
		if r.Venue == "Kent Ridge - Multi-purpose Fields" && r.Priority != 1 {
			t.Errorf("mpf priority = %d, want 1", r.Priority)
		}
	}
	for d := 0; d <= 6; d++ {
		if !seen[d] {
			t.Errorf("weekday %d missing for stadium 19:00", d)
		}
	}
}

func TestExpandCollisionGuard(t *testing.T) {
	const collide = `
waves:
  - name: "Wave 1"
    bookings:
      - activity: "Activity A"
        venue: "V"
        sub_venue: "S"
        hours: ["19:00"]
        remark: "r"
  - name: "Wave 2"
    bookings:
      - activity: "Activity B"
        venue: "V"
        sub_venue: "S"
        hours: ["19:00"]
        remark: "r"
`
	cfg, err := parseConfig([]byte(collide))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := expand(cfg); err == nil {
		t.Fatal("expected collision error, got nil")
	}
}

// TestExpandCollisionGuard_PriorityOnly isolates the priority half of the
// guard: the SAME activity string appears in two different waves, so
// reboks_activity is identical but the priority (= wave index) differs. A bug
// that only compared reboks_activity would miss this; expand must still error.
func TestExpandCollisionGuard_PriorityOnly(t *testing.T) {
	const collidePriority = `
waves:
  - name: "Wave 1"
    bookings:
      - activity: "Activity A"
        venue: "V"
        sub_venue: "S"
        hours: ["19:00"]
        remark: "r"
  - name: "Wave 2"
    bookings:
      - activity: "Activity A"
        venue: "V"
        sub_venue: "S"
        hours: ["19:00"]
        remark: "r"
`
	cfg, err := parseConfig([]byte(collidePriority))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := expand(cfg); err == nil {
		t.Fatal("expected collision error on priority difference alone, got nil")
	}
}

func TestExpandIdenticalDuplicateOK(t *testing.T) {
	const dup = `
waves:
  - name: "Wave 1"
    bookings:
      - activity: "Activity A"
        venue: "V"
        sub_venue: "S"
        hours: ["19:00", "19:00"]
        remark: "r"
`
	cfg, err := parseConfig([]byte(dup))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := expand(cfg)
	if err != nil {
		t.Fatalf("identical dup should not collide: %v", err)
	}
	if len(rows) != 7 {
		t.Fatalf("rows = %d, want 7 (one hour x 7 days, deduped)", len(rows))
	}
}

func TestExpandRealFileRowCount(t *testing.T) {
	path := filepath.Join("..", "..", "config", "bookings.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("config/bookings.yaml not present yet: %v", err)
	}
	cfg, err := parseConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := expand(cfg)
	if err != nil {
		t.Fatalf("real expand must not collide: %v", err)
	}
	if len(rows) != 644 {
		t.Fatalf("rows = %d, want 644 (92 distinct facility/hour x 7 weekdays)", len(rows))
	}
}
