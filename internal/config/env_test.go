package config

import (
	"os"
	"testing"
)

func TestLoadEnv(t *testing.T) {
	vars := map[string]string{
		"DATABASE_URL":            "postgres://u:p@h:5432/db",
		"NUS_USERNAME":            "a@u.nus.edu",
		"NUS_PASSWORD":            "secret",
		"TELEGRAM_BOT_TOKEN":      "123:ABC",
		"TELEGRAM_CHAT_ID":        "-1002",
		"TELEGRAM_LINKED_CHAT_ID": "-1003",
	}
	for k, v := range vars {
		t.Setenv(k, v)
	}
	e, err := LoadEnv()
	if err != nil {
		t.Fatalf("LoadEnv: %v", err)
	}
	if e.DatabaseURL != "postgres://u:p@h:5432/db" {
		t.Errorf("DatabaseURL = %q", e.DatabaseURL)
	}
	if e.ReboksUser != "a@u.nus.edu" || e.ReboksPass != "secret" {
		t.Errorf("reboks creds = %q / %q", e.ReboksUser, e.ReboksPass)
	}
	if e.TelegramBotToken != "123:ABC" || e.TelegramChatID != "-1002" || e.TelegramLinkedChatID != "-1003" {
		t.Errorf("telegram fields = %+v", e)
	}
}

func TestLoadEnvMissingDatabaseURL(t *testing.T) {
	// Clear the required var; Telegram fields are optional so leave them.
	t.Setenv("DATABASE_URL", "")
	t.Setenv("NUS_USERNAME", "a@u.nus.edu")
	t.Setenv("NUS_PASSWORD", "secret")
	os.Unsetenv("DATABASE_URL")
	if _, err := LoadEnv(); err == nil {
		t.Fatal("expected error when DATABASE_URL unset")
	}
}
