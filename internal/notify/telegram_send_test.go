package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestTelegram(t *testing.T, h http.HandlerFunc) (*Telegram, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	tg := NewTelegram("TESTTOKEN", "555", "")
	tg.base = srv.URL
	tg.httpc = srv.Client()
	return tg, srv
}

func TestSendMessage(t *testing.T) {
	var body map[string]any
	tg, srv := newTestTelegram(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sendMessage") {
			t.Errorf("path = %q", r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		w.Write([]byte(`{"ok":true}`))
	})
	defer srv.Close()
	if err := tg.SendMessage("hi"); err != nil {
		t.Fatal(err)
	}
	if body["chat_id"] != "555" || body["text"] != "hi" || body["parse_mode"] != "HTML" {
		t.Fatalf("body = %+v", body)
	}
	if body["disable_web_page_preview"] != true {
		t.Fatalf("disable_web_page_preview = %v", body["disable_web_page_preview"])
	}
}

func TestSendPhoto(t *testing.T) {
	var gotPhoto []byte
	var gotCaption string
	tg, srv := newTestTelegram(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/sendPhoto") {
			t.Errorf("path = %q", r.URL.Path)
		}
		r.ParseMultipartForm(10 << 20)
		gotCaption = r.FormValue("caption")
		f, _, err := r.FormFile("photo")
		if err != nil {
			t.Fatalf("photo file: %v", err)
		}
		gotPhoto, _ = io.ReadAll(f)
		w.Write([]byte(`{"ok":true}`))
	})
	defer srv.Close()
	if err := tg.SendPhoto([]byte("PNGBYTES"), "captcha"); err != nil {
		t.Fatal(err)
	}
	if string(gotPhoto) != "PNGBYTES" || gotCaption != "captcha" {
		t.Fatalf("photo=%q caption=%q", gotPhoto, gotCaption)
	}
}

func TestAwaitReplyReturnsHumanReply(t *testing.T) {
	var pollCount int
	tg, srv := newTestTelegram(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			pollCount++
			// First call is the backlog seed (no offset) -> return nothing.
			if r.URL.Query().Get("offset") == "" {
				w.Write([]byte(`{"result":[]}`))
				return
			}
			w.Write([]byte(`{"result":[{"update_id":11,"message":{"chat":{"id":555},"text":"GG88"}}]}`))
		default:
			w.Write([]byte(`{"ok":true}`))
		}
	})
	defer srv.Close()
	got, err := tg.AwaitReply(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got != "GG88" {
		t.Fatalf("AwaitReply = %q, want GG88", got)
	}
}

func TestAwaitReplyTimeout(t *testing.T) {
	tg, srv := newTestTelegram(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			w.Write([]byte(`{"ok":true,"result":{"id":42}}`))
			return
		}
		w.Write([]byte(`{"result":[]}`))
	})
	defer srv.Close()
	_, err := tg.AwaitReply(context.Background(), 300*time.Millisecond)
	if err == nil {
		t.Fatal("expected timeout error")
	}
}
