package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// Supabase connection defaults, mirroring the intranet project's DB wiring
// (see intranet .github/workflows/4-prd-release.yml + src/internal/config).
// The pooler user is "postgres.<PROJECT_REF>" and the DSN carries the same
// sslmode + multi-schema search_path the intranet uses.
const (
	defaultDBHost = "aws-1-ap-southeast-1.pooler.supabase.com"
	defaultDBPort = "5432"
	defaultDBName = "postgres"
	dbSearchPath  = "public,internal,enum"
)

// Env holds runtime secrets. DatabaseURL (built from DB_PASSWORD + PROJECT_REF,
// mirroring intranet) + the NUS creds are required; the Telegram fields are
// optional (captcha-assist only).
type Env struct {
	DatabaseURL          string
	ReboksUser           string
	ReboksPass           string
	TelegramBotToken     string
	TelegramChatID       string
	TelegramLinkedChatID string
	OCREnabled           bool
	OCRAPIKey            string
	OCRFallbackChatIDs   []string
	OCREngine            string // "svtrv2" (default) | "ocrspace"
	OCRSidecarAddr       string // host:port of the SVTRv2 sidecar
}

// LoadEnv reads process env (best-effort sourcing a local .env first).
// A missing .env is fine; a missing required var is an error.
//
// The Postgres DSN is assembled from the same inputs the intranet project
// uses: DB_PASSWORD (secret) + PROJECT_REF (the Supabase project ref). Host,
// port, db name and user can be overridden via DB_HOST/DB_PORT/DB_NAME/DB_USER
// (DB_USER defaults to "postgres.<PROJECT_REF>", the Supabase pooler format).
func LoadEnv() (Env, error) {
	_ = godotenv.Load() // optional; ignore "no such file"

	e := Env{
		ReboksUser:           os.Getenv("NUS_USERNAME"),
		ReboksPass:           os.Getenv("NUS_PASSWORD"),
		TelegramBotToken:     os.Getenv("TELEGRAM_BOT_TOKEN"),
		TelegramChatID:       os.Getenv("TELEGRAM_CHAT_ID"),
		TelegramLinkedChatID: os.Getenv("TELEGRAM_LINKED_CHAT_ID"),
	}

	e.OCREnabled = parseBool(os.Getenv("OCR_ENABLED"))
	e.OCRAPIKey = os.Getenv("OCR_API_KEY")
	e.OCRFallbackChatIDs = splitCSV(os.Getenv("OCR_FALLBACK_CHAT_IDS"))
	e.OCREngine = orDefault(strings.ToLower(strings.TrimSpace(os.Getenv("OCR_ENGINE"))), "svtrv2")
	e.OCRSidecarAddr = orDefault(os.Getenv("OCR_SIDECAR_ADDR"), "127.0.0.1:8760")

	dsn, err := buildDatabaseURL()
	if err != nil {
		return e, err
	}
	e.DatabaseURL = dsn

	if e.ReboksUser == "" || e.ReboksPass == "" {
		return e, fmt.Errorf("NUS_USERNAME and NUS_PASSWORD are required")
	}
	return e, nil
}

// buildDatabaseURL assembles the pgx DSN from discrete Supabase components,
// mirroring intranet's postgres://user:pass@host:port/db?sslmode=disable&search_path=...
func buildDatabaseURL() (string, error) {
	password := os.Getenv("DB_PASSWORD")
	if password == "" {
		return "", fmt.Errorf("DB_PASSWORD is required")
	}
	projectRef := os.Getenv("PROJECT_REF")

	user := os.Getenv("DB_USER")
	if user == "" {
		if projectRef == "" {
			return "", fmt.Errorf("PROJECT_REF is required (used to derive the DB user postgres.<ref>), or set DB_USER explicitly")
		}
		user = "postgres." + projectRef
	}

	host := orDefault(os.Getenv("DB_HOST"), defaultDBHost)
	port := orDefault(os.Getenv("DB_PORT"), defaultDBPort)
	dbname := orDefault(os.Getenv("DB_NAME"), defaultDBName)

	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, password),
		Host:     net.JoinHostPort(host, port),
		Path:     "/" + dbname,
		RawQuery: "sslmode=disable&search_path=" + url.QueryEscape(dbSearchPath),
	}
	return u.String(), nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// parseBool treats 1/true/yes/on (case-insensitive) as true; everything else false.
func parseBool(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// splitCSV splits a comma list, trimming whitespace and dropping empty entries.
func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
