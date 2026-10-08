package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/auth"
	"github.com/ShearesWeb/reboks-booking/internal/booking"
	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/notify"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// runBook is the `book` subcommand: parse flags, load config/env, log in via
// chromedp, then run the live-fire booking. --dry-run threads through to
// booking.Run, which performs read-only searches and never clears the cart,
// checks out, or writes the DB.
func runBook(ctx context.Context, args []string) (err error) {
	fs := flag.NewFlagSet("book", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "read-only searches; no cart clear, no checkout, no DB write")
	noDB := fs.Bool("no-db", false, "skip the DB connection (requires --dry-run); source the facility gate from the local catalog. Lets a dry-run reproduce the fire diagnostics without reaching the prod-only DB.")
	settingsPath := fs.String("settings", "config/settings.yaml", "path to settings.yaml")
	catalogPath := fs.String("catalog", "config/reboks-catalog.json", "path to reboks-catalog.json")
	if err = fs.Parse(args); err != nil {
		return err
	}
	if *noDB && !*dryRun {
		return fmt.Errorf("--no-db requires --dry-run (a real run must write bookings to the DB)")
	}

	s, err := config.LoadSettings(*settingsPath)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	// The EventBridge schedule injects FIRE_TIME + CATCHUP_DAYS per wave
	// (09:00/0 for the single-date morning fire, 12:00/7 for the week catch-up).
	// Honor them so each wave wakes ~5 min early (cron lead), logs in, then
	// fires its own window at its own exact time — not the settings defaults.
	s.FireTime = config.EffectiveFireTime(s.FireTime, os.Getenv("FIRE_TIME"))
	s.CatchupDays = config.EffectiveCatchupDays(s.CatchupDays, os.Getenv("CATCHUP_DAYS"))
	log.Printf("fire time: %s (FIRE_TIME=%q) catchup days: %d (CATCHUP_DAYS=%q)",
		s.FireTime, os.Getenv("FIRE_TIME"), s.CatchupDays, os.Getenv("CATCHUP_DAYS"))

	env, err := config.LoadEnv()
	if err != nil {
		return fmt.Errorf("load env: %w", err)
	}

	// Post a Telegram summary when a LIVE run completes — success, zero
	// bookings, or failure (incl. login/db/catalog errors below). This is the
	// operator's confirmation that a scheduled run actually fired. Dry-runs are
	// developer tests and never post to the group (no smoke-test noise).
	tg := notify.NewTelegram(env.TelegramBotToken, env.TelegramChatID, env.TelegramLinkedChatID)
	var sum *booking.Summary
	defer func() {
		if *dryRun {
			return
		}
		if sendErr := tg.SendMessage(booking.ComposeSummaryMessage(sum, err)); sendErr != nil {
			log.Printf("telegram summary send failed: %v", sendErr)
		}
	}()

	// A run whose whole window is blacked out (finals) books nothing: decide
	// that before the DB connection and REBOKS login, so an outage on either
	// can't turn a deliberately skipped run into a failure report.
	if sum = booking.BlackedOutSummary(time.Now(), s, *dryRun); sum != nil {
		return nil
	}

	cat, err := config.LoadCatalog(*catalogPath)
	if err != nil {
		return fmt.Errorf("load catalog: %w", err)
	}
	ix := config.NewCatalogIndex(cat)

	// With --no-db (dry-run only), skip the connection entirely — the prod
	// Supabase pooler is unreachable from a normal client, and booking.Run sources
	// the facility gate from the local catalog when store is nil. A real run always
	// connects (it must write bookings).
	var store *db.Store
	if !*noDB {
		store, err = db.New(ctx, env.DatabaseURL)
		if err != nil {
			return fmt.Errorf("db connect: %w", err)
		}
		defer store.Close()
	}

	cookies, err := auth.Login(ctx, baseURL, env.ReboksUser, env.ReboksPass)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	c := reboks.NewClient(cookies)

	fetchImage := func() ([]byte, error) {
		// The captcha image is per-challenge: read the latest search/captcha page
		// HTML the booking package recorded and resolve+download the image from it.
		return reboks.FetchCaptchaImage(c, booking.LastSearchHTML())
	}
	var solver notify.CaptchaSolver
	if env.OCREnabled {
		const perTier = 5
		if len(env.OCRFallbackChatIDs) == 0 {
			log.Print("OCR enabled but OCR_FALLBACK_CHAT_IDS empty — no human fallback recipients")
		}
		tiers := notify.BuildTiers(env.OCREngine, env.OCRSidecarAddr, env.OCRAPIKey, perTier)
		if len(tiers) == 0 { // e.g. OCR_ENGINE=ocrspace with no key
			log.Print("OCR enabled but no usable OCR tier (no svtrv2, no key) — human-only")
		}
		oc := notify.NewOCRSolver(tiers, fetchImage, tg, env.OCRFallbackChatIDs)
		booking.SetCaptchaSubmitCap(oc.(interface{ TotalOCRAttempts() int }).TotalOCRAttempts() + 4)
		solver = oc
		log.Printf("captcha: OCR enabled — engine=%s, %d tier(s), %d fallback recipients",
			env.OCREngine, len(tiers), len(env.OCRFallbackChatIDs))
	} else {
		solver = notify.NewCaptchaSolver(tg, fetchImage)
	}

	sum, err = booking.Run(ctx, store, c, s, ix, solver, "config/schedules", *dryRun)
	return err
}
