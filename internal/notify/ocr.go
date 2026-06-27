package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ocrHTTPTimeout caps a single OCR.space round-trip. The booking hot path runs
// on context.Background() (no deadline), so without this a hung OCR call would
// block the burst indefinitely; the solver treats a timeout as a transport
// error and escalates to the human fallback.
const ocrHTTPTimeout = 30 * time.Second

// OCRClient calls the OCR.space parse/image endpoint to read a captcha image.
// OCREngine=3 is hardcoded on every request (hard requirement).
type OCRClient struct {
	apiKey string
	base   string
	http   *http.Client
}

// NewOCRClient builds the client; a nil httpClient defaults to one with a
// bounded timeout (ocrHTTPTimeout) so an unresponsive OCR.space cannot hang the
// caller. Pass a non-nil client only if it already carries a sensible timeout.
func NewOCRClient(apiKey string, httpClient *http.Client) *OCRClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: ocrHTTPTimeout}
	}
	return &OCRClient{apiKey: apiKey, base: "https://api.ocr.space", http: httpClient}
}

type ocrResponse struct {
	ParsedResults []struct {
		ParsedText string `json:"ParsedText"`
	} `json:"ParsedResults"`
	OCRExitCode           int  `json:"OCRExitCode"`
	IsErroredOnProcessing bool `json:"IsErroredOnProcessing"`
}

// Recognize uploads img as multipart "file" and returns the parsed captcha text
// with all whitespace stripped (OCR sometimes inserts spaces/newlines).
func (o *OCRClient) Recognize(ctx context.Context, img []byte) (string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "captcha.png")
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(img); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	endpoint := o.base + "/parse/image?apikey=" + url.QueryEscape(o.apiKey) +
		"&OCREngine=3&language=eng&scale=true&isOverlayRequired=false"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	res, err := o.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return "", fmt.Errorf("ocr.space: read body: %w", err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("ocr.space: status %d", res.StatusCode)
	}

	var parsed ocrResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("ocr.space: decode: %w", err)
	}
	if parsed.IsErroredOnProcessing {
		return "", fmt.Errorf("ocr.space: processing error")
	}
	if parsed.OCRExitCode != 1 {
		return "", fmt.Errorf("ocr.space: OCRExitCode %d", parsed.OCRExitCode)
	}
	if len(parsed.ParsedResults) == 0 {
		return "", fmt.Errorf("ocr.space: no parsed results")
	}
	return stripWhitespace(parsed.ParsedResults[0].ParsedText), nil
}

// stripWhitespace removes every whitespace rune (captcha codes contain none).
func stripWhitespace(s string) string {
	return strings.Join(strings.Fields(s), "")
}
