package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/ShearesWeb/reboks-booking/internal/notify"
	"github.com/joho/godotenv"
)

// runOCRTest is the `ocr-test` subcommand: run a local captcha image through the
// real OCR.space client and print the recognized code. It lets you validate OCR
// accuracy on real REBOKS captchas without a live booking run.
//
//	reboks ocr-test [--api-key KEY] <image-path>
//
// The key defaults to $OCR_API_KEY.
func runOCRTest(ctx context.Context, args []string) error {
	_ = godotenv.Load() // best-effort: pick up OCR_API_KEY from .env, like other subcommands
	fs := flag.NewFlagSet("ocr-test", flag.ContinueOnError)
	apiKey := fs.String("api-key", os.Getenv("OCR_API_KEY"), "OCR.space API key (default $OCR_API_KEY)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: reboks ocr-test [--api-key KEY] <image-path>")
	}
	if *apiKey == "" {
		return fmt.Errorf("no OCR API key: pass --api-key or set OCR_API_KEY")
	}
	code, err := recognizeImageFile(ctx, notify.NewOCRClient(*apiKey, nil), fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Printf("OCR result: %q\n", code)
	return nil
}

// recognizeImageFile reads the image at path and runs it through rec. Split out
// so it is unit-testable with a fake recognizer (no network).
func recognizeImageFile(ctx context.Context, rec notify.OCRRecognizer, path string) (string, error) {
	img, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read image %s: %w", path, err)
	}
	if len(img) == 0 {
		return "", fmt.Errorf("image %s is empty", path)
	}
	return rec.Recognize(ctx, img)
}
