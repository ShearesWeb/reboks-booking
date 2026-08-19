package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// svtrv2HTTPTimeout caps a single sidecar round-trip. Inference is ~30ms; a
// slower response means the sidecar is wedged, so fail fast to the next tier
// rather than hold a fire slot (the booking hot path runs on context.Background).
const svtrv2HTTPTimeout = 2 * time.Second

// svtrv2Recognizer reads a captcha by POSTing it to the co-located Python
// SVTRv2 sidecar over localhost. It implements OCRRecognizer.
type svtrv2Recognizer struct {
	url  string
	http *http.Client
}

// NewSVTRv2Recognizer targets the sidecar at addr ("host:port"). A nil client
// gets a bounded-timeout default.
func NewSVTRv2Recognizer(addr string, httpClient *http.Client) *svtrv2Recognizer {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: svtrv2HTTPTimeout}
	}
	return &svtrv2Recognizer{url: "http://" + addr + "/recognize", http: httpClient}
}

type svtrv2Response struct {
	Text  string  `json:"text"`
	Score float64 `json:"score"`
}

func (r *svtrv2Recognizer) Recognize(ctx context.Context, img []byte) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, bytes.NewReader(img))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	res, err := r.http.Do(req)
	if err != nil {
		// r.http.Timeout firing surfaces here as an error satisfying
		// errors.Is(err, context.DeadlineExceeded) — Go wraps http.Client's own
		// internal per-request timeout the same way it wraps a real caller ctx
		// deadline, even though the CALLER's ctx (the one passed into
		// NewRequestWithContext, and checked below) is still alive. The cascade
		// (ocrSolve in solver_ocr.go) treats a Canceled/DeadlineExceeded error as
		// the CALLER dying (the fire-time keepalive aborting) and propagates it
		// without advancing to the next tier or burning the attempt budget — so
		// if we let our own timeout masquerade as that, a slow-but-alive sidecar
		// spin-retries this same tier forever instead of falling through to
		// ocrspace/human. Mirror the ctx.Err() == nil discriminator solver_ocr.go
		// already uses to tell keepalive-death from a real error: only forward
		// the context chain when the caller's ctx actually says it's done.
		if ctx.Err() == nil {
			return "", fmt.Errorf("svtrv2: request failed: %v", err)
		}
		return "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return "", fmt.Errorf("svtrv2: read body: %w", err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("svtrv2: status %d", res.StatusCode)
	}
	var parsed svtrv2Response
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("svtrv2: decode: %w", err)
	}
	return stripWhitespace(parsed.Text), nil // stripWhitespace is defined in ocr.go
}
