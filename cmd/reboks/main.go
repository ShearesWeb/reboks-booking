package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/auth"
	"github.com/ShearesWeb/reboks-booking/internal/catalog"
	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/db"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
	"github.com/ShearesWeb/reboks-booking/internal/seed"
)

// baseURL is the REBOKS CodeIgniter entrypoint; paths are concatenated onto it.
const baseURL = "https://reboks.nus.edu.sg/nus_public_web/public/index.php"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: reboks <catalog|seed-schedules|book|ocr-test> [flags]")
		os.Exit(2)
	}
	if _, err := time.LoadLocation("Asia/Singapore"); err != nil {
		log.Fatalf("Asia/Singapore timezone unavailable: %v", err)
	}
	ctx := context.Background()
	var err error
	switch os.Args[1] {
	case "catalog":
		err = runCatalog(ctx, os.Args[2:])
	case "seed-schedules":
		err = runSeedSchedules(ctx, os.Args[2:])
	case "book":
		err = runBook(ctx, os.Args[2:])
	case "ocr-test":
		err = runOCRTest(ctx, os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}

// ---------------------------------------------------------------------------
// catalog subcommand
// ---------------------------------------------------------------------------

type catalogFlags struct {
	outPath string
}

func parseCatalogFlags(args []string) (catalogFlags, error) {
	fs := flag.NewFlagSet("catalog", flag.ContinueOnError)
	out := fs.String("out", "config/reboks-catalog.json", "path to write the catalog JSON")
	if err := fs.Parse(args); err != nil {
		return catalogFlags{}, err
	}
	return catalogFlags{outPath: *out}, nil
}

func runCatalog(ctx context.Context, args []string) error {
	cf, err := parseCatalogFlags(args)
	if err != nil {
		return err
	}

	env, err := config.LoadEnv()
	if err != nil {
		return fmt.Errorf("load env: %w", err)
	}
	settings, err := config.LoadSettings("config/settings.yaml")
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}

	cookies, err := auth.Login(ctx, baseURL, env.ReboksUser, env.ReboksPass)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	client := reboks.NewClient(cookies)

	cat, facs, err := catalog.Scrape(ctx, client, settings.GroupSID, "94", settings.GroupOne)
	if err != nil {
		return fmt.Errorf("scrape: %w", err)
	}
	if err := catalog.WriteCatalogJSON(cf.outPath, cat); err != nil {
		return err
	}
	fmt.Printf("catalog: wrote %s — %d venues, %d distinct facilities\n",
		cf.outPath, len(cat.Venues), len(facs))

	const facilitiesCSV = "config/facilities/reboks.csv"
	if err := os.MkdirAll("config/facilities", 0o755); err != nil {
		return fmt.Errorf("mkdir config/facilities: %w", err)
	}
	if err := catalog.WriteFacilitiesCSV(facilitiesCSV, facs); err != nil {
		return fmt.Errorf("write facilities csv: %w", err)
	}
	fmt.Printf("catalog: wrote %s — %d facilities\n", facilitiesCSV, len(facs))
	return nil
}

// ---------------------------------------------------------------------------
// seed-schedules subcommand
// ---------------------------------------------------------------------------

func runSeedSchedules(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("seed-schedules", flag.ContinueOnError)
	file := fs.String("file", "config/bookings.yaml", "path to bookings.yaml")
	if err := fs.Parse(args); err != nil {
		return err
	}
	env, err := config.LoadEnv()
	if err != nil {
		return err
	}
	store, err := db.New(ctx, env.DatabaseURL)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := seed.Run(ctx, store, *file); err != nil {
		return err
	}
	log.Println("seed-schedules: booking_schedules seeded from", *file)
	return nil
}
