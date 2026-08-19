package config

import (
	"os"
	"strings"
	"testing"
)

func TestLoadEnv(t *testing.T) {
	vars := map[string]string{
		"DB_PASSWORD":             "s3cr#t/pw",
		"PROJECT_REF":             "abcdproject",
		"NUS_USERNAME":            "a@u.nus.edu",
		"NUS_PASSWORD":            "secret",
		"TELEGRAM_BOT_TOKEN":      "123:ABC",
		"TELEGRAM_CHAT_ID":        "-1002",
		"TELEGRAM_LINKED_CHAT_ID": "-1003",
	}
	for k, v := range vars {
		t.Setenv(k, v)
	}
	// Ensure no stray DB_USER override leaks the derived-user assertion.
	t.Setenv("DB_USER", "")
	os.Unsetenv("DB_USER")

	e, err := LoadEnv()
	if err != nil {
		t.Fatalf("LoadEnv: %v", err)
	}
	// DSN mirrors intranet: postgres://postgres.<ref>:<pw>@<pooler host>:5432/postgres?sslmode=disable&search_path=public,internal,enum
	dsn := e.DatabaseURL
	for _, want := range []string{
		"postgres://",
		"postgres.abcdproject", // pooler user derived from PROJECT_REF
		"aws-1-ap-southeast-1.pooler.supabase.com:5432",
		"/postgres?",
		"sslmode=disable",
		"search_path=public", // url-encoded comma keeps "public" prefix
	} {
		if !strings.Contains(dsn, want) {
			t.Errorf("DatabaseURL %q missing %q", dsn, want)
		}
	}
	// The special-char password must be URL-encoded (no raw '#' or '/').
	if strings.Contains(dsn, "s3cr#t/pw") {
		t.Errorf("DatabaseURL leaked unescaped password: %q", dsn)
	}
	if e.ReboksUser != "a@u.nus.edu" || e.ReboksPass != "secret" {
		t.Errorf("reboks creds = %q / %q", e.ReboksUser, e.ReboksPass)
	}
	if e.TelegramBotToken != "123:ABC" || e.TelegramChatID != "-1002" || e.TelegramLinkedChatID != "-1003" {
		t.Errorf("telegram fields = %+v", e)
	}
}

func TestLoadEnvDBUserOverride(t *testing.T) {
	t.Setenv("DB_PASSWORD", "pw")
	t.Setenv("DB_USER", "postgres")
	t.Setenv("DB_HOST", "localhost")
	t.Setenv("DB_PORT", "5555")
	t.Setenv("DB_NAME", "reboks")
	t.Setenv("NUS_USERNAME", "a@u.nus.edu")
	t.Setenv("NUS_PASSWORD", "secret")
	// PROJECT_REF not needed when DB_USER is set explicitly.
	os.Unsetenv("PROJECT_REF")

	e, err := LoadEnv()
	if err != nil {
		t.Fatalf("LoadEnv: %v", err)
	}
	if !strings.Contains(e.DatabaseURL, "postgres:pw@localhost:5555/reboks") {
		t.Errorf("override DSN = %q", e.DatabaseURL)
	}
}

func TestLoadEnvMissingDBPassword(t *testing.T) {
	t.Setenv("DB_PASSWORD", "")
	t.Setenv("PROJECT_REF", "abcd")
	t.Setenv("NUS_USERNAME", "a@u.nus.edu")
	t.Setenv("NUS_PASSWORD", "secret")
	os.Unsetenv("DB_PASSWORD")
	if _, err := LoadEnv(); err == nil {
		t.Fatal("expected error when DB_PASSWORD unset")
	}
}

func TestLoadEnvMissingProjectRef(t *testing.T) {
	t.Setenv("DB_PASSWORD", "pw")
	t.Setenv("NUS_USERNAME", "a@u.nus.edu")
	t.Setenv("NUS_PASSWORD", "secret")
	os.Unsetenv("PROJECT_REF")
	os.Unsetenv("DB_USER")
	if _, err := LoadEnv(); err == nil {
		t.Fatal("expected error when PROJECT_REF and DB_USER both unset")
	}
}

func TestLoadEnvOCRFields(t *testing.T) {
	base := map[string]string{
		"DB_PASSWORD":  "pw",
		"PROJECT_REF":  "ref",
		"NUS_USERNAME": "a@u.nus.edu",
		"NUS_PASSWORD": "secret",
	}
	for k, v := range base {
		t.Setenv(k, v)
	}
	t.Setenv("OCR_ENABLED", "true")
	t.Setenv("OCR_API_KEY", "K886")
	t.Setenv("OCR_FALLBACK_CHAT_IDS", " 9001 , 9002 ,")

	e, err := LoadEnv()
	if err != nil {
		t.Fatalf("LoadEnv: %v", err)
	}
	if !e.OCREnabled {
		t.Error("OCREnabled = false, want true")
	}
	if e.OCRAPIKey != "K886" {
		t.Errorf("OCRAPIKey = %q, want K886", e.OCRAPIKey)
	}
	if len(e.OCRFallbackChatIDs) != 2 || e.OCRFallbackChatIDs[0] != "9001" || e.OCRFallbackChatIDs[1] != "9002" {
		t.Errorf("OCRFallbackChatIDs = %#v, want [9001 9002] trimmed", e.OCRFallbackChatIDs)
	}
}

func TestLoadEnv_OCRDefaults(t *testing.T) {
	t.Setenv("NUS_USERNAME", "u")
	t.Setenv("NUS_PASSWORD", "p")
	t.Setenv("DB_PASSWORD", "d")
	t.Setenv("PROJECT_REF", "ref")
	t.Setenv("OCR_ENABLED", "true")
	t.Setenv("OCR_API_KEY", "")      // key absent -> must NOT error now
	t.Setenv("OCR_ENGINE", "")       // unset -> default svtrv2
	t.Setenv("OCR_SIDECAR_ADDR", "") // unset -> default
	e, err := LoadEnv()
	if err != nil {
		t.Fatalf("LoadEnv should not require OCR_API_KEY: %v", err)
	}
	if e.OCREngine != "svtrv2" {
		t.Fatalf("OCREngine default = %q, want svtrv2", e.OCREngine)
	}
	if e.OCRSidecarAddr != "127.0.0.1:8760" {
		t.Fatalf("OCRSidecarAddr default = %q", e.OCRSidecarAddr)
	}
}
