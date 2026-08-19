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
