package config

import (
	"fmt"
	"os"

	"github.com/joho/godotenv"
)

// Env holds runtime secrets. DatabaseURL + reboks creds are required;
// the Telegram fields are optional (captcha-assist only).
type Env struct {
	DatabaseURL          string
	ReboksUser           string
	ReboksPass           string
	TelegramBotToken     string
	TelegramChatID       string
	TelegramLinkedChatID string
}

// LoadEnv reads process env (best-effort sourcing a local .env first).
// A missing .env is fine; a missing required var is an error.
func LoadEnv() (Env, error) {
	_ = godotenv.Load() // optional; ignore "no such file"
	e := Env{
		DatabaseURL:          os.Getenv("DATABASE_URL"),
		ReboksUser:           os.Getenv("NUS_USERNAME"),
		ReboksPass:           os.Getenv("NUS_PASSWORD"),
		TelegramBotToken:     os.Getenv("TELEGRAM_BOT_TOKEN"),
		TelegramChatID:       os.Getenv("TELEGRAM_CHAT_ID"),
		TelegramLinkedChatID: os.Getenv("TELEGRAM_LINKED_CHAT_ID"),
	}
	if e.DatabaseURL == "" {
		return e, fmt.Errorf("DATABASE_URL is required")
	}
	if e.ReboksUser == "" || e.ReboksPass == "" {
		return e, fmt.Errorf("NUS_USERNAME and NUS_PASSWORD are required")
	}
	return e, nil
}
