// Package config loads bot settings, the scraped catalog, and env secrets.
package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Settings is the bot's tuning block (config/settings.yaml).
type Settings struct {
	BookingWindowDays        int    `yaml:"booking_window_days"`
	BookingRangeDays         int    `yaml:"booking_range_days"`
	FireTime                 string `yaml:"fire_time"`
	PreWarmMinutes           int    `yaml:"pre_warm_minutes"`
	KeepaliveIntervalSeconds int    `yaml:"keepalive_interval_seconds"`
	SearchConcurrency        int    `yaml:"search_concurrency"`
	GroupSID                 string `yaml:"group_sid"`
	GroupOne                 string `yaml:"group_one"`
	GroupTwo                 string `yaml:"group_two"`
}

// LoadSettings reads settings.yaml. SearchConcurrency defaults to 3 when unset
// (mirrors schema.ts), so callers always get a usable worker-pool size.
func LoadSettings(path string) (Settings, error) {
	var s Settings
	b, err := os.ReadFile(path)
	if err != nil {
		return s, fmt.Errorf("read settings %q: %w", path, err)
	}
	if err := yaml.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("parse settings %q: %w", path, err)
	}
	if s.SearchConcurrency == 0 {
		s.SearchConcurrency = 3
	}
	return s, nil
}

// EffectiveFireTime resolves the wall-clock fire time for a run. The
// EventBridge scheduler injects a per-schedule FIRE_TIME env (e.g. 09:00:00
// for the morning wave, 12:00:00 for the noon wave); when present it overrides
// the settings.yaml default. Without this the bot fires every schedule at the
// single settings value, so the later wave fires the moment it wakes (its fire
// time already elapsed) instead of at its real window — missing those bookings.
func EffectiveFireTime(settingsFireTime, envFireTime string) string {
	if envFireTime != "" {
		return envFireTime
	}
	return settingsFireTime
}
