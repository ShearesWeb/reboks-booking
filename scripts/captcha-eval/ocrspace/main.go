// Command ocrspace runs the labelled captcha samples through the *production*
// OCR.space client (internal/notify.OCRClient, OCREngine=3) and reports the same
// metrics as eval_svtrv2.py, so the local SVTRv2 model can be compared
// like-for-like against what the booking path uses today.
//
//	go run ./scripts/captcha-eval/ocrspace --images scripts/captcha-eval/data/raw
//	go run ./scripts/captcha-eval/ocrspace --images scripts/captcha-eval/data/raw --crop
//
// Needs OCR_API_KEY (or --api-key). Every run spends real API quota, one call per
// sample, so it is opt-in and never part of `go test ./...`.
package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ShearesWeb/reboks-booking/internal/notify"
	"github.com/joho/godotenv"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	_ = godotenv.Load() // best-effort, matching the other subcommands
	images := flag.String("images", "scripts/captcha-eval/data/raw", "directory of labelled captcha images")
	crop := flag.Bool("crop", false, "tight-crop to the ink bbox before uploading")
	apiKey := flag.String("api-key", os.Getenv("OCR_API_KEY"), "OCR.space API key (default $OCR_API_KEY)")
	out := flag.String("out", "scripts/captcha-eval/results", "directory for the CSV/JSON report")
	delay := flag.Duration("delay", 250*time.Millisecond, "pause between calls, to stay under the free-tier rate limit")
	pad := flag.Int("pad", 6, "crop padding in pixels")
	thresh := flag.Int("thresh", 128, "ink luminance threshold, 0-255")
	flag.Parse()

	if *apiKey == "" {
		return fmt.Errorf("no OCR API key: pass --api-key or set OCR_API_KEY")
	}
	if *thresh < 0 || *thresh > 255 {
		return fmt.Errorf("--thresh must be 0-255, got %d", *thresh)
	}
	paths, err := listImages(*images)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return fmt.Errorf("no images in %s (run scripts/captcha-eval/setup.sh)", *images)
	}

	client := notify.NewOCRClient(*apiKey, nil)
	ctx := context.Background()

	rows := make([]row, 0, len(paths))
	var totalLatency time.Duration
	for _, p := range paths {
		img, err := loadImage(p, *crop, *pad, uint8(*thresh))
		if err != nil {
			return err
		}
		start := time.Now()
		pred, recErr := client.Recognize(ctx, img)
		totalLatency += time.Since(start)
		rows = append(rows, score(filepath.Base(p), labelOf(p), pred, recErr))
		time.Sleep(*delay)
	}

	meanLatency := float64(totalLatency.Milliseconds()) / float64(len(rows))
	sum := summarize(rows, "ocr.space-engine3", *crop, meanLatency)
	tag := "ocrspace"
	if *crop {
		tag += "_crop"
	}
	if err := writeReport(*out, tag, rows, sum); err != nil {
		return err
	}
	printTable(tag, rows, sum)
	return nil
}

// labelOf recovers the ground truth from the filename: `4K4Oc.pre.png` -> `4K4Oc`.
func labelOf(path string) string {
	name := filepath.Base(path)
	for _, suffix := range []string{".pre.png", ".png", ".jpg", ".jpeg"} {
		if strings.HasSuffix(name, suffix) {
			return strings.TrimSuffix(name, suffix)
		}
	}
	return name
}

func listImages(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	var paths []string
	for _, e := range entries {
		name := e.Name()
		// Skip macOS resource forks (`._x.jpg`), which are not images.
		if e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".jpg", ".jpeg", ".png":
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	sort.Strings(paths)
	return paths, nil
}

// loadImage reads path and returns the bytes to upload, cropping first when asked.
func loadImage(path string, crop bool, pad int, thresh uint8) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if !crop {
		return raw, nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	return encodePNG(TightCrop(img, pad, thresh))
}

func writeReport(dir, tag string, rows []row, sum summary) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(dir, tag+".csv"))
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.Write([]string{"file", "gt", "pred", "err", "exact", "exact_ci", "exact_homoglyph", "edit", "len"}); err != nil {
		return err
	}
	for _, r := range rows {
		if err := w.Write([]string{r.File, r.GT, r.Pred, r.Err,
			strconv.Itoa(r.Exact), strconv.Itoa(r.ExactCI), strconv.Itoa(r.ExactHomoglyph),
			strconv.Itoa(r.Edit), strconv.Itoa(r.Len)}); err != nil {
			return err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return err
	}

	blob, err := json.MarshalIndent(sum, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, tag+".json"), append(blob, '\n'), 0o644)
}

func printTable(tag string, rows []row, sum summary) {
	width := 4
	for _, r := range rows {
		if len(r.File) > width {
			width = len(r.File)
		}
	}
	fmt.Printf("\n=== %s ===\n", tag)
	fmt.Printf("%-*s  %-8s %-8s ok\n", width, "file", "gt", "pred")
	for _, r := range rows {
		mark := "X"
		switch {
		case r.Exact == 1:
			mark = "."
		case r.ExactCI == 1:
			mark = "~" // right characters, wrong case
		}
		pred := r.Pred
		if r.Err != "" {
			pred = "<err>"
		}
		fmt.Printf("%-*s  %-8s %-8s %s\n", width, r.File, r.GT, pred, mark)
	}
	fmt.Println()
	fmt.Printf("%-38s %s\n", "engine", sum.Engine)
	fmt.Printf("%-38s %v\n", "crop", sum.Crop)
	fmt.Printf("%-38s %d\n", "samples", sum.Samples)
	fmt.Printf("%-38s %d\n", "errors", sum.Errors)
	fmt.Printf("%-38s %.2f\n", "exact_match", sum.ExactMatch)
	fmt.Printf("%-38s %.2f\n", "exact_match_case_insensitive", sum.ExactMatchCaseInsensitive)
	fmt.Printf("%-38s %.2f\n", "exact_match_homoglyph_folded", sum.ExactMatchHomoglyphFolded)
	fmt.Printf("%-38s %.2f\n", "char_accuracy_1_minus_ner", sum.CharAccuracy1MinusNER)
	fmt.Printf("%-38s %d\n", "total_edit_distance", sum.TotalEditDistance)
	fmt.Printf("%-38s %.2f\n", "mean_latency_ms", sum.MeanLatencyMS)
}
