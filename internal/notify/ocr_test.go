package notify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOCRClientRecognizeSuccess(t *testing.T) {
	const body = `{"ParsedResults":[{"ParsedText":"3JnJX","FileParseExitCode":1,"ErrorMessage":""}],"OCRExitCode":1,"IsErroredOnProcessing":false}`
	var gotEngine, gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEngine = r.URL.Query().Get("OCREngine")
		gotKey = r.URL.Query().Get("apikey")
		if _, _, err := r.FormFile("file"); err != nil {
			t.Errorf("missing multipart file field: %v", err)
		}
		io.WriteString(w, body)
	}))
	defer srv.Close()

	c := NewOCRClient("KEY123", srv.Client())
	c.base = srv.URL
	code, err := c.Recognize(context.Background(), []byte("PNGBYTES"))
	if err != nil {
		t.Fatalf("Recognize: %v", err)
	}
	if code != "3JnJX" {
		t.Fatalf("code = %q, want 3JnJX", code)
	}
	if gotEngine != "3" {
		t.Fatalf("OCREngine = %q, want 3 (hardcoded requirement)", gotEngine)
	}
	if gotKey != "KEY123" {
		t.Fatalf("apikey = %q, want KEY123", gotKey)
	}
}

func TestOCRClientRecognizeStripsWhitespace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"ParsedResults":[{"ParsedText":"3 Jn JX\r\n"}],"OCRExitCode":1,"IsErroredOnProcessing":false}`)
	}))
	defer srv.Close()
	c := NewOCRClient("K", srv.Client())
	c.base = srv.URL
	code, err := c.Recognize(context.Background(), []byte("x"))
	if err != nil || code != "3JnJX" {
		t.Fatalf("got %q err=%v, want 3JnJX with all whitespace stripped", code, err)
	}
}

func TestOCRClientRecognizeErrors(t *testing.T) {
	cases := map[string]string{
		"processing error": `{"ParsedResults":[],"OCRExitCode":1,"IsErroredOnProcessing":true}`,
		"bad exit code":    `{"ParsedResults":[{"ParsedText":"x"}],"OCRExitCode":3,"IsErroredOnProcessing":false}`,
		"no results":       `{"ParsedResults":[],"OCRExitCode":1,"IsErroredOnProcessing":false}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, body)
			}))
			defer srv.Close()
			c := NewOCRClient("K", srv.Client())
			c.base = srv.URL
			if _, err := c.Recognize(context.Background(), []byte("x")); err == nil {
				t.Fatalf("%s: expected error", name)
			}
		})
	}
}

func TestOCRClientRecognizeHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := NewOCRClient("K", srv.Client())
	c.base = srv.URL
	_, err := c.Recognize(context.Background(), []byte("x"))
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("want 429 error, got %v", err)
	}
}
