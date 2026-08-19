//go:build integration

package notify

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSVTRv2_EndToEnd(t *testing.T) {
	if exec.Command("docker", "info").Run() != nil {
		t.Skip("docker not available")
	}
	// Assumes the image is built: docker build -f ocr-sidecar/Dockerfile -t reboks-ocr-sidecar:dev .
	name := "reboks-ocr-e2e"
	_ = exec.Command("docker", "rm", "-f", name).Run()
	if out, err := exec.Command("docker", "run", "-d", "--name", name,
		"-p", "8760:8760", "reboks-ocr-sidecar:dev").CombinedOutput(); err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })

	// Wait for /healthz green (model load).
	r := NewSVTRv2Recognizer("127.0.0.1:8760", nil)
	deadline := time.Now().Add(90 * time.Second)
	var out string
	for {
		img, err := os.ReadFile("../../scripts/captcha-eval/data/raw/4ArFq.jpg")
		if err != nil {
			t.Skipf("sample not present: %v", err)
		}
		out, err = r.Recognize(context.Background(), img)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sidecar never became ready: %v", err)
		}
		time.Sleep(2 * time.Second)
	}
	if strings.TrimSpace(out) != "4ArFq" {
		t.Fatalf("got %q, want 4ArFq", out)
	}
}
