package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/auth"
	"github.com/ShearesWeb/reboks-booking/internal/catalog"
	"github.com/ShearesWeb/reboks-booking/internal/config"
	"github.com/ShearesWeb/reboks-booking/internal/reboks"
)

// baseURL is the REBOKS CodeIgniter entrypoint; paths are concatenated onto it.
const baseURL = "https://reboks.nus.edu.sg/nus_public_web/public/index.php"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: reboks <catalog|book|ocr-test> [flags]")
		os.Exit(2)
	}
	if _, err := time.LoadLocation("Asia/Singapore"); err != nil {
		log.Fatalf("Asia/Singapore timezone unavailable: %v", err)
	}
	// The container entrypoint wraps the binary in `timeout` (SIGTERM, then
	// SIGKILL 30s later). Turn SIGTERM/SIGINT into ctx cancellation so the run
	// unwinds through runBook's deferred Telegram summary instead of dying
	// silently mid-fire.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	var err error
	switch os.Args[1] {
	case "catalog":
		err = runCatalog(ctx, os.Args[2:])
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
