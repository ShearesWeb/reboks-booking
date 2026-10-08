package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadSettingsYAML(t *testing.T, body string) (Settings, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "settings.yaml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return LoadSettings(p)
}

func TestLoadSettingsBlackoutDates(t *testing.T) {
	s, err := loadSettingsYAML(t, `
blackout_dates:
  - from: "2026-11-21"
    to: "2026-12-05"
    reason: "exams"
  - from: "2027-01-01"
    to: "2027-01-01"
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.BlackoutDates) != 2 {
		t.Fatalf("got %d ranges, want 2", len(s.BlackoutDates))
	}
	r := s.BlackoutDates[0]
	if r.From.Format("2006-01-02") != "2026-11-21" || r.To.Format("2006-01-02") != "2026-12-05" || r.Reason != "exams" {
		t.Errorf("range[0] = %+v", r)
	}
	// single-day range (from == to) is valid
	if !s.BlackoutDates[1].From.Equal(s.BlackoutDates[1].To) {
		t.Errorf("single-day range should have From == To: %+v", s.BlackoutDates[1])
	}
}

func TestLoadSettingsBlackoutDatesInvalid(t *testing.T) {
	cases := map[string]struct{ yaml, wantSub string }{
		"malformed from": {`blackout_dates: [{from: "21/11/2026", to: "2026-12-05"}]`, "from"},
		"malformed to":   {`blackout_dates: [{from: "2026-11-21", to: "soon"}]`, "to"},
		"missing to":     {`blackout_dates: [{from: "2026-11-21"}]`, "to"},
		"reversed":       {`blackout_dates: [{from: "2026-12-05", to: "2026-11-21"}]`, "before"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := loadSettingsYAML(t, c.yaml)
			if err == nil {
				t.Fatal("expected a load error")
			}
			if !strings.Contains(err.Error(), "blackout_dates") || !strings.Contains(err.Error(), c.wantSub) {
				t.Errorf("error %q should mention blackout_dates and %q", err, c.wantSub)
			}
		})
	}
}

func TestLoadSettingsNoBlackoutIsFine(t *testing.T) {
	s, err := loadSettingsYAML(t, "booking_window_days: 62\n")
	if err != nil || len(s.BlackoutDates) != 0 {
		t.Fatalf("got %v, %v", s.BlackoutDates, err)
	}
}

func TestLoadSettings(t *testing.T) {
	s, err := LoadSettings("../../config/settings.yaml")
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if s.BookingWindowDays != 62 {
		t.Errorf("BookingWindowDays = %d, want 62", s.BookingWindowDays)
	}
	if s.FireTime != "09:00:00" {
		t.Errorf("FireTime = %q, want 09:00:00", s.FireTime)
	}
	if s.CatchupDays != 0 {
		t.Errorf("CatchupDays = %d, want 0", s.CatchupDays)
	}
	if s.KeepaliveIntervalSeconds != 30 {
		t.Errorf("KeepaliveIntervalSeconds = %d, want 30", s.KeepaliveIntervalSeconds)
	}
	if s.GroupSID != "5456-104358" {
		t.Errorf("GroupSID = %q", s.GroupSID)
	}
	if s.GroupOne != "NUS Halls & Residential Colleges" {
		t.Errorf("GroupOne = %q", s.GroupOne)
	}
	if s.GroupTwo != "Other Sports Activity" {
		t.Errorf("GroupTwo = %q", s.GroupTwo)
	}
}

func TestLoadSettingsMissingFile(t *testing.T) {
	if _, err := LoadSettings("testdata/does_not_exist.yaml"); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestEffectiveFireTime(t *testing.T) {
	// The EventBridge scheduler passes FIRE_TIME per schedule (09:00:00 /
	// 12:00:00). The env value must win so the noon run fires at noon, not at
	// the settings default.
	if got := EffectiveFireTime("09:00:00", "12:00:00"); got != "12:00:00" {
		t.Errorf("env override = %q, want 12:00:00", got)
	}
	// No env → fall back to the settings value.
	if got := EffectiveFireTime("09:00:00", ""); got != "09:00:00" {
		t.Errorf("fallback = %q, want 09:00:00", got)
	}
}

func TestEffectiveCatchupDays(t *testing.T) {
	// Env override wins (the noon schedule injects CATCHUP_DAYS=7).
	if got := EffectiveCatchupDays(0, "7"); got != 7 {
		t.Errorf("env override = %d, want 7", got)
	}
	// No env → settings value.
	if got := EffectiveCatchupDays(3, ""); got != 3 {
		t.Errorf("fallback = %d, want 3", got)
	}
	// Garbage env → settings value.
	if got := EffectiveCatchupDays(2, "week"); got != 2 {
		t.Errorf("garbage env = %d, want 2", got)
	}
	// Negative values clamp to 0 (never a forward window).
	if got := EffectiveCatchupDays(-4, ""); got != 0 {
		t.Errorf("negative settings = %d, want 0", got)
	}
	if got := EffectiveCatchupDays(0, "-2"); got != 0 {
		t.Errorf("negative env = %d, want 0", got)
	}
}
