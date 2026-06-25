package config

import "testing"

func TestLoadSettings(t *testing.T) {
	s, err := LoadSettings("../../config/settings.yaml")
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if s.BookingWindowDays != 62 {
		t.Errorf("BookingWindowDays = %d, want 62", s.BookingWindowDays)
	}
	if s.BookingRangeDays != 7 {
		t.Errorf("BookingRangeDays = %d, want 7", s.BookingRangeDays)
	}
	if s.FireTime != "09:00:00" {
		t.Errorf("FireTime = %q, want 09:00:00", s.FireTime)
	}
	if s.PreWarmMinutes != 5 {
		t.Errorf("PreWarmMinutes = %d, want 5", s.PreWarmMinutes)
	}
	if s.KeepaliveIntervalSeconds != 30 {
		t.Errorf("KeepaliveIntervalSeconds = %d, want 30", s.KeepaliveIntervalSeconds)
	}
	if s.SearchConcurrency != 3 {
		t.Errorf("SearchConcurrency = %d, want 3", s.SearchConcurrency)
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

func TestLoadSettingsDefaultsConcurrency(t *testing.T) {
	s, err := LoadSettings("testdata/settings_no_concurrency.yaml")
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if s.SearchConcurrency != 3 {
		t.Errorf("SearchConcurrency default = %d, want 3", s.SearchConcurrency)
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
