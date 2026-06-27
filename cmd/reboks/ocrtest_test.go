package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// stubRecognizer records the bytes it was handed and returns a scripted result.
type stubRecognizer struct {
	code   string
	err    error
	gotImg []byte
}

func (s *stubRecognizer) Recognize(ctx context.Context, img []byte) (string, error) {
	s.gotImg = img
	return s.code, s.err
}

func TestRecognizeImageFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "captcha.png")
	if err := os.WriteFile(p, []byte("PNGBYTES"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := &stubRecognizer{code: "3JnJX"}
	code, err := recognizeImageFile(context.Background(), rec, p)
	if err != nil {
		t.Fatalf("recognizeImageFile: %v", err)
	}
	if code != "3JnJX" {
		t.Fatalf("code = %q, want 3JnJX", code)
	}
	if string(rec.gotImg) != "PNGBYTES" {
		t.Fatalf("recognizer got %q, want the file bytes", rec.gotImg)
	}
}

func TestRecognizeImageFileMissing(t *testing.T) {
	if _, err := recognizeImageFile(context.Background(), &stubRecognizer{}, "/no/such/file.png"); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestRunOCRTestRequiresImagePath(t *testing.T) {
	t.Setenv("OCR_API_KEY", "K")
	if err := runOCRTest(context.Background(), nil); err == nil {
		t.Fatal("expected usage error when no image path given")
	}
}

func TestRunOCRTestRequiresKey(t *testing.T) {
	t.Setenv("OCR_API_KEY", "")
	os.Unsetenv("OCR_API_KEY")
	if err := runOCRTest(context.Background(), []string{"/tmp/x.png"}); err == nil {
		t.Fatal("expected error when no API key set")
	}
}
