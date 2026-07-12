// Package config loads bot settings, the scraped catalog, and env secrets.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Settings is the bot's tuning block (config/settings.yaml).
type Settings struct {
	BookingWindowDays        int    `yaml:"booking_window_days"`
	FireTime                 string `yaml:"fire_time"`
	CatchupDays              int    `yaml:"catchup_days"`
	KeepaliveIntervalSeconds int    `yaml:"keepalive_interval_seconds"`
	GroupSID                 string `yaml:"group_sid"`
	GroupOne                 string `yaml:"group_one"`
	GroupTwo                 string `yaml:"group_two"`
}

// LoadSettings reads settings.yaml.
func LoadSettings(path string) (Settings, error) {
	var s Settings
	b, err := os.ReadFile(path)
	if err != nil {
		return s, fmt.Errorf("read settings %q: %w", path, err)
	}
	if err := yaml.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("parse settings %q: %w", path, err)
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

// EffectiveCatchupDays resolves how many days behind the target date this run
// re-fires. The EventBridge scheduler injects CATCHUP_DAYS per schedule (0 for
// the 09:00 single-date wave, 7 for the 12:00 week catch-up); when present and
// valid it overrides the settings.yaml default. Negative values are clamped to 0.
func EffectiveCatchupDays(settingsDays int, envDays string) int {
	d := settingsDays
	if envDays != "" {
		if v, err := strconv.Atoi(strings.TrimSpace(envDays)); err == nil {
			d = v
		}
	}
	if d < 0 {
		return 0
	}
	return d
}
